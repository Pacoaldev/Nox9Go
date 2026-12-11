package media

import (
	"bytes"
	"context"
	"encoding/base64"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"nox9go/proxy/internal/handlers/chat"
	"nox9go/proxy/internal/handlerutil"
	"nox9go/proxy/internal/models"
	"nox9go/proxy/internal/providers"
	"nox9go/proxy/internal/usagetracker"
)

// HuggingFace image lane (upstream parity: decolua/9router
// open-sse/handlers/imageProviders/huggingface.js and
// open-sse/providers/registry/huggingface.js).
//
// The legacy Inference API host `api-inference.huggingface.co` is gone (DNS
// ENOTFOUND) and is deliberately not referenced here. The live router is
// `https://router.huggingface.co`, addressed as `<base>/<provider>/<provider
// model id>`, and every model in the map is served by fal-ai. fal speaks its own
// JSON — `{prompt, sync_mode, num_images, image_size, image_url|image_urls}` —
// and answers `{"images":[{"url":...}]}`, which the lane converts to the OpenAI
// images shape by fetching each image. The legacy `{inputs}` payload is kept
// only for a self-hosted endpoint (a per-connection base URL), whose answer is
// raw image bytes.
var (
	// huggingfaceRouterBaseURL is a package var so a test can point the lane at
	// an httptest fake without reaching the network.
	huggingfaceRouterBaseURL = "https://router.huggingface.co"
	// huggingfaceImageFetchTimeout bounds fetching the generated image from a
	// delivery URL that the provider hands back.
	huggingfaceImageFetchTimeout = 30 * time.Second
)

const (
	huggingfaceResponseMaxBytes int64 = 64 << 20

	huggingfaceTaskTextToImage  = "text-to-image"
	huggingfaceTaskImageToImage = "image-to-image"

	huggingfaceFieldImageURL  = "image_url"
	huggingfaceFieldImageURLs = "image_urls"
)

// huggingfaceImageMapping is one entry of the router model map: the fal-ai path
// the Hub model id resolves to, the fal task, and where an edit model wants its
// source image.
type huggingfaceImageMapping struct {
	Path       string
	Task       string
	ImageField string
}

