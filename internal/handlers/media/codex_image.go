package media

import (
	"bytes"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"nox9go/proxy/internal/handlers/chat"
	"nox9go/proxy/internal/handlerutil"
	"nox9go/proxy/internal/log"
	"nox9go/proxy/internal/models"
	"nox9go/proxy/internal/providers"
	"nox9go/proxy/internal/usagetracker"
)

// Codex has no image endpoint of its own: its image models are Responses-API
// models that emit an image_generation_call item. Before this lane existed a
// /v1/images/generations request for one of them fell through the generic
// forwarder and was POSTed to <base>/v1/images/generations, which the ChatGPT
// backend does not serve — and, because nothing parsed the upstream frames,
// every Codex image turn was recorded with zero tokens. Upstream parity:
// open-sse/handlers/imageProviders/codex.js, and commit e10da160 for the usage
// accounting this lane threads through the response path.

const (
	codexImageModelSuffix = "-image"
	codexImageRefDetail   = "high"
	// The gpt-image-* ids name the tool's own model, so the Responses call is
	// answered by the main model and the id travels in the tool definition.
	codexImagesMainModel = providers.CodexImagesMainModel
	// Some ChatGPT accounts reject the main model outright, so upstream retries
	// the same request once on this fallback (CODEX_IMAGES_FALLBACK_MAIN_MODEL).
	codexImagesFallbackMainModel = "gpt-5.6-terra"
	// The rejection text that identifies the plan gate, matched case-insensitively
	// like upstream's CODEX_MODEL_UNSUPPORTED_RE.
	codexModelUnsupportedText = "model is not supported when using codex"
	// codexNativeImagesPath is the native Images endpoint, reached by replacing
	// the Responses suffix of the configured Codex endpoint.
	codexNativeImagesPath = "images/generations"
)

var codexToolImageModels = map[string]bool{
	"gpt-image-1.5":          true,
	"gpt-image-2":            true,
	"gpt-image-2.5":          true,
	"gpt-image-2.5-flare":    true,
	"gpt-image-2.5-sunburst": true,
}

// codexImageRequest is the OpenAI image shape a caller posts, plus the
// reference images the Responses content array carries.
type codexImageRequest struct {
	Prompt       string   `json:"prompt"`
	Model        string   `json:"model"`
	Image        string   `json:"image"`
	Images       []string `json:"images"`
	ImageDetail  string   `json:"image_detail"`
	Size         string   `json:"size"`
	Quality      string   `json:"quality"`
	Background   string   `json:"background"`
	OutputFormat string   `json:"output_format"`
	// N is parsed only so the caller's copy of the field is not silently
	// dropped: upstream answers with exactly one image regardless, and
	// returning two would mean a second Responses round trip.
	N int `json:"n"`
}

// codexImageUsage is the recorded shape. Cached and reasoning tokens are
// carried only when the upstream sent usable integers, mirroring
// normalizeResponsesUsage.
type codexImageUsage struct {
	PromptTokens     int  `json:"prompt_tokens"`
	CompletionTokens int  `json:"completion_tokens"`
	TotalTokens      int  `json:"total_tokens"`
	CachedTokens     *int `json:"cached_tokens,omitempty"`
	ReasoningTokens  *int `json:"reasoning_tokens,omitempty"`
}

