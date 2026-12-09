package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	json "encoding/json/v2"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"nox9go/proxy/internal/handlers/shared"
	"nox9go/proxy/internal/handlerutil"
	"nox9go/proxy/internal/log"
	"nox9go/proxy/internal/models"
	"nox9go/proxy/internal/providers"
	internalproxy "nox9go/proxy/internal/proxy"
)

// Live model discovery for /v1/models, ported from the upstream
// LIVE_MODEL_RESOLVERS in src/app/api/v1/models/route.js.
//
// Upstream prefers a provider's live catalog over the static registry when a
// connection exists and no explicit enabledModels are configured, which is why
// `kiro` publishes `auto`/`minimax-m2.1` variants that are not in the registry
// and `grok-cli` publishes only the model its account may use.

const (
	liveCatalogTTL       = 5 * time.Minute
	liveCatalogFastHTTP  = 10 * time.Second
	kiroCatalogHTTP      = 30 * time.Second
	kiroRuntimeSDKVer    = "1.0.0"
	kiroAgentOS          = "windows"
	kiroAgentOSVersion   = "10.0.26200"
	kiroNodeVersion      = "22.21.1"
	kiroIDEVersion       = "0.10.32"
	kiroDefaultRegion    = "us-east-1"
	kiroDefaultContext   = 200_000
	grokCLIBaseURL       = "https://cli-chat-proxy.grok.com/v1"
	grokCLIVersion       = providers.GrokCLIVersion
	grokCLIUserAgent     = providers.GrokCLIUserAgent
	grokCLIIdentifier    = providers.GrokCLIClientIdentifier
	grokCLIDefaultModel  = "grok-build"
	grokCLIDefaultCtxLen = 500_000
	grokCLIDefaultMaxOut = 64_000
)

// Endpoints are variables so tests can point the resolvers at a local server.
var (
	kiroCatalogBaseURL = "https://q.%s.amazonaws.com"
	grokCLICatalogURL  = grokCLIBaseURL + "/models"
)

// LiveCapabilities is the capability block a live resolver can publish
// alongside a model. Kiro does (upstream buildVariants emits
// {thinking, agentic} per synthetic variant); grok-cli does not.
type LiveCapabilities struct {
	Thinking bool `json:"thinking"`
	Agentic  bool `json:"agentic"`
	// Tools states that the model can call tools. Zed reports it as
	// `supports_tools`; Kiro's agentic variants are the tool-capable ones.
	// The combo aggregate folds this into its own `tools` flag, so a leaf
	// that states it must not be counted as a leaf without tools.
	Tools bool `json:"tools,omitempty"`

	// A catalogue may also state the model's real windows and effort levels.
	// Carrying them here lets the listing publish the provider's own numbers,
	// so no client has to hard-code an override for a model the provider
	// already describes.
	Vision             bool     `json:"vision,omitempty"`
	ContextWindow      int      `json:"contextWindow,omitempty"`
	MaxOutput          int      `json:"maxOutput,omitempty"`
	ThinkingLevels     []string `json:"thinkingLevels,omitempty"`
	ThinkingDefault    string   `json:"thinkingDefault,omitempty"`
	ThinkingCanDisable bool     `json:"thinkingCanDisable,omitempty"`
}

// LiveModel is one entry of a provider's live catalog.
type LiveModel struct {
	ID            string
	Name          string
	ContextLength int
	MaxOutput     int
	Capabilities  *LiveCapabilities
	// LimitsAuthoritative marks a catalogue whose ContextLength/MaxOutput are
	// the provider's own numbers for this exact model, not a best guess. They
	// then outrank the static substring table, which only knows model families
	// and would otherwise report a neighbouring model's window.
	LimitsAuthoritative bool
}

type liveCatalogEntry struct {
	expiresAt time.Time
	models    []LiveModel
}

var liveCatalogStore = struct {
	mu      sync.RWMutex
	entries map[string]liveCatalogEntry
}{entries: make(map[string]liveCatalogEntry)}