// huggingfaceImageModelMap mirrors upstream imageConfig.modelMap. Values start
// with "fal-ai/" because every mapped model is served by fal-ai.
var huggingfaceImageModelMap = map[string]huggingfaceImageMapping{
	"black-forest-labs/FLUX.1-schnell":              {Path: "fal-ai/fal-ai/flux/schnell"},
	"black-forest-labs/FLUX.1-dev":                  {Path: "fal-ai/fal-ai/flux/dev"},
	"black-forest-labs/FLUX.1-Krea-dev":             {Path: "fal-ai/fal-ai/flux/krea"},
	"black-forest-labs/FLUX.1-Kontext-dev":          {Path: "fal-ai/fal-ai/flux-kontext/dev", Task: huggingfaceTaskImageToImage, ImageField: huggingfaceFieldImageURL},
	"black-forest-labs/FLUX.2-dev":                  {Path: "fal-ai/fal-ai/flux-2/edit", Task: huggingfaceTaskImageToImage},
	"black-forest-labs/FLUX.2-klein-9B":             {Path: "fal-ai/fal-ai/flux-2/klein/9b/edit", Task: huggingfaceTaskImageToImage},
	"black-forest-labs/FLUX.2-klein-4B":             {Path: "fal-ai/fal-ai/flux-2/klein/4b/distilled/edit", Task: huggingfaceTaskImageToImage},
	"black-forest-labs/FLUX.2-klein-base-9B":        {Path: "fal-ai/fal-ai/flux-2/klein/9b/base/edit", Task: huggingfaceTaskImageToImage},
	"black-forest-labs/FLUX.2-klein-base-4B":        {Path: "fal-ai/fal-ai/flux-2/klein/4b/base/edit", Task: huggingfaceTaskImageToImage},
	"stabilityai/stable-diffusion-xl-base-1.0":      {Path: "fal-ai/fal-ai/fast-sdxl"},
	"stabilityai/stable-diffusion-3.5-large":        {Path: "fal-ai/fal-ai/stable-diffusion-v35-large"},
	"stabilityai/stable-diffusion-3.5-large-turbo":  {Path: "fal-ai/fal-ai/stable-diffusion-v35-large/turbo"},
	"Qwen/Qwen-Image":                               {Path: "fal-ai/fal-ai/qwen-image"},
	"Qwen/Qwen-Image-2512":                          {Path: "fal-ai/fal-ai/qwen-image-2512"},
	"Qwen/Qwen-Image-Edit":                          {Path: "fal-ai/fal-ai/qwen-image-edit", Task: huggingfaceTaskImageToImage},
	"Qwen/Qwen-Image-Edit-2509":                     {Path: "fal-ai/fal-ai/qwen-image-edit-2509", Task: huggingfaceTaskImageToImage},
	"Qwen/Qwen-Image-Edit-2511":                     {Path: "fal-ai/fal-ai/qwen-image-edit-plus", Task: huggingfaceTaskImageToImage},
	"ideogram-ai/ideogram-4-fp8":                    {Path: "fal-ai/ideogram/v4"},
	"tencent/HunyuanImage-3.0":                      {Path: "fal-ai/fal-ai/hunyuan-image/v3/text-to-image"},
	"Tongyi-MAI/Z-Image-Turbo":                      {Path: "fal-ai/fal-ai/z-image/turbo"},
	"krea/Krea-2-Turbo":                             {Path: "fal-ai/fal-ai/krea-2/turbo"},
	"HiDream-ai/HiDream-I1-Fast":                    {Path: "fal-ai/fal-ai/hidream-i1-fast"},
	"playgroundai/playground-v2.5-1024px-aesthetic": {Path: "fal-ai/fal-ai/playground-v25"},
}

// huggingfaceImageRequest is the OpenAI image request subset this lane reads.
type huggingfaceImageRequest struct {
	Prompt string   `json:"prompt"`
	Model  string   `json:"model"`
	Size   string   `json:"size"`
	N      int      `json:"n"`
	Image  string   `json:"image"`
	Images []string `json:"images"`
}

// huggingfaceImageResponse is the fal answer shape: an `images` array whose
// entries are a URL or an object with a `url`, or a bare `image`.
type huggingfaceImageResponse struct {
	Images []any `json:"images"`
	Image  any   `json:"image"`
}

// isHuggingfaceModel reports whether a resolved provider id belongs to
// HuggingFace (canonical id or its "hf" alias).
func isHuggingfaceModel(provider string) bool {
	return providers.ResolveAlias(provider) == "huggingface"
}

