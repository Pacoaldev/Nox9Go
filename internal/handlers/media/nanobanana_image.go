package media

import (
	"bytes"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"nox9go/proxy/internal/handlers/chat"
	"nox9go/proxy/internal/handlerutil"
	"nox9go/proxy/internal/models"
	"nox9go/proxy/internal/providers"
	"nox9go/proxy/internal/usagetracker"
)

// NanoBanana API image lane (upstream parity: decolua/9router
// open-sse/handlers/imageProviders/nanobanana.js).
//
// NanoBanana is not an OpenAI-shaped provider: it starts an async job and the
// image only appears later, so the generic forwarder's single POST<->response
// exchange cannot serve it. The protocol is:
//
//	POST /api/v1/nanobanana/generate        {"type": "TEXTTOIAMGE"|"IMAGETOIAMGE", ...}
//	GET  /api/v1/nanobanana/record-info?taskId=<id> until successFlag is terminal
//
// The misspelled type values are the vendor's own API contract and are kept
// verbatim. The base URLs are package vars rather than literals so the tests
// can point the lane at an httptest fake without reaching the network.
var (
	nanobananaSubmitBaseURL = "https://api.nanobananaapi.ai/api/v1/nanobanana/generate"
	nanobananaPollBaseURL   = "https://api.nanobananaapi.ai/api/v1/nanobanana/record-info"
	// nanobananaPollInterval mirrors upstream POLL_INTERVAL_MS (1500 ms). It is
	// a var so a test can shrink it and keep the suite fast.
	nanobananaPollInterval = 1500 * time.Millisecond
)

const (
	nanobananaTypeTextToImage  = "TEXTTOIAMGE"
	nanobananaTypeImageToImage = "IMAGETOIAMGE"
	// The API requires a callBackUrl even though this lane polls for the result
	// instead of receiving a webhook.
	nanobananaCallBackURL = "https://localhost/callback"
	// nanobananaPollTimeout mirrors upstream POLL_TIMEOUT_MS (120 s).
	nanobananaPollTimeout = 120 * time.Second

	nanobananaFlagSuccess  = 1
	nanobananaFlagFailureA = 2
	nanobananaFlagFailureB = 3
)

// nanobananaAspectRatio maps an OpenAI size onto the aspect ratio NanoBanana
// accepts; anything unrecognised (or absent) is 1:1, like upstream
// sizeToAspectRatio.
func nanobananaAspectRatio(size string) string {
	switch strings.TrimSpace(size) {
	case "1024x1024":
		return "1:1"
	case "1024x1792":
		return "9:16"
	case "1792x1024":
		return "16:9"
	case "1024x1536":
		return "2:3"
	case "1536x1024":
		return "3:2"
	default:
		return "1:1"
	}
}

// isNanobananaModel reports whether a resolved provider id belongs to
// NanoBanana (canonical id or its "nb" alias).
func isNanobananaModel(provider string) bool {
	return providers.ResolveAlias(provider) == "nanobanana"
}

// nanobananaImageRequest is the OpenAI image request subset this lane reads.
type nanobananaImageRequest struct {
	Prompt string   `json:"prompt"`
	Model  string   `json:"model"`
	Size   string   `json:"size"`
	N      int      `json:"n"`
	Image  string   `json:"image"`
	Images []string `json:"images"`
}

// nanobananaSubmitBody is the body NanoBanana expects. Field order is
// irrelevant; the misspelled type values are the contract.
type nanobananaSubmitBody struct {
	Prompt      string   `json:"prompt"`
	Type        string   `json:"type"`
	NumImages   int      `json:"numImages"`
	ImageSize   string   `json:"image_size"`
	CallBackURL string   `json:"callBackUrl"`
	ImageURLs   []string `json:"imageUrls,omitempty"`
}

type nanobananaSubmitResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		TaskID string `json:"taskId"`
	} `json:"data"`
}

type nanobananaRecordInfo struct {
	Code int `json:"code"`
	Data struct {
		SuccessFlag  int    `json:"successFlag"`
		ErrorMessage string `json:"errorMessage"`
		Response     struct {
			ResultImageURL string `json:"resultImageUrl"`
			OriginImageURL string `json:"originImageUrl"`
		} `json:"response"`
	} `json:"data"`
}