// liveCatalogFlight collapses concurrent discoveries for the same credential
// into one upstream call. Without it, N clients hitting /v1/models while the
// cache is cold would each fan out to the provider API (kiro, grok-cli, custom
// node) before the first result populates the cache.
var liveCatalogFlight singleflight.Group

// resolveLiveCatalog returns the live catalog for a provider connection, or nil
// when the provider has no live resolver or discovery failed. Callers fall back
// to the static registry, exactly like upstream's `live?.models?.length` guard.
func (h *ChatHandler) resolveLiveCatalog(ctx context.Context, conn *models.ProviderConnection, connData *shared.ConnectionData, providerID string) []LiveModel {
	if conn == nil || connData == nil {
		return nil
	}
	accessToken := connData.AccessToken
	if accessToken == "" {
		accessToken = connData.APIKey
	}
	if accessToken == "" && githubCopilotToken(connData) == "" {
		return nil
	}

	var fetch func(context.Context, string) []LiveModel
	switch {
	case providerID == "kiro":
		fetch = func(ctx context.Context, token string) []LiveModel {
			return h.fetchKiroLiveCatalog(ctx, conn, connData, token)
		}
	case providerID == "grok-cli":
		fetch = func(ctx context.Context, token string) []LiveModel {
			return h.fetchGrokCLILiveCatalog(ctx, conn, connData, token)
		}
	case providerID == "zed":
		fetch = func(ctx context.Context, token string) []LiveModel {
			return h.fetchZedLiveCatalog(ctx, conn, connData, token)
		}
	case providerID == "github":
		// Copilot decides per account which models answer; the static registry
		// lists models that 400 for this account. resolveLiveCatalog's generic
		// credential check does not fit here because the credential the
		// catalogue needs is the minted copilotToken, not the OAuth access
		// token, so the provider arm returns before that check would matter.
		fetch = func(ctx context.Context, _ string) []LiveModel {
			return h.fetchGithubLiveCatalog(ctx, conn, connData)
		}
	case isCompatibleProviderID(providerID):
		// Upstream fetchCompatibleModelIds: custom nodes publish whatever their
		// own /models endpoint reports.
		fetch = func(ctx context.Context, _ string) []LiveModel {
			return h.fetchCompatibleNodeModels(ctx, conn, connData, providerID)
		}
	default:
		return nil
	}

	cacheKey := liveCatalogKey(providerID, conn, connData)
	if cached, ok := liveCatalogCached(cacheKey); ok {
		return cached
	}

	// One upstream call per credential even when many requests race a cold
	// cache: the losers wait for the winner's result instead of each fanning
	// out to the provider API.
	result, err, _ := liveCatalogFlight.Do(cacheKey, func() (any, error) {
		if cached, ok := liveCatalogCached(cacheKey); ok {
			return cached, nil
		}
		// The flight is shared across callers, so the work inside it must not
		// inherit the leader's cancellation: one client disconnecting would
		// otherwise cancel the fetch for every waiter, and an empty result
		// caches nothing, so the next dashboard poll repeats the whole call.
		// Detaching leaves each fetch's own liveCatalogFastHTTP timeout as the
		// only bound on the request.
		flightCtx := context.WithoutCancel(ctx)
		discovered := fetch(flightCtx, accessToken)
		if len(discovered) == 0 && liveCatalogRefreshToken(conn) != "" {
			// Upstream refreshes the credential on 401/403 and retries once.
			if refreshed, _, rErr := h.forceRefreshOAuthToken(conn.ID); rErr == nil && refreshed != "" {
				discovered = fetch(flightCtx, refreshed)
			} else if rErr != nil {
				log.Warn("models", "live catalog token refresh failed", "provider", providerID, "conn", conn.ID, "error", rErr)
			}
		}
		if len(discovered) == 0 {
			return nil, nil
		}
		liveCatalogStoreModels(cacheKey, discovered)
		return discovered, nil
	})
	if err != nil || result == nil {
		return nil
	}
	discovered, _ := result.([]LiveModel)
	return discovered
}