// handleHuggingfaceImage serves /v1/images/generations for huggingface models,
// rotating accounts the same way the Antigravity and NanoBanana lanes do.
func (h *MediaHandler) handleHuggingfaceImage(w http.ResponseWriter, r *http.Request, body []byte, modelInfo *chat.ModelInfo) error {
	var req huggingfaceImageRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return fmt.Errorf("huggingface: invalid request body: %w", err)
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return errors.New("huggingface: missing required field: prompt")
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
		conn, connData, err := h.ChatH.GetBestConnectionWithContext(r.Context(), "huggingface", pinned, excludeIDs, model)
		if err != nil || conn == nil || connData == nil {
			if lastErr != nil {
				return lastErr
			}
			return fmt.Errorf("no active huggingface connection: %w", err)
		}
		if attemptErr := h.tryHuggingfaceImageConn(w, r, &req, prompt, model, conn, connData); attemptErr == nil {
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

// tryHuggingfaceImageConn performs one account attempt: build the target and
// body, post them, and answer in the OpenAI images shape.
func (h *MediaHandler) tryHuggingfaceImageConn(w http.ResponseWriter, r *http.Request, req *huggingfaceImageRequest, prompt, model string, conn *models.ProviderConnection, connData *chat.ConnectionData) (err error) {
	apiKey := chat.ExtractAPIKey(connData)
	if apiKey == "" {
		return fmt.Errorf("no API key found for huggingface connection %s", conn.ID)
	}
	client, clientErr := h.ChatH.GetClientForConnection(connData)
	if clientErr != nil {
		return clientErr
	}

	connID := ""
	if conn != nil {
		connID = conn.ID
	}
	usagetracker.GetTracker().TrackPending(model, "huggingface", connID, true, false)
	defer func() {
		usagetracker.GetTracker().TrackPending(model, "huggingface", connID, false, err != nil)
	}()

	targetURL, payload, buildErr := h.buildHuggingfaceImageRequest(r, model, req, prompt, strings.TrimSpace(connData.BaseURL))
	if buildErr != nil {
		return buildErr
	}

	images, callErr := h.huggingfaceCall(r, client, targetURL, apiKey, payload)
	if callErr != nil {
		return callErr
	}
	writeHuggingfaceImageJSON(w, images)
	if h.Repo != nil && conn != nil {
		_ = h.Repo.UpdateConnectionLastUsed(conn.ID)
	}
	return nil
}

// buildHuggingfaceImageRequest resolves the target URL and body. A per-connection
// base URL marks a self-hosted endpoint (TGI), where the model id is the path
// and the legacy Inference API payload applies; otherwise the model must resolve
// through the router map to a fal-ai path.
func (h *MediaHandler) buildHuggingfaceImageRequest(r *http.Request, model string, req *huggingfaceImageRequest, prompt, customBase string) (string, []byte, error) {
	if customBase != "" {
		// The model id is client-controlled; on a custom endpoint it lands in a
		// URL path verbatim, so reject traversal/query injection.
		if strings.Contains(model, "..") || strings.Contains(model, "//") || strings.ContainsAny(model, "?#") {
			return "", nil, fmt.Errorf("huggingface: invalid model ID %q", model)
		}
		payload, err := h.huggingfaceLegacyBody(r, req, prompt, model, huggingfaceLegacyTask(model))
		if err != nil {
			return "", nil, err
		}
		return strings.TrimRight(customBase, "/") + "/" + model, payload, nil
	}
	entry, ok := huggingfaceImageModelMap[model]
	if !ok {
		return "", nil, fmt.Errorf("huggingface: no HuggingFace router mapping for model %q", model)
	}
	payload, err := huggingfaceFalBody(req, prompt, model, entry)
	if err != nil {
		return "", nil, err
	}
	return strings.TrimRight(huggingfaceRouterBaseURL, "/") + "/" + entry.Path, payload, nil
}

// huggingfaceLegacyTask is the fal task of a mapping when one exists, so a
// self-hosted endpoint still knows whether the request is an edit.
func huggingfaceLegacyTask(model string) string {
	if entry, ok := huggingfaceImageModelMap[model]; ok {
		return entry.Task
	}
	return huggingfaceTaskTextToImage
}

// huggingfaceLegacyBody is the old Inference API payload a self-hosted endpoint
// speaks: {inputs: prompt}, or {inputs: <raw b64>, parameters: {prompt}} for an
// edit.
func (h *MediaHandler) huggingfaceLegacyBody(r *http.Request, req *huggingfaceImageRequest, prompt, model, task string) ([]byte, error) {
	if task != huggingfaceTaskImageToImage {
		return json.Marshal(map[string]any{"inputs": prompt})
	}
	refs := huggingfaceSourceRefs(req)
	if len(refs) == 0 {
		return nil, huggingfaceMissingImage(model)
	}
	b64, err := h.huggingfaceRawBase64(r, refs[0])
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"inputs":     b64,
		"parameters": map[string]any{"prompt": prompt},
	})
}