// handleCodexImage serves a Codex image generation request through the
// Responses API, rotating accounts in the same shape as the Antigravity image
// lane.
func (h *MediaHandler) handleCodexImage(w http.ResponseWriter, r *http.Request, body []byte, modelInfo *chat.ModelInfo) error {
	var req codexImageRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return fmt.Errorf("parse codex image request: %w", err)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return fmt.Errorf("missing required field: prompt")
	}

	// The router already resolved the model id for this request, so that is the
	// authoritative spelling; the raw body field only fills in for a direct
	// call, where it may still carry the provider prefix a client typed.
	model := modelInfo.Model
	if model == "" {
		model = strings.TrimSpace(req.Model)
		model = strings.TrimPrefix(model, modelInfo.Provider+"/")
		model = strings.TrimPrefix(model, "cx/")
	}
	cleanModel, responsesModel, toolModel := codexImageModels(model)

	pinned := modelInfo.ConnectionID
	if pinned == "" {
		pinned = imagePinnedConnectionID(r)
	}
	usePinned := pinned != ""
	var excludeIDs []string
	var lastErr error
	for {
		conn, connData, err := h.ChatH.GetBestConnectionWithContext(r.Context(), "codex", pinned, excludeIDs, cleanModel)
		if err != nil || conn == nil {
			if lastErr != nil {
				return lastErr
			}
			return fmt.Errorf("no active connection for codex: %w", err)
		}
		attemptErr := h.tryCodexImageConn(w, r, &req, cleanModel, responsesModel, toolModel, conn, connData)
		if attemptErr == nil {
			return nil
		}
		lastErr = attemptErr
		if usePinned {
			return lastErr
		}
		excludeIDs = append(excludeIDs, conn.ID)
	}
}

// codexImageModels splits the catalog id into the model that answers the
// Responses call and the image-generation tool model it carries, mirroring
// resolveCodexImageModels upstream.
func codexImageModels(model string) (cleanModel, responsesModel, toolModel string) {
	model = strings.TrimSpace(model)
	if codexToolImageModels[model] {
		return model, codexImagesMainModel, model
	}
	stripped := strings.TrimSuffix(model, codexImageModelSuffix)
	return stripped, stripped, ""
}

// codexImageRefs normalizes the caller's reference images into data URLs or
// remote URLs the Responses content array accepts.
func codexImageRefs(req *codexImageRequest) []string {
	refs := make([]string, 0, len(req.Images)+1)
	for _, img := range req.Images {
		if url := codexImageDataURL(img); url != "" {
			refs = append(refs, url)
		}
	}
	if single := codexImageDataURL(req.Image); single != "" {
		refs = append(refs, single)
	}
	return refs
}

// codexImageDataURL passes an already-addressable input through untouched and
// wraps a bare base64 payload, which is what the dashboard and most clients
// post.
func codexImageDataURL(input string) string {
	input = strings.TrimSpace(input)
	if input == "" {
		return ""
	}
	if strings.HasPrefix(input, "data:image/") {
		return input
	}
	if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
		return input
	}
	return "data:image/png;base64," + input
}

// codexImageContent builds the Responses message content: each reference is
// bracketed by a text marker so the model can tell the images apart, then the
// prompt.
func codexImageContent(prompt string, refs []string, detail string) []any {
	content := make([]any, 0, len(refs)*3+1)
	for i, ref := range refs {
		content = append(content,
			map[string]any{"type": "input_text", "text": fmt.Sprintf("<image name=image%d>", i+1)},
			map[string]any{"type": "input_image", "image_url": ref, "detail": detail},
			map[string]any{"type": "input_text", "text": "</image>"},
		)
	}
	return append(content, map[string]any{"type": "input_text", "text": prompt})
}

// codexImageBody assembles the Responses request upstream sends.
func codexImageBody(req *codexImageRequest, responsesModel, toolModel string) ([]byte, error) {
	detail := req.ImageDetail
	if detail == "" {
		detail = codexImageRefDetail
	}
	outputFormat := strings.ToLower(req.OutputFormat)
	if outputFormat == "" {
		outputFormat = "png"
	}

	imageTool := map[string]any{
		"type":          "image_generation",
		"output_format": outputFormat,
	}
	refs := codexImageRefs(req)
	toolChoice := any("auto")
	if toolModel != "" {
		action := "generate"
		if len(refs) > 0 {
			action = "edit"
		}
		imageTool["action"] = action
		imageTool["model"] = toolModel
		toolChoice = map[string]any{"type": "image_generation"}
	}
	for key, value := range map[string]string{"size": req.Size, "quality": req.Quality, "background": req.Background} {
		if value != "" {
			imageTool[key] = value
		}
	}

	payload := map[string]any{
		"model":               responsesModel,
		"instructions":        "",
		"input":               []any{map[string]any{"type": "message", "role": "user", "content": codexImageContent(req.Prompt, refs, detail)}},
		"tools":               []any{imageTool},
		"tool_choice":         toolChoice,
		"parallel_tool_calls": false,
		"prompt_cache_key":    uuid.New().String(),
		"stream":              true,
		"store":               false,
	}
	if toolModel != "" {
		// The tool path is the only one that has to be told to think, and the
		// Responses lane rejects a null reasoning object.
		payload["reasoning"] = map[string]any{"effort": "medium", "summary": "auto"}
	}

	out, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal codex image body: %w", err)
	}
	return out, nil
}

