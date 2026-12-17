package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"nox9go/proxy/internal/providers"
)

// ImageLane is the single image-generation entry point this tool calls. It is
// the gateway's own /v1/images/generations handler, invoked in process: the
// tool needs no engine API key and opens no socket, and the lane keeps every
// routing, account-rotation and error decision it already makes for a real
// HTTP caller. Declared as an interface so a test can answer without a
// provider.
type ImageLane interface {
	HandleImages(w http.ResponseWriter, r *http.Request)
}

// dedicatedImageProviders is the preference order of the providers that have a
// dedicated image executor and a catalogued image model
// (internal/handlers/media: codex, cloudflare-ai, replicate), aliases included.
// A retired provider is not listed: its lane is closed, so listing it would
// only make the tool spend a candidate slot on a refusal.
var dedicatedImageProviders = []string{"codex", "cx", "cloudflare-ai", "cf", "replicate"}

// openAIShapedImageProviders is the preference order of the providers that
// answer /v1/images/generations through the shared OpenAI-compatible adapter
// (upstream open-sse/handlers/imageProviders builds one adapter for exactly
// these), aliases included. It is a separate list from the dedicated one
// because not every provider carrying a registry ImageURL speaks that protocol:
// stability-ai, black-forest-labs, fal-ai, sdwebui, comfyui, huggingface and
// runwayml take their own request shapes and must not become candidates.
var openAIShapedImageProviders = []string{"openai", "oa", "minimax", "mm", "openrouter", "or", "recraft", "vercel-ai-gateway", "vercel", "xai", "sensenova", "sn"}

// imageProviders flattens the lanes in the order the tool tries them: the
// dedicated executors first, the OpenAI-shaped forwarder behind them.
var imageProviders = append(append([]string{}, dedicatedImageProviders...), openAIShapedImageProviders...)

// maxImageCandidatesPerLane bounds one tool call per lane. The bound is per
// lane, not per call: a lane whose accounts all fail must not spend the whole
// budget before the other lane is reached, and one provider's accounts must not
// either (see imageCandidates).
const maxImageCandidatesPerLane = 3

// imageCandidate is one provider/model/account the tool may ask for an image.
type imageCandidate struct {
	Provider     string
	Model        string
	ConnectionID string
}

// imageTool declares generate_image: the only tool that spends a provider's
// own quota, because it asks the upstream to generate an image.
func imageTool() Tool {
	return Tool{
		Name:        "generate_image",
		Description: "Generate an image from a text prompt using one of the gateway's active image-capable provider connections. Dedicated executors are tried first (codex, cloudflare-ai, replicate), then the providers that answer the OpenAI-shaped images endpoint (openai, minimax, openrouter, recraft, vercel-ai-gateway, xai, sensenova). Falls through to the next capable provider when one fails. This spends the provider's own quota.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"prompt"},
			"properties": map[string]any{
				"prompt": map[string]any{"type": "string", "description": "Text description of the image to generate."},
				"model":  map[string]any{"type": "string", "description": "Model id to use. Omit to pick an image-capable model from the active connections."},
				"size":   map[string]any{"type": "string", "description": "Requested image size, e.g. 1024x1024."},
				"n":      map[string]any{"type": "integer", "description": "Number of images to request."},
			},
		},
	}
}

// generateImage resolves a candidate, calls the image lane in process and
// returns the image the provider produced.
func (h *Handler) generateImage(args map[string]any) CallToolResult {
	if h.imageGen == nil {
		return errorResult("image generation is not enabled in this build")
	}

	prompt := argumentString(args, "prompt")
	if prompt == "" {
		return errorResult("generate_image requires a prompt")
	}

	var candidates []imageCandidate
	if model := argumentString(args, "model"); model != "" {
		// An explicit model is the caller's choice: send exactly it, once, and
		// leave account selection to the lane.
		candidates = []imageCandidate{{Model: model}}
	} else {
		resolved, err := h.imageCandidates()
		if err != nil {
			return errorResult(fmt.Sprintf("failed to read connections: %v", err))
		}
		if len(resolved) == 0 {
			return errorResult("no active connection can generate an image; connect one of " + imageProviderAdvice())
		}
		candidates = resolved
	}

	var lastErr error
	for _, candidate := range candidates {
		result, err := h.generateImageWith(candidate, prompt, args)
		if err == nil {
			return result
		}
		lastErr = err
	}
	return errorResult(fmt.Sprintf("every image candidate failed; last error: %v", lastErr))
}