// huggingfaceFalBody is the fal-ai JSON: prompt and sync_mode always, num_images
// when more than one was asked, image_size when the size is "WxH", and the
// source image (under the mapping's field) for an edit.
func huggingfaceFalBody(req *huggingfaceImageRequest, prompt, model string, entry huggingfaceImageMapping) ([]byte, error) {
	body := map[string]any{
		"prompt":    prompt,
		"sync_mode": true,
	}
	if req.N > 1 {
		body["num_images"] = req.N
	}
	if size := huggingfaceFalImageSize(req.Size); size != nil {
		body["image_size"] = size
	}
	if entry.Task == huggingfaceTaskImageToImage {
		refs := huggingfaceSourceRefs(req)
		if len(refs) == 0 {
			return nil, huggingfaceMissingImage(model)
		}
		field := entry.ImageField
		if field == "" {
			field = huggingfaceFieldImageURLs
		}
		if field == huggingfaceFieldImageURL {
			body[field] = huggingfaceFalImageRef(refs[0])
		} else {
			images := make([]string, 0, len(refs))
			for _, ref := range refs {
				images = append(images, huggingfaceFalImageRef(ref))
			}
			body[field] = images
		}
	}
	return json.Marshal(body)
}

// huggingfaceSourceRefs collects the source images that turn a generation into
// an edit, in the order the caller sent them.
func huggingfaceSourceRefs(req *huggingfaceImageRequest) []string {
	refs := make([]string, 0, len(req.Images)+1)
	if img := strings.TrimSpace(req.Image); img != "" {
		refs = append(refs, img)
	}
	for _, img := range req.Images {
		if trimmed := strings.TrimSpace(img); trimmed != "" {
			refs = append(refs, trimmed)
		}
	}
	return refs
}

// huggingfaceFalImageRef leaves a URL or data URI as-is; a bare base64 string
// becomes a PNG data URI, which is what fal accepts.
func huggingfaceFalImageRef(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "data:") {
		return value
	}
	return "data:image/png;base64," + value
}

// huggingfaceFalImageSize maps an OpenAI "WxH" size onto fal's {width,height};
// anything else (including "auto" and aspect ratios) is left to the provider.
func huggingfaceFalImageSize(size string) map[string]int {
	before, after, ok := strings.Cut(strings.TrimSpace(size), "x")
	if !ok {
		return nil
	}
	width, widthErr := strconv.Atoi(before)
	height, heightErr := strconv.Atoi(after)
	if widthErr != nil || heightErr != nil {
		return nil
	}
	if !huggingfaceDimension(width) || !huggingfaceDimension(height) {
		return nil
	}
	return map[string]int{"width": width, "height": height}
}

// huggingfaceDimension matches the upstream 2..5 digit bound.
func huggingfaceDimension(n int) bool {
	return n >= 10 && n <= 99999
}

func huggingfaceMissingImage(model string) error {
	return fmt.Errorf("huggingface: model %q requires a source image; send it as \"image\" (or \"images\") in the request body", model)
}

// huggingfaceCall posts the payload and returns one base64 image per image the
// provider answered with.
func (h *MediaHandler) huggingfaceCall(r *http.Request, client *http.Client, targetURL, apiKey string, payload []byte) ([]string, error) {
	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("huggingface: create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	handlerutil.SetAuthHeader(httpReq, apiKey, "Authorization", "bearer")

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("huggingface: request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, huggingfaceResponseMaxBytes+1))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("huggingface: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		return h.huggingfaceParseJSON(r, raw)
	}
	return huggingfaceRawBodyToBase64(raw)
}

// huggingfaceParseJSON reads fal's {"images":[{"url":...}]} (or a bare "image")
// and converts each entry to base64.
func (h *MediaHandler) huggingfaceParseJSON(r *http.Request, raw []byte) ([]string, error) {
	var answer huggingfaceImageResponse
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("huggingface: decode provider response: %w", err)
	}
	refs := answer.Images
	if len(refs) == 0 && answer.Image != nil {
		refs = []any{answer.Image}
	}
	images := make([]string, 0, len(refs))
	for _, ref := range refs {
		b64, err := h.huggingfaceRefToBase64(r, huggingfaceRefURL(ref))
		if err != nil {
			return nil, err
		}
		if b64 != "" {
			images = append(images, b64)
		}
	}
	if len(images) == 0 {
		return nil, errors.New("huggingface: provider returned no image")
	}
	return images, nil
}