// handleNanobananaImage serves /v1/images/generations for nanobanana models,
// rotating accounts the same way the Antigravity and Codex image lanes do.
func (h *MediaHandler) handleNanobananaImage(w http.ResponseWriter, r *http.Request, body []byte, modelInfo *chat.ModelInfo) error {
	var req nanobananaImageRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return fmt.Errorf("nanobanana: invalid request body: %w", err)
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return errors.New("nanobanana: missing required field: prompt")
	}
	model := strings.TrimSpace(modelInfo.Model)
	if model == "" {
		model = strings.TrimSpace(req.Model)
	}

	// The UI-pinned x-connection-id travels via modelInfo on the combo path;
	// the direct path carries it as a request header.
	pinned := modelInfo.ConnectionID
	if pinned == "" {
		pinned = imagePinnedConnectionID(r)
	}
	usePinned := pinned != ""
	var excludeIDs []string
	var lastErr error
	for {
		conn, connData, err := h.ChatH.GetBestConnectionWithContext(r.Context(), "nanobanana", pinned, excludeIDs, model)
		if err != nil || conn == nil || connData == nil {
			if lastErr != nil {
				return lastErr
			}
			return fmt.Errorf("no active nanobanana connection: %w", err)
		}
		if attemptErr := h.tryNanobananaImageConn(w, r, &req, prompt, model, conn, connData); attemptErr == nil {
			return nil
		} else {
			lastErr = attemptErr
		}
		if usePinned {
			return lastErr
		}
		excludeIDs = append(excludeIDs, conn.ID)
	}
}

// tryNanobananaImageConn performs one account attempt: submit the job, poll it
// to a terminal state, and answer in the OpenAI images shape.
func (h *MediaHandler) tryNanobananaImageConn(w http.ResponseWriter, r *http.Request, req *nanobananaImageRequest, prompt, model string, conn *models.ProviderConnection, connData *chat.ConnectionData) (err error) {
	apiKey := chat.ExtractAPIKey(connData)
	if apiKey == "" {
		return fmt.Errorf("no API key found for nanobanana connection %s", conn.ID)
	}
	client, clientErr := h.ChatH.GetClientForConnection(connData)
	if clientErr != nil {
		return clientErr
	}

	connID := ""
	if conn != nil {
		connID = conn.ID
	}
	usagetracker.GetTracker().TrackPending(model, "nanobanana", connID, true, false)
	defer func() {
		usagetracker.GetTracker().TrackPending(model, "nanobanana", connID, false, err != nil)
	}()

	taskID, err := h.nanobananaSubmit(r, client, apiKey, req, prompt)
	if err != nil {
		return err
	}
	pollURL, err := nanobananaRecordInfoURL(nanobananaPollBaseURL, taskID)
	if err != nil {
		return err
	}
	imageURL, err := h.nanobananaPoll(r, client, pollURL, apiKey, taskID)
	if err != nil {
		return err
	}

	writeNanobananaImageJSON(w, imageURL, prompt)
	if h.Repo != nil && conn != nil {
		_ = h.Repo.UpdateConnectionLastUsed(conn.ID)
	}
	return nil
}