func liveCatalogKey(providerID string, conn *models.ProviderConnection, connData *shared.ConnectionData) string {
	seed := providerID
	if psd := connData.ProviderSpecificData; psd != nil {
		if s, _ := psd["profileArn"].(string); s != "" {
			seed += "|" + s
		} else if s, _ := psd["clientId"].(string); s != "" {
			seed += "|" + s
		}
	}
	if seed == providerID {
		seed += "|" + conn.ID + "|" + liveCatalogRefreshToken(conn) + "|" + connData.AccessToken + "|" + connData.APIKey
	}
	return seed
}

// liveCatalogRefreshToken reads the OAuth refresh token straight from the
// connection blob — ConnectionData only carries the access token.
func liveCatalogRefreshToken(conn *models.ProviderConnection) string {
	if conn == nil || conn.Data == "" {
		return ""
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(conn.Data), &raw); err != nil {
		return ""
	}
	value, _ := raw["refreshToken"].(string)
	return value
}

func liveCatalogCached(key string) ([]LiveModel, bool) {
	liveCatalogStore.mu.RLock()
	defer liveCatalogStore.mu.RUnlock()
	entry, ok := liveCatalogStore.entries[key]
	if !ok || time.Now().After(entry.expiresAt) {
		return nil, false
	}
	return entry.models, true
}

func liveCatalogStoreModels(key string, discovered []LiveModel) {
	liveCatalogStore.mu.Lock()
	defer liveCatalogStore.mu.Unlock()
	liveCatalogStore.entries[key] = liveCatalogEntry{expiresAt: time.Now().Add(liveCatalogTTL), models: discovered}
}

// ---- Kiro (AWS CodeWhisperer ListAvailableModels) ----

// kiroFingerprintHeaders mirrors upstream buildKiroFingerprintHeaders: the
// upstream rejects requests whose User-Agent does not look like Kiro IDE.
func kiroFingerprintHeaders(seed, accessToken string) map[string]string {
	sum := sha256.Sum256([]byte(seed))
	machineID := hex.EncodeToString(sum[:])
	userAgent := fmt.Sprintf(
		"aws-sdk-js/%s ua/2.1 os/%s#%s lang/js md/nodejs#%s api/codewhispererruntime#%s m/N,E KiroIDE-%s-%s",
		kiroRuntimeSDKVer, kiroAgentOS, kiroAgentOSVersion, kiroNodeVersion, kiroRuntimeSDKVer, kiroIDEVersion, machineID,
	)
	return map[string]string{
		"User-Agent":                  userAgent,
		"x-amz-user-agent":            fmt.Sprintf("aws-sdk-js/%s KiroIDE-%s-%s", kiroRuntimeSDKVer, kiroIDEVersion, machineID),
		"x-amzn-kiro-agent-mode":      "vibe",
		"x-amzn-codewhisperer-optout": "true",
		"amz-sdk-request":             "attempt=1; max=1",
		"amz-sdk-invocation-id":       uuid.NewString(),
		"Accept":                      "application/json",
		"Authorization":               "Bearer " + accessToken,
	}
}

func kiroRegion(profileArn string) string {
	parts := strings.Split(profileArn, ":")
	if len(parts) >= 4 && parts[3] != "" {
		return parts[3]
	}
	return kiroDefaultRegion
}

type kiroRawModel struct {
	ModelID        string  `json:"modelId"`
	ModelName      string  `json:"modelName"`
	RateMultiplier float64 `json:"rateMultiplier"`
	Description    string  `json:"description"`
	TokenLimits    struct {
		MaxInputTokens int `json:"maxInputTokens"`
	} `json:"tokenLimits"`
}