// huggingfaceRefURL reads a URL out of a fal image entry, which may be a bare
// string or an object with a "url" field.
func huggingfaceRefURL(ref any) string {
	switch value := ref.(type) {
	case string:
		return value
	case map[string]any:
		if u, ok := value["url"].(string); ok {
			return u
		}
	}
	return ""
}

// huggingfaceRefToBase64 decodes a data URI inline and fetches an http(s) URL.
func (h *MediaHandler) huggingfaceRefToBase64(r *http.Request, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", nil
	}
	if strings.HasPrefix(ref, "data:") {
		if idx := strings.Index(ref, ";base64,"); idx >= 0 {
			return ref[idx+len(";base64,"):], nil
		}
		return "", nil
	}
	return h.huggingfaceFetchBase64(r, ref)
}

// huggingfaceRawBase64 is the edit-input rule for a legacy self-hosted endpoint:
// a data URI or a bare base64 string is the raw image; a remote URL is fetched.
func (h *MediaHandler) huggingfaceRawBase64(r *http.Request, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "data:") {
		if idx := strings.Index(ref, ";base64,"); idx >= 0 {
			return ref[idx+len(";base64,"):], nil
		}
		return "", nil
	}
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		return h.huggingfaceFetchBase64(r, ref)
	}
	return ref, nil
}

// huggingfaceFetchBase64 downloads an image the provider handed back. The fetch
// is bounded in time and in size and honours the request context.
func (h *MediaHandler) huggingfaceFetchBase64(r *http.Request, rawURL string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("huggingface: invalid image url %q: %w", rawURL, err)
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname())) {
		return "", fmt.Errorf("huggingface: refusing non-https image url %q", rawURL)
	}
	ctx, cancel := context.WithTimeout(r.Context(), huggingfaceImageFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("huggingface: create image request: %w", err)
	}
	resp, err := h.Client.Do(req)
	if err != nil {
		return "", fmt.Errorf("huggingface: fetch image: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("huggingface: fetch image: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, huggingfaceResponseMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("huggingface: read image: %w", err)
	}
	if len(data) == 0 {
		return "", errors.New("huggingface: provider returned no image")
	}
	if int64(len(data)) > huggingfaceResponseMaxBytes {
		return "", fmt.Errorf("huggingface: image exceeds %d bytes", huggingfaceResponseMaxBytes)
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

// huggingfaceRawBodyToBase64 turns a raw image body into b64_json, refusing a
// response the lane read past its size bound.
func huggingfaceRawBodyToBase64(raw []byte) ([]string, error) {
	if len(raw) == 0 {
		return nil, errors.New("huggingface: provider returned no image")
	}
	if int64(len(raw)) > huggingfaceResponseMaxBytes {
		return nil, fmt.Errorf("huggingface: image exceeds %d bytes", huggingfaceResponseMaxBytes)
	}
	return []string{base64.StdEncoding.EncodeToString(raw)}, nil
}

// writeHuggingfaceImageJSON answers the caller in the OpenAI images shape.
func writeHuggingfaceImageJSON(w http.ResponseWriter, images []string) {
	data := make([]map[string]any, 0, len(images))
	for _, b64 := range images {
		data = append(data, map[string]any{"b64_json": b64})
	}
	payload := map[string]any{
		"created": time.Now().Unix(),
		"data":    data,
	}
	out, err := json.Marshal(payload)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, fmt.Sprintf("huggingface: encode response: %v", err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}