// nanobananaSubmit posts the generation job and returns the task id it opened.
func (h *MediaHandler) nanobananaSubmit(r *http.Request, client *http.Client, apiKey string, req *nanobananaImageRequest, prompt string) (string, error) {
	submit := nanobananaSubmitBody{
		Prompt:      prompt,
		Type:        nanobananaTypeTextToImage,
		NumImages:   req.N,
		ImageSize:   nanobananaAspectRatio(req.Size),
		CallBackURL: nanobananaCallBackURL,
	}
	if req.N < 1 {
		submit.NumImages = 1
	}
	if urls := nanobananaEditImageURLs(req); len(urls) > 0 {
		submit.Type = nanobananaTypeImageToImage
		submit.ImageURLs = urls
	}
	payload, marshalErr := json.Marshal(submit)
	if marshalErr != nil {
		return "", fmt.Errorf("nanobanana: encode submit body: %w", marshalErr)
	}

	httpReq, reqErr := http.NewRequestWithContext(r.Context(), http.MethodPost, nanobananaSubmitBaseURL, bytes.NewReader(payload))
	if reqErr != nil {
		return "", fmt.Errorf("nanobanana: create submit request: %w", reqErr)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	handlerutil.SetAuthHeader(httpReq, apiKey, "Authorization", "bearer")

	resp, doErr := client.Do(httpReq)
	if doErr != nil {
		return "", fmt.Errorf("nanobanana: submit: %w", doErr)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("nanobanana: submit: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed nanobananaSubmitResponse
	if unmarshalErr := json.Unmarshal(raw, &parsed); unmarshalErr != nil {
		return "", fmt.Errorf("nanobanana: decode submit response: %w", unmarshalErr)
	}
	if parsed.Code != http.StatusOK {
		msg := strings.TrimSpace(parsed.Msg)
		if msg == "" {
			msg = "submit failed"
		}
		return "", fmt.Errorf("nanobanana: %s", msg)
	}
	if strings.TrimSpace(parsed.Data.TaskID) == "" {
		return "", errors.New("nanobanana: no taskId returned")
	}
	return parsed.Data.TaskID, nil
}

// nanobananaEditImageURLs collects the reference images that turn a
// text-to-image job into an image-to-image job.
func nanobananaEditImageURLs(req *nanobananaImageRequest) []string {
	var urls []string
	for _, img := range req.Images {
		if strings.TrimSpace(img) != "" {
			urls = append(urls, img)
		}
	}
	if strings.TrimSpace(req.Image) != "" {
		urls = append(urls, req.Image)
	}
	return urls
}

// nanobananaRecordInfoURL builds the poll URL and refuses a plaintext remote
// one: the task id and the API key travel on every poll, so a downgraded URL
// would leak both. Loopback stays allowed — a plaintext request to the local
// machine never leaves it, which is also how the tests reach a fake.
func nanobananaRecordInfoURL(base, taskID string) (string, error) {
	raw := strings.TrimRight(base, "/") + "?taskId=" + url.QueryEscape(taskID)
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("nanobanana: invalid poll url %q: %w", raw, err)
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname())) {
		return "", fmt.Errorf("nanobanana: refusing non-https poll url %q", raw)
	}
	return raw, nil
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// nanobananaPoll waits for the job to reach a terminal state and returns the
// image URL it produced, respecting both the request context and the 120 s
// deadline.
func (h *MediaHandler) nanobananaPoll(r *http.Request, client *http.Client, pollURL, apiKey, taskID string) (string, error) {
	ctx := r.Context()
	deadline := time.Now().Add(nanobananaPollTimeout)
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(nanobananaPollInterval):
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("nanobanana: task %s did not finish within %s", taskID, nanobananaPollTimeout)
		}

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, pollURL, nil)
		if err != nil {
			return "", fmt.Errorf("nanobanana: create poll request: %w", err)
		}
		handlerutil.SetAuthHeader(httpReq, apiKey, "Authorization", "bearer")
		resp, err := client.Do(httpReq)
		if err != nil {
			return "", fmt.Errorf("nanobanana: poll task %s: %w", taskID, err)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode >= 400 {
			return "", fmt.Errorf("nanobanana: poll task %s: HTTP %d: %s", taskID, resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		var info nanobananaRecordInfo
		if err := json.Unmarshal(raw, &info); err != nil {
			return "", fmt.Errorf("nanobanana: decode poll response: %w", err)
		}
		switch info.Data.SuccessFlag {
		case nanobananaFlagSuccess:
			imageURL := strings.TrimSpace(info.Data.Response.ResultImageURL)
			if imageURL == "" {
				imageURL = strings.TrimSpace(info.Data.Response.OriginImageURL)
			}
			if imageURL == "" {
				return "", fmt.Errorf("nanobanana: task %s finished without an image url", taskID)
			}
			return imageURL, nil
		case nanobananaFlagFailureA, nanobananaFlagFailureB:
			msg := strings.TrimSpace(info.Data.ErrorMessage)
			if msg == "" {
				msg = "generation failed"
			}
			return "", fmt.Errorf("nanobanana: %s", msg)
		}
	}
}

// writeNanobananaImageJSON answers the caller in the OpenAI images shape.
func writeNanobananaImageJSON(w http.ResponseWriter, imageURL, prompt string) {
	payload := map[string]any{
		"created": time.Now().Unix(),
		"data": []map[string]any{{
			"url":            imageURL,
			"revised_prompt": prompt,
		}},
	}
	out, err := json.Marshal(payload)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, fmt.Sprintf("nanobanana: encode response: %v", err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}