func (h *ChatHandler) fetchKiroLiveCatalog(ctx context.Context, conn *models.ProviderConnection, connData *shared.ConnectionData, accessToken string) []LiveModel {
	profileArn, _ := connData.ProviderSpecificData["profileArn"].(string)
	seed, _ := connData.ProviderSpecificData["clientId"].(string)
	if seed == "" {
		seed = liveCatalogRefreshToken(conn)
	}
	if seed == "" {
		seed = profileArn
	}
	if seed == "" {
		seed = accessToken
	}
	if seed == "" {
		seed = "kiro-anonymous"
	}

	query := url.Values{"origin": []string{"AI_EDITOR"}}
	if profileArn != "" {
		query.Set("profileArn", profileArn)
	}
	endpoint := fmt.Sprintf(kiroCatalogBaseURL, kiroRegion(profileArn)) + "/ListAvailableModels?" + query.Encode()

	reqCtx, cancel := context.WithTimeout(ctx, kiroCatalogHTTP)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		log.Warn("models", "kiro catalog request failed", "conn", conn.ID, "error", err)
		return nil
	}
	for key, value := range kiroFingerprintHeaders(seed, accessToken) {
		req.Header.Set(key, value)
	}

	resp, err := h.Client.Do(req)
	if err != nil {
		log.Warn("models", "kiro catalog fetch failed", "conn", conn.ID, "error", handlerutil.SanitizedUpstreamError(err))
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Warn("models", "kiro catalog rejected", "conn", conn.ID, "status", resp.StatusCode)
		return nil
	}

	var payload struct {
		Models []kiroRawModel `json:"models"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || json.Unmarshal(body, &payload) != nil {
		log.Warn("models", "kiro catalog parse failed", "conn", conn.ID, "error", err)
		return nil
	}

	var out []LiveModel
	for _, raw := range payload.Models {
		upstreamID := raw.ModelID
		if upstreamID == "" {
			continue
		}
		display := kiroDisplayName(raw.ModelName, upstreamID, raw.RateMultiplier)
		ctxLen := raw.TokenLimits.MaxInputTokens
		if ctxLen <= 0 {
			ctxLen = kiroDefaultContext
		}
		out = append(out, expandKiroVariants(upstreamID, display, ctxLen)...)
	}
	return out
}

func kiroDisplayName(modelName, modelID string, rateMultiplier float64) string {
	base := strings.TrimSpace(modelName)
	if base == "" {
		base = strings.TrimSpace(modelID)
	}
	if base == "" {
		base = "Kiro"
	}
	if rateMultiplier <= 0 || rateMultiplier == 1 {
		return "Kiro " + base
	}
	return fmt.Sprintf("Kiro %s (%.1fx credit)", base, rateMultiplier)
}

// expandKiroVariants builds the synthetic variant set upstream exposes: the
// base model, -thinking, and (except for `auto`) -agentic / -thinking-agentic.
// The suffixes do not exist upstream; the Kiro translator strips them.
func expandKiroVariants(upstreamID, display string, ctxLen int) []LiveModel {
	base := strings.TrimSuffix(upstreamID, "-agentic")
	base = strings.TrimSuffix(base, "-thinking")
	variants := []LiveModel{
		{ID: base, Name: display, ContextLength: ctxLen, Capabilities: &LiveCapabilities{}},
		{ID: base + "-thinking", Name: display + " (Thinking)", ContextLength: ctxLen, Capabilities: &LiveCapabilities{Thinking: true}},
	}
	if base != "auto" {
		variants = append(variants,
			LiveModel{ID: base + "-agentic", Name: display + " (Agentic)", ContextLength: ctxLen, Capabilities: &LiveCapabilities{Agentic: true, Tools: true}},
			LiveModel{ID: base + "-thinking-agentic", Name: display + " (Thinking + Agentic)", ContextLength: ctxLen, Capabilities: &LiveCapabilities{Thinking: true, Agentic: true, Tools: true}},
		)
	}
	return variants
}

// ---- Grok CLI ----

func grokCLIHeaders(accessToken string, psd map[string]any) map[string]string {
	headers := map[string]string{
		"Authorization":            "Bearer " + accessToken,
		"Accept":                   "application/json",
		"User-Agent":               grokCLIUserAgent,
		"x-xai-token-auth":         "xai-grok-cli",
		"x-grok-client-version":    grokCLIVersion,
		"x-grok-client-identifier": grokCLIIdentifier,
		"x-grok-client-mode":       "headless",
	}
	if psd != nil {
		if email, _ := psd["email"].(string); email != "" {
			headers["x-email"] = email
		}
		userID, _ := psd["userId"].(string)
		if userID == "" {
			userID, _ = psd["principalId"].(string)
		}
		if userID != "" {
			headers["x-userid"] = userID
		}
	}
	return headers
}

func (h *ChatHandler) fetchGrokCLILiveCatalog(ctx context.Context, conn *models.ProviderConnection, connData *shared.ConnectionData, accessToken string) []LiveModel {
	reqCtx, cancel := context.WithTimeout(ctx, liveCatalogFastHTTP)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, grokCLICatalogURL, nil)
	if err != nil {
		return nil
	}
	for key, value := range grokCLIHeaders(accessToken, connData.ProviderSpecificData) {
		req.Header.Set(key, value)
	}

	resp, err := h.Client.Do(req)
	if err != nil {
		log.Warn("models", "grok-cli catalog fetch failed", "conn", conn.ID, "error", handlerutil.SanitizedUpstreamError(err))
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Warn("models", "grok-cli catalog rejected", "conn", conn.ID, "status", resp.StatusCode)
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil
	}
	return parseGrokCLILiveModels(body)
}

// ---- OpenAI/Anthropic-compatible nodes ----

// fetchCompatibleNodeModels ports upstream fetchCompatibleModelIds: a custom
// node without configured models is asked directly (`GET <baseUrl>/models`),
// which is how a node can publish models its custom-model rows do not cover.
//
// A self-hosted node (llama-server under Unsloth Studio, LM Studio, llama.cpp)
// publishes ids there but never states the window it loaded, so the listing then
// falls back to the static 128k default and every client believes the model
// accepts far more than it does. Its own metadata endpoint is the only
// authority, so the ids are annotated with the window the node reports.
func (h *ChatHandler) fetchCompatibleNodeModels(ctx context.Context, conn *models.ProviderConnection, connData *shared.ConnectionData, providerID string) []LiveModel {
	apiKey := connData.APIKey
	if apiKey == "" {
		apiKey = connData.AccessToken
	}
	baseURL, _ := connData.ProviderSpecificData["baseUrl"].(string)
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if apiKey == "" || baseURL == "" {
		return nil
	}

	headers := map[string]string{"Content-Type": "application/json"}
	var modelsURL string
	// Only an OpenAI-compatible node is asked for its loaded window: `/props`
	// and `/api/v0/models` are llama.cpp and LM Studio routes, and an
	// Anthropic-compatible node publishes its listing in a shape of its own.
	readLocalLimits := false
	switch {
	case strings.HasPrefix(providerID, "openai-compatible-"):
		headers["Authorization"] = "Bearer " + apiKey
		modelsURL = compatibleModelsURL(baseURL)
		readLocalLimits = true
	case strings.HasPrefix(providerID, "anthropic-compatible-"):
		baseURL = strings.TrimSuffix(baseURL, "/messages/models")
		if !strings.HasSuffix(baseURL, "/messages") {
			modelsURL = baseURL + "/models"
		} else {
			modelsURL = strings.TrimSuffix(baseURL, "/messages") + "/models"
		}
		headers["x-api-key"] = apiKey
		headers["anthropic-version"] = "2023-06-01"
		headers["Authorization"] = "Bearer " + apiKey
	default:
		return nil
	}

	body, ok := h.getNodeJSON(ctx, modelsURL, headers)
	if !ok {
		return nil
	}
	models := parseOpenAIStyleModelIDs(body)
	if len(models) == 0 {
		return nil
	}
	if readLocalLimits {
		h.annotateLocalContextWindows(ctx, baseURL, headers, models)
	}
	return models
}

// compatibleModelsURL derives the listing endpoint from what the operator
// stored. A baseUrl is either the API root ("http://host:8888/v1") or a full
// chat route ("http://host:8888/v1/chat/completions"); asking for the root
// itself returns 404 on every real node, so the route is resolved rather than
// assumed.
func compatibleModelsURL(baseURL string) string {
	url := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	for _, route := range []string{"/chat/completions", "/completions", "/messages", "/responses"} {
		if strings.HasSuffix(url, route) {
			return strings.TrimSuffix(url, route) + "/models"
		}
	}
	if strings.HasSuffix(url, "/models") {
		return url
	}
	return url + "/models"
}

// annotateLocalContextWindows fills in the context window a self-hosted node
// reports for its models. Both llama.cpp (and Unsloth Studio, which runs it) and
// LM Studio publish one, and neither is visible in the OpenAI `/models` shape.
// A node that answers neither keeps the ids unannotated, so the static table
// still decides and no guess is presented as the node's own number.
//
// Only a loopback endpoint is probed. A remote compatible node is somebody
// else's API: it may not implement these routes, and asking costs a round trip
// on every cold catalogue fetch for nothing.
func (h *ChatHandler) annotateLocalContextWindows(ctx context.Context, baseURL string, headers map[string]string, models []LiveModel) {
	if !internalproxy.IsLoopbackURL(baseURL) {
		return
	}
	origin := originOf(baseURL)

	// llama.cpp / Unsloth Studio: one loaded context, shared by every model.
	if body, ok := h.getNodeJSON(ctx, origin+"/props", headers); ok {
		if nCtx := llamaPropsContextWindow(body); nCtx > 0 {
			for i := range models {
				models[i].ContextLength = nCtx
				models[i].LimitsAuthoritative = true
			}
			return
		}
	}

	// LM Studio: a window per model.
	body, ok := h.getNodeJSON(ctx, origin+"/api/v0/models", headers)
	if !ok {
		return
	}
	windows := lmStudioContextWindows(body)
	if len(windows) == 0 {
		return
	}
	for i := range models {
		if window := windows[models[i].ID]; window > 0 {
			models[i].ContextLength = window
			models[i].LimitsAuthoritative = true
		}
	}
}

// getNodeJSON performs one bounded GET against a custom node and returns the
// body only for a 200. Every failure is a miss: the listing is a convenience,
// and a node that does not implement a metadata route must not lose its models.
func (h *ChatHandler) getNodeJSON(ctx context.Context, url string, headers map[string]string) ([]byte, bool) {
	// A self-hosted node lives on loopback and the inference client authorizes
	// that destination by endpoint (proxy.IsLoopbackURL), but the catalogue
	// client is a different transport with the same guard and had no such
	// authorization: every listing request was refused before it dialled, so a
	// local node's catalogue was always empty and the static table decided its
	// limits. Authorize the same endpoint here, and only for loopback.
	if internalproxy.IsLoopbackURL(url) {
		ctx = internalproxy.WithAllowLoopback(ctx)
	}
	reqCtx, cancel := context.WithTimeout(ctx, liveCatalogFastHTTP)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := h.Client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, false
	}
	return body, true
}

// originOf drops the path from a node base URL, so a metadata route that lives
// at the server root (llama.cpp `/props`, LM Studio `/api/v0/models`) is
// reachable from a baseUrl carrying `/v1`.
func originOf(baseURL string) string {
	url := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	scheme, rest, found := strings.Cut(url, "://")
	if !found {
		return url
	}
	host, _, _ := strings.Cut(rest, "/")
	if host == "" {
		return url
	}
	return scheme + "://" + host
}

// llamaPropsContextWindow reads the loaded context out of a llama.cpp `/props`
// answer. The window sits under `default_generation_settings.n_ctx`; a bare
// top-level `n_ctx` is accepted because `/props` has carried both spellings.
func llamaPropsContextWindow(body []byte) int {
	var payload struct {
		NCtx                      int `json:"n_ctx"`
		DefaultGenerationSettings struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return 0
	}
	if payload.DefaultGenerationSettings.NCtx > 0 {
		return payload.DefaultGenerationSettings.NCtx
	}
	if payload.NCtx > 0 {
		return payload.NCtx
	}
	return 0
}

// lmStudioContextWindows maps model id to the window LM Studio reports for it.
func lmStudioContextWindows(body []byte) map[string]int {
	var payload struct {
		Data   []map[string]any `json:"data"`
		Models []map[string]any `json:"models"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return nil
	}
	entries := payload.Data
	if len(entries) == 0 {
		entries = payload.Models
	}
	windows := make(map[string]int, len(entries))
	for _, entry := range entries {
		id := firstNonEmptyString(entry, "id", "name", "model")
		if id == "" {
			continue
		}
		if window := firstPositiveInt(entry, "max_context_length", "loaded_context_length", "context_length"); window > 0 {
			windows[id] = window
		}
	}
	return windows
}