// tryCodexImageConn performs one Codex image attempt and writes the response.
func (h *MediaHandler) tryCodexImageConn(w http.ResponseWriter, r *http.Request, req *codexImageRequest, cleanModel, responsesModel, toolModel string, conn *models.ProviderConnection, connData *chat.ConnectionData) error {
	// ChatGPT Free has the image_generation tool stripped server-side, so the
	// turn can only end in 400 "Tool choice 'image_generation' not found".
	// Upstream skips such a credential in selection (canUseCredentials) so the
	// rotation reaches an account that can actually answer.
	if codexPlanFree(connData) {
		return fmt.Errorf("codex connection %s is ChatGPT Free: image generation needs Plus/Pro, the image_generation tool is stripped server-side", conn.ID)
	}
	apiKey := chat.ExtractAPIKey(connData)
	if apiKey == "" {
		return fmt.Errorf("no API key found for codex connection %s", conn.ID)
	}
	refreshed, _, err := h.ChatH.RefreshOAuthTokenIfExpired(conn.ID, apiKey)
	if err == nil && refreshed != "" {
		apiKey = refreshed
	}

	providerCfg, err := h.ChatH.GetProviderConfig("codex", connData)
	if err != nil {
		return fmt.Errorf("get codex config: %w", err)
	}
	targetURL := strings.TrimRight(providerCfg.BaseURL, "/")
	if connData != nil && strings.TrimSpace(connData.BaseURL) != "" {
		targetURL = strings.TrimRight(strings.TrimSpace(connData.BaseURL), "/")
	}
	if targetURL == "" {
		return fmt.Errorf("no Codex responses endpoint configured")
	}

	// The native Images endpoint is preferred for a GPT Image model the caller
	// asked nothing of that it would ignore: the Responses image_generation path
	// has returned unsupported `complexity=medium` errors for GPT Image models,
	// for edits too.
	if toolModel != "" && codexNativeApplies(req) {
		return h.tryCodexNativeImage(w, r, req, cleanModel, toolModel, conn, connData, targetURL, apiKey, providerCfg)
	}

	payload, err := codexImageBody(req, responsesModel, toolModel)
	if err != nil {
		return err
	}

	resp, status, errBody, err := h.codexImageAttempt(r, connData, targetURL, apiKey, providerCfg, payload, responsesModel, toolModel)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return h.codexImageUpstreamError(r, status, errBody, conn, cleanModel)
	}
	defer resp.Body.Close()

	image, usage := parseCodexImageStream(resp.Body)
	if image == "" {
		return fmt.Errorf("Codex did not return an image. Account may not be entitled (Plus/Pro required).")
	}

	h.recordCodexImageUsage(usage, cleanModel, conn, connData)
	h.finishCodexImageConn(conn, cleanModel)
	return writeCodexImageJSON(w, image, "")
}