// imageCandidates lists the active connections that can answer an image
// request, one candidate per provider, ordered by provider preference: the
// dedicated lane first, then the OpenAI-shaped one, each bounded by
// maxImageCandidatesPerLane.
//
// One candidate per provider, not per connection: a provider with several
// accounts is the lane's own account-rotation problem, and taking one candidate
// each is what keeps one provider's accounts from filling the budget while an
// active, working provider is never asked. That was the live failure behind the
// widening: four cloudflare-ai accounts spent the whole candidate list.
func (h *Handler) imageCandidates() ([]imageCandidate, error) {
	conns, err := h.repo.GetProviderConnections("", true)
	if err != nil {
		return nil, err
	}

	// The connection each provider answers from: the lowest id, so the pick is
	// deterministic whatever order the repository returns rows in.
	byProvider := make(map[string]string, len(conns))
	for _, conn := range conns {
		if conn == nil {
			continue
		}
		if id, ok := byProvider[conn.Provider]; !ok || conn.ID < id {
			byProvider[conn.Provider] = conn.ID
		}
	}

	out := make([]imageCandidate, 0, len(imageProviders))
	out = append(out, laneCandidates(dedicatedImageProviders, byProvider)...)
	out = append(out, laneCandidates(openAIShapedImageProviders, byProvider)...)
	return out, nil
}

// laneCandidates returns at most maxImageCandidatesPerLane candidates for one
// lane, in the lane's own preference order.
func laneCandidates(lane []string, byProvider map[string]string) []imageCandidate {
	out := make([]imageCandidate, 0, maxImageCandidatesPerLane)
	for _, provider := range lane {
		if len(out) == maxImageCandidatesPerLane {
			break
		}
		connectionID, connected := byProvider[provider]
		if !connected {
			continue
		}
		model := firstImageModel(provider)
		if model == "" {
			continue
		}
		out = append(out, imageCandidate{Provider: provider, Model: model, ConnectionID: connectionID})
	}
	return out
}

// imageProviderAdvice names what an operator can connect to make this tool
// work, in the tool's own preference order. It only names a provider the catalog
// can resolve an image model for, because that is the condition a provider has
// to meet to become a candidate at all: naming replicate (no catalogue image
// model) would send the operator to a connection that changes nothing.
func imageProviderAdvice() string {
	names := make([]string, 0, len(imageProviders))
	for _, provider := range imageProviders {
		if _, isAlias := providers.ProviderAliasMap[provider]; isAlias {
			continue
		}
		if firstImageModel(provider) == "" {
			continue
		}
		names = append(names, provider)
	}
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// firstImageModel returns the provider's first model declared as an image
// model, or "" when nothing in its catalogue is one. The generated catalogue's
// kind is authoritative; the capability overlay is the fallback for a provider
// whose image models carry no kind there (sensenova declares ImageOutput on
// sensenova-u1.5-lite/fast and answers 200 for them). Provider lookup goes
// through GetProviderModels so a connection stored under an alias ("sn", "oa")
// resolves the same catalogue as its canonical id.
func firstImageModel(provider string) string {
	canonical := providers.ResolveAlias(provider)
	models := providers.GetProviderModels(canonical)
	for _, model := range models {
		if providers.GetProviderModelKind(canonical, model) == "image" {
			return model
		}
	}
	for _, model := range models {
		if providers.GetCapabilitiesForModel(canonical, model).ImageOutput {
			return model
		}
	}
	return ""
}

// imageLaneRequest is the body the lane receives: the OpenAI images shape with
// the optional fields omitted when the caller did not ask for them.
type imageLaneRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Size   string `json:"size,omitempty"`
	N      int    `json:"n,omitempty"`
}

// imageLaneAnswer is the part of an images response this tool reads.
type imageLaneAnswer struct {
	Data []struct {
		B64JSON string `json:"b64_json"`
		URL     string `json:"url"`
	} `json:"data"`
}