// parseOpenAIStyleModelIDs reads the `data`/`models` array every OpenAI-style
// upstream returns, keeping the first occurrence of each id.
func parseOpenAIStyleModelIDs(body []byte) []LiveModel {
	var payload struct {
		Data   []map[string]any `json:"data"`
		Models []map[string]any `json:"models"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return nil
	}
	entries := payload.Data
	if len(entries) == 0 {
		entries = payload.Models
	}

	seen := make(map[string]bool, len(entries))
	out := make([]LiveModel, 0, len(entries))
	for _, entry := range entries {
		id := firstNonEmptyString(entry, "id", "name", "model")
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, LiveModel{ID: id})
	}
	return out
}

// parseGrokCLILiveModels mirrors upstream parseGrokCliModels: the catalog may
// arrive as an array, {data|models|results: [...]}, or an id → entry object.
func parseGrokCLILiveModels(body []byte) []LiveModel {
	var payload any
	if json.Unmarshal(body, &payload) != nil {
		return nil
	}

	var entries []any
	var keyedEntry string
	switch value := payload.(type) {
	case []any:
		entries = value
	case map[string]any:
		for _, key := range []string{"data", "models", "results"} {
			if nested, ok := value[key]; ok {
				switch typed := nested.(type) {
				case []any:
					entries = typed
				case map[string]any:
					entries, keyedEntry = objectEntries(typed)
				}
				break
			}
		}
		if entries == nil {
			entries, keyedEntry = objectEntries(value)
		}
	}

	seen := make(map[string]bool, len(entries))
	var out []LiveModel
	for _, raw := range entries {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id := firstNonEmptyString(item, "id", "model_id", "modelId", "model", "slug")
		if id == "" {
			id = firstNonEmptyString(item, "name")
		}
		if id == "" {
			id = keyedEntry
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true

		model := LiveModel{ID: id}
		model.ContextLength = firstPositiveInt(item, "context_length", "contextLength", "context_window", "contextWindow")
		model.MaxOutput = firstPositiveInt(item, "max_output_tokens", "maxOutputTokens")
		if id == grokCLIDefaultModel {
			if model.ContextLength == 0 {
				model.ContextLength = grokCLIDefaultCtxLen
			}
			if model.MaxOutput == 0 {
				model.MaxOutput = grokCLIDefaultMaxOut
			}
		}
		out = append(out, model)
	}
	return out
}

func objectEntries(value map[string]any) ([]any, string) {
	entries := make([]any, 0, len(value))
	onlyKey := ""
	for key, item := range value {
		entries = append(entries, item)
		onlyKey = key
	}
	return entries, onlyKey
}

func firstNonEmptyString(item map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := item[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func firstPositiveInt(item map[string]any, keys ...string) int {
	for _, key := range keys {
		switch value := item[key].(type) {
		case float64:
			if value > 0 {
				return int(value)
			}
		case int:
			if value > 0 {
				return value
			}
		}
	}
	return 0
}