// codexImageAttempt posts one Responses payload and returns the response the
// caller must parse, or the status and body of the rejection that must lock the
// account. A plan-gate rejection of a tool-hosted request is retried here, once,
// before anything is locked or billed — so a recovered turn behaves exactly like
// a first-try success, mirroring buildFallbackBody upstream
// (open-sse/handlers/imageProviders/codex.js).
func (h *MediaHandler) codexImageAttempt(r *http.Request, connData *chat.ConnectionData, targetURL, apiKey string, providerCfg *providers.ProviderConfig, payload []byte, responsesModel, toolModel string) (*http.Response, int, []byte, error) {
	resp, err := h.postCodexImage(r, connData, targetURL, apiKey, providerCfg, payload)
	if err != nil {
		return nil, 0, nil, err
	}
	if resp.StatusCode == http.StatusOK {
		return resp, resp.StatusCode, nil, nil
	}
	errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	fallback, err := codexImagePlanGateBody(payload, resp.StatusCode, errBody, responsesModel, toolModel)
	if err != nil || fallback == nil {
		return nil, resp.StatusCode, errBody, err
	}

	resp, err = h.postCodexImage(r, connData, targetURL, apiKey, providerCfg, fallback)
	if err != nil {
		return nil, 0, nil, err
	}
	if resp.StatusCode == http.StatusOK {
		return resp, resp.StatusCode, nil, nil
	}
	errBody, _ = io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return nil, resp.StatusCode, errBody, nil
}