// generateImageWith asks one candidate for an image. The lane is called in
// process with the chosen connection pinned as a header, so the account the
// tool names in its answer is the account the lane used.
func (h *Handler) generateImageWith(candidate imageCandidate, prompt string, args map[string]any) (CallToolResult, error) {
	// The lane resolves a model through the same parser every media route uses,
	// and that parser splits on the first "/" to find the provider. A bare
	// catalog id such as Cloudflare's "@cf/black-forest-labs/flux-2-klein-9b"
	// is therefore read as provider "@cf", which then collides with the pinned
	// connection's real provider (chat/connections.go: "connection X belongs to
	// provider Y, not @cf"). Sending the wire syntax "provider/model" is what
	// makes the pin and the model agree.
	payload, err := json.Marshal(imageLaneRequest{
		Model:  laneModel(candidate),
		Prompt: prompt,
		Size:   argumentString(args, "size"),
		N:      argumentInt(args, "n"),
	})
	if err != nil {
		return CallToolResult{}, fmt.Errorf("encode request: %w", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	if candidate.ConnectionID != "" {
		req.Header.Set("x-connection-id", candidate.ConnectionID)
	}
	rec := httptest.NewRecorder()
	h.imageGen.HandleImages(rec, req)

	subject := candidate.Model
	if candidate.Provider != "" {
		subject = candidate.Provider + "/" + candidate.Model
	}
	if rec.Code != http.StatusOK {
		return CallToolResult{}, fmt.Errorf("%s: %s", subject, laneMessage(rec.Body.Bytes()))
	}

	var answer imageLaneAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		return CallToolResult{}, fmt.Errorf("%s: unreadable lane answer: %w", subject, err)
	}
	if len(answer.Data) == 0 {
		return CallToolResult{}, fmt.Errorf("%s: lane returned no image", subject)
	}

	if b64 := answer.Data[0].B64JSON; b64 != "" {
		result := imageResult(imageMimeType(b64), b64)
		result.Content = append(result.Content, Content{Type: "text", Text: imageDescription(candidate)})
		return result, nil
	}
	if url := answer.Data[0].URL; url != "" {
		return textResult(imageDescription(candidate) + "\n" + url), nil
	}
	return CallToolResult{}, fmt.Errorf("%s: lane returned neither image data nor a URL", subject)
}

// imageMimeType names the format of a base64 image payload from its leading
// magic bytes. It exists because the lane does not tell us the format and the
// providers disagree: Cloudflare's FLUX answers JPEG while the Gemini and
// OpenAI lanes answer PNG. Claiming one of them unconditionally made the block
// lie about its own payload, which is the one thing an MCP client consults
// before handing the bytes to a renderer. Unrecognised bytes degrade to
// application/octet-stream rather than guessing an image type.
func imageMimeType(b64 string) string {
	decoded, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		// Some lanes emit raw base64 without padding.
		decoded, err = base64.RawStdEncoding.DecodeString(b64)
		if err != nil {
			return "application/octet-stream"
		}
	}
	return http.DetectContentType(decoded)
}

// laneModel renders the candidate the way the media lane expects to receive a
// model: the wire syntax "provider/model". A candidate with no provider (the
// caller named a model explicitly and left account selection to the lane) is
// forwarded untouched, because that string is already the caller's wire form.
func laneModel(candidate imageCandidate) string {
	if candidate.Provider == "" {
		return candidate.Model
	}
	return candidate.Provider + "/" + candidate.Model
}

// imageDescription names what produced the image, which is what the caller
// needs to know when the fallback chain picked a different provider than the
// first one.
func imageDescription(candidate imageCandidate) string {
	subject := candidate.Model
	if candidate.Provider != "" {
		subject = candidate.Provider + "/" + candidate.Model
	}
	if candidate.ConnectionID == "" {
		return fmt.Sprintf("Generated an image with %s.", subject)
	}
	return fmt.Sprintf("Generated an image with %s on connection %s.", subject, candidate.ConnectionID)
}

// laneMessage extracts the human-readable failure from a lane error body,
// falling back to the raw body when it is not the gateway's JSON error shape.
func laneMessage(body []byte) string {
	var payload struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err == nil && payload.Error.Message != "" {
		return payload.Error.Message
	}
	if text := strings.TrimSpace(string(body)); text != "" {
		return text
	}
	return "the image lane refused the request"
}

// argumentString reads one string tool argument.
func argumentString(args map[string]any, key string) string {
	value, _ := args[key].(string)
	return strings.TrimSpace(value)
}

// argumentInt reads one integer tool argument, which JSON-RPC delivers as a
// float64.
func argumentInt(args map[string]any, key string) int {
	switch value := args[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	case json.Number:
		n, err := value.Int64()
		if err != nil {
			return 0
		}
		return int(n)
	}
	return 0
}