// codexAccountID reads the ChatGPT account id the OAuth flow stores on the
// connection. The codex backend rejects a call that does not repeat it in the
// chatgpt-account-id header (internal/handlers/oauth/codex_account.go).
func codexAccountID(connData *chat.ConnectionData) string {
	if connData == nil {
		return ""
	}
	for _, key := range []string{"chatgptAccountId", "chatgpt_account_id"} {
		if value, ok := connData.ProviderSpecificData[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
// codexPlanFree reports whether the connection's ChatGPT plan is Free. Upstream
// refuses such a credential before dialing (canUseCredentials: plan !== "free")
// and allows an unknown plan, so an account stored without plan claims keeps
// working.
func codexPlanFree(connData *chat.ConnectionData) bool {
	if connData == nil {
		return false
	}
	for _, key := range []string{"chatgptPlanType", "chatgpt_plan_type"} {
		if value, ok := connData.ProviderSpecificData[key].(string); ok && strings.EqualFold(strings.TrimSpace(value), "free") {
			return true
		}
	}
	return false
}

// postCodexImage sends one already-built Responses payload to the Codex
// endpoint with the connection's credentials.
func (h *MediaHandler) postCodexImage(r *http.Request, connData *chat.ConnectionData, targetURL, apiKey string, providerCfg *providers.ProviderConfig, payload []byte) (*http.Response, error) {
	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create codex image request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream, application/json")
	for k, v := range providerCfg.StaticHeaders {
		httpReq.Header.Set(k, v)
	}
	if accountID := codexAccountID(connData); accountID != "" {
		httpReq.Header.Set("chatgpt-account-id", accountID)
	}
	handlerutil.SetAuthHeader(httpReq, apiKey, providerCfg.AuthHeader, providerCfg.AuthScheme)

	client, clientErr := h.ChatH.GetClientForConnection(connData)
	if clientErr != nil {
		return nil, clientErr
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("codex image request failed: %w", err)
	}
	return resp, nil
}

// codexImagePlanGateBody mirrors buildFallbackBody upstream: only a tool-hosted
// request — the body's model is the main model and tools[0].model carries the
// GPT Image id — answering 400 that names the unsupported Codex model is
// rewritten once onto the fallback main model. Every other status, text or
// request shape returns nil, so nothing is retried.
func codexImagePlanGateBody(payload []byte, status int, errBody []byte, responsesModel, toolModel string) ([]byte, error) {
	if status != http.StatusBadRequest || toolModel == "" || responsesModel != codexImagesMainModel {
		return nil, nil
	}
	if !strings.Contains(strings.ToLower(string(errBody)), codexModelUnsupportedText) {
		return nil, nil
	}
	var body map[string]any
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, fmt.Errorf("parse codex image body for fallback: %w", err)
	}
	body["model"] = codexImagesFallbackMainModel
	out, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal codex image fallback body: %w", err)
	}
	return out, nil
}

// codexNativeApplies reports whether the native Images endpoint can serve the
// request: a tool image model with no reference images and only output
// controls that endpoint honours. Native has been observed answering one
// auto-sized PNG whatever n, size or output_format asked for, so a request that
// wants something else keeps the Responses path rather than being rerouted to a
// transport that cannot honour it (upstream shouldUseNativeGeneration).
func codexNativeApplies(req *codexImageRequest) bool {
	if len(codexImageRefs(req)) > 0 {
		return false
	}
	if req.N != 0 && req.N != 1 {
		return false
	}
	if req.Size != "" && req.Size != "auto" {
		return false
	}
	if req.OutputFormat != "" && strings.ToLower(req.OutputFormat) != "png" {
		return false
	}
	if req.Background != "" && req.Background != "auto" && req.Background != "opaque" {
		return false
	}
	switch req.Quality {
	case "", "auto", "low", "medium", "high":
		return true
	default:
		return false
	}
}

// codexNativeImagesURL derives the native Images endpoint from the Responses
// endpoint the provider configures, so a connection pointing at a fake host
// keeps both paths on that host (upstream CODEX_IMAGES_GENERATIONS_URL).
func codexNativeImagesURL(responsesURL string) string {
	trimmed := strings.TrimRight(responsesURL, "/")
	if base, ok := strings.CutSuffix(trimmed, "/responses"); ok {
		return base + "/" + codexNativeImagesPath
	}
	return trimmed + "/" + codexNativeImagesPath
}

// codexNativeImageBody builds the native Images request. n, size and
// output_format are pinned to what the endpoint honours; quality and background
// default to auto the way upstream does.
func codexNativeImageBody(req *codexImageRequest, toolModel string) ([]byte, error) {
	quality := req.Quality
	if quality == "" {
		quality = "auto"
	}
	background := req.Background
	if background == "" {
		background = "auto"
	}
	payload := map[string]any{
		"model":         toolModel,
		"prompt":        req.Prompt,
		"n":             1,
		"size":          "auto",
		"quality":       quality,
		"background":    background,
		"output_format": "png",
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal codex native image body: %w", err)
	}
	return out, nil
}

// tryCodexNativeImage serves a GPT Image model from the native Images endpoint.
// It is a single send: the plan-gate rewrite belongs to the Responses main
// model, which this path never sends.
func (h *MediaHandler) tryCodexNativeImage(w http.ResponseWriter, r *http.Request, req *codexImageRequest, cleanModel, toolModel string, conn *models.ProviderConnection, connData *chat.ConnectionData, responsesURL, apiKey string, providerCfg *providers.ProviderConfig) error {
	payload, err := codexNativeImageBody(req, toolModel)
	if err != nil {
		return err
	}

	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, codexNativeImagesURL(responsesURL), bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("create codex native image request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range providerCfg.StaticHeaders {
		httpReq.Header.Set(k, v)
	}
	if accountID := codexAccountID(connData); accountID != "" {
		httpReq.Header.Set("chatgpt-account-id", accountID)
	}
	handlerutil.SetAuthHeader(httpReq, apiKey, providerCfg.AuthHeader, providerCfg.AuthScheme)

	client, clientErr := h.ChatH.GetClientForConnection(connData)
	if clientErr != nil {
		return clientErr
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("codex native image request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return h.codexImageUpstreamError(r, resp.StatusCode, errBody, conn, cleanModel)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read codex native image response: %w", err)
	}
	imageB64, imageURL, usage, err := codexNativeImageResponse(raw)
	if err != nil {
		return err
	}

	h.recordCodexImageUsage(usage, cleanModel, conn, connData)
	h.finishCodexImageConn(conn, cleanModel)
	return writeCodexImageJSON(w, imageB64, imageURL)
}

// codexNativeImageResponse reads the native Images payload: an OpenAI images
// object carrying data[0].b64_json when the endpoint returns the bytes, or
// data[0].url when it returns a URL instead. Anything else is an error and
// records nothing. The usage object is validated by the same normalizer the
// Responses stream uses, so unusable counters record no row
// (upstream readImageUsage).
func codexNativeImageResponse(raw []byte) (string, string, *codexImageUsage, error) {
	var payload struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
			URL     string `json:"url"`
		} `json:"data"`
		Usage any `json:"usage"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", "", nil, fmt.Errorf("parse codex native image response: %w", err)
	}
	usage := normalizeCodexImageUsage(payload.Usage)
	if len(payload.Data) == 0 {
		return "", "", usage, fmt.Errorf("Codex Images API returned no image.")
	}
	imageB64, imageURL := payload.Data[0].B64JSON, payload.Data[0].URL
	if imageB64 == "" && imageURL == "" {
		return "", "", usage, fmt.Errorf("Codex Images API returned no image.")
	}
	return imageB64, imageURL, usage, nil
}

// codexImageUpstreamError classifies a failed upstream response and locks the
// account so the rotation moves on instead of hammering it. A probe reads
// production state to decide what to display and must never clear or extend it.
func (h *MediaHandler) codexImageUpstreamError(r *http.Request, status int, body []byte, conn *models.ProviderConnection, cleanModel string) error {
	text := string(body)
	if len(text) > 300 {
		text = text[:300]
	}
	log.Warn("media", "codex image error", "status", status, "body", text)
	if h.Repo != nil && conn != nil && !handlerutil.IsProbeContext(r.Context()) {
		if classification := providers.ClassifyError(status, text, 0); classification.ShouldFallback {
			cooldownSec := max(classification.CooldownMs/1000, 1)
			_ = h.Repo.LockConnectionModel(conn.ID, cleanModel, cooldownSec, classification.NewBackoffLevel)
		}
	}
	return fmt.Errorf("codex image failed with status %d: %s", status, text)
}

// finishCodexImageConn marks the account used and records the recent request
// the dashboard shows.
func (h *MediaHandler) finishCodexImageConn(conn *models.ProviderConnection, cleanModel string) {
	if h.Repo != nil && conn != nil {
		h.Repo.UpdateConnectionLastUsed(conn.ID)
	}
	usagetracker.GetTracker().PushRecent(usagetracker.RecentRequest{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Model:     cleanModel,
		Provider:  "codex",
		Status:    "ok",
	}, h.Repo)
}

// recordCodexImageUsage writes the token row the upstream reported. An image
// turn with no usage is recorded as nothing at all rather than as zeros: a zero
// row is indistinguishable from a turn that was never billed.
func (h *MediaHandler) recordCodexImageUsage(usage *codexImageUsage, cleanModel string, conn *models.ProviderConnection, connData *chat.ConnectionData) {
	if usage == nil || h.Repo == nil {
		return
	}
	connID := ""
	if conn != nil {
		connID = conn.ID
	}
	connKey := ""
	if connData != nil {
		connKey = chat.ExtractAPIKey(connData)
	}
	cached := 0
	if usage.CachedTokens != nil {
		cached = *usage.CachedTokens
	}
	reasoning := 0
	if usage.ReasoningTokens != nil {
		reasoning = *usage.ReasoningTokens
	}
	meta := fmt.Sprintf(`{"provider":"codex","model":"%s","connectionId":"%s"}`, cleanModel, connID)
	tokens := fmt.Sprintf(`{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d,"cached_tokens":%d,"reasoning_tokens":%d}`,
		usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens, cached, reasoning)
	if err := h.Repo.InsertUsageHistory("codex", cleanModel, connID, maskMediaAPIKey(connKey), "/v1/images/generations",
		usage.PromptTokens, usage.CompletionTokens, 0, "success", usage.TotalTokens, meta, tokens); err != nil {
		log.Error("media", "codex image usage insert failed", "error", err)
	}
}

// maskMediaAPIKey hides everything but the tail of a key before it reaches the
// usage table.
func maskMediaAPIKey(key string) string {
	if len(key) <= 8 {
		return key
	}
	return strings.Repeat("*", len(key)-4) + key[len(key)-4:]
}

// writeCodexImageJSON answers a caller in the OpenAI image shape, carrying the
// base64 bytes when the lane has them and the URL when the native endpoint
// answered a link instead.
func writeCodexImageJSON(w http.ResponseWriter, imageB64, imageURL string) error {
	item := map[string]any{}
	if imageB64 != "" {
		item["b64_json"] = imageB64
	}
	if imageURL != "" {
		item["url"] = imageURL
	}
	payload := map[string]any{
		"created": time.Now().Unix(),
		"data":    []any{item},
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal codex image response: %w", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
	return nil
}
