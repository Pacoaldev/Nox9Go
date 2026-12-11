package media

import (
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nox9go/proxy/internal/db"
	"nox9go/proxy/internal/providers"
)

// codexImageUpstream is a fake Responses endpoint that records the request it
// received and replies with a canned event stream.
type codexImageUpstream struct {
	server *httptest.Server
	path   string
	body   map[string]any
	calls  int
}

func newCodexImageUpstream(t *testing.T, events string, status int) *codexImageUpstream {
	t.Helper()
	up := &codexImageUpstream{}
	up.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up.calls++
		up.path = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &up.body)
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"message":"no entitlement"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(events))
	}))
	t.Cleanup(up.server.Close)
	return up
}

// codexImageStream builds the event stream the Responses endpoint emits for a
// generated image, with the usage object supplied by the caller.
func codexImageStream(imageB64, usage string) string {
	return "event: response.created\n" +
		"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\"}}\n\n" +
		"event: response.image_generation_call.partial_image\n" +
		"data: {\"partial_image_b64\":\"cG9ydGlhbA==\",\"partial_image_index\":0}\n\n" +
		"event: response.output_item.done\n" +
		fmt.Sprintf("data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"image_generation_call\",\"result\":\"%s\"}}\n\n", imageB64) +
		"event: response.completed\n" +
		fmt.Sprintf("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"usage\":%s}}\n\n", usage)
}

func overrideCodexProvider(t *testing.T, cfg providers.ProviderConfig) {
	t.Helper()
	orig, existed := providers.KnownProviders["codex"]
	providers.KnownProviders["codex"] = cfg
	t.Cleanup(func() {
		if existed {
			providers.KnownProviders["codex"] = orig
		} else {
			delete(providers.KnownProviders, "codex")
		}
	})
}

// codexUsageHistorySchema is the subset of usageHistory the image lane writes
// to. The shared media test database creates the connection tables by hand and
// never bootstraps the usage schema, so the row this lane is judged on would
// otherwise have nowhere to land.
const codexUsageHistorySchema = `CREATE TABLE usageHistory (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	timestamp TEXT NOT NULL,
	provider TEXT,
	model TEXT,
	connectionId TEXT,
	apiKey TEXT,
	clientKey TEXT,
	endpoint TEXT,
	promptTokens INTEGER DEFAULT 0,
	completionTokens INTEGER DEFAULT 0,
	cost REAL DEFAULT 0,
	status TEXT,
	tokens TEXT,
	meta TEXT
)`

func newCodexImageHandler(t *testing.T) (*MediaHandler, *db.Repo) {
	t.Helper()
	database, cleanup := setupMultimodalTestDB(t)
	t.Cleanup(cleanup)
	if _, err := database.Exec(codexUsageHistorySchema); err != nil {
		t.Fatalf("create usageHistory: %v", err)
	}

	connData, err := json.Marshal(map[string]any{"apiKey": "sk-codex-TEST"})
	if err != nil {
		t.Fatalf("marshal conn data: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-codex-img', 'codex', 'apikey', 'Codex Image Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(connData)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	repo := db.NewRepo(database)
	return newTestMediaHandler(repo), repo
}

// A Codex image request must reach the Responses endpoint the provider names,
// come back as a base64 image, and land in usageHistory with the exact counters
// the upstream reported — that row is what the dashboard bills from, and before
// this lane every Codex image turn was recorded with zeros.
func TestHandleImages_Codex_RecordsExactUsage(t *testing.T) {
	const usage = `{"input_tokens":120,"output_tokens":45,"total_tokens":165,"input_tokens_details":{"cached_tokens":30},"output_tokens_details":{"reasoning_tokens":12}}`
	up := newCodexImageUpstream(t, codexImageStream("aW1hZ2U=", usage), http.StatusOK)
	overrideCodexProvider(t, providers.ProviderConfig{
		BaseURL:    up.server.URL + "/backend-api/codex/responses",
		AuthHeader: "Authorization",
		AuthScheme: "bearer",
	})
	handler, repo := newCodexImageHandler(t)

	req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"codex/gpt-5.6-sol-image","prompt":"a red fox"}`))
	rec := httptest.NewRecorder()

	handler.HandleImages(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if up.path != "/backend-api/codex/responses" {
		t.Errorf("expected the Responses endpoint, got %q", up.path)
	}
	if up.body["model"] != "gpt-5.6-sol" {
		t.Errorf("the -image suffix must be stripped for the wire, got %v", up.body["model"])
	}
	var served map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &served); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	data, _ := served["data"].([]any)
	if len(data) != 1 {
		t.Fatalf("expected one image, got %v", served["data"])
	}
	if got := data[0].(map[string]any)["b64_json"]; got != "aW1hZ2U=" {
		t.Errorf("b64_json = %v, want the generated image", got)
	}

	row := codexUsageRow(t, repo, "gpt-5.6-sol")
	if row.PromptTokens != 120 || row.CompletionTokens != 45 {
		t.Errorf("usage row = %+v, want prompt=120 completion=45", row)
	}
	if !strings.Contains(row.Tokens, `"cached_tokens":30`) {
		t.Errorf("cached tokens must survive into the stored row, got %s", row.Tokens)
	}
	if !strings.Contains(row.Tokens, `"reasoning_tokens":12`) {
		t.Errorf("reasoning tokens must survive into the stored row, got %s", row.Tokens)
	}
}

// A turn the upstream never completed must not produce a zero row: a zero row
// is indistinguishable from a turn that was never billed.
func TestHandleImages_Codex_NoImageIsAnErrorAndRecordsNothing(t *testing.T) {
	stream := "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":9,\"output_tokens\":1}}}\n\n"
	up := newCodexImageUpstream(t, stream, http.StatusOK)
	overrideCodexProvider(t, providers.ProviderConfig{
		BaseURL:    up.server.URL + "/backend-api/codex/responses",
		AuthHeader: "Authorization",
		AuthScheme: "bearer",
	})
	handler, repo := newCodexImageHandler(t)

	req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"codex/gpt-5.6-sol-image","prompt":"a red fox"}`))
	rec := httptest.NewRecorder()

	handler.HandleImages(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := codexUsageRowOrNil(repo, "gpt-5.6-sol"); got != nil {
		t.Errorf("no usage row may be written when no image came back, got %+v", got)
	}
}

func codexUsageRow(t *testing.T, repo *db.Repo, model string) *db.UsageHistoryRow {
	t.Helper()
	row := codexUsageRowOrNil(repo, model)
	if row == nil {
		t.Fatalf("expected a usage row for %s, found none", model)
	}
	return row
}

func codexUsageRowOrNil(repo *db.Repo, model string) *db.UsageHistoryRow {
	rows, err := repo.GetRecentUsageHistory(50)
	if err != nil {
		return nil
	}
	for i := range rows {
		if rows[i].Model == model {
			return &rows[i]
		}
	}
	return nil
}

func TestCodexImageModels(t *testing.T) {
	tests := []struct {
		name          string
		model         string
		wantClean     string
		wantResponses string
		wantToolModel string
	}{
		{
			name:          "tool model answers with the main model",
			model:         "gpt-image-2.5",
			wantClean:     "gpt-image-2.5",
			wantResponses: codexImagesMainModel,
			wantToolModel: "gpt-image-2.5",
		},
		{
			name:          "suffixed model strips the suffix and carries no tool",
			model:         "gpt-5.6-sol-image",
			wantClean:     "gpt-5.6-sol",
			wantResponses: "gpt-5.6-sol",
		},
		{
			name:          "a bare id is used as-is",
			model:         "gpt-5.6-sol",
			wantClean:     "gpt-5.6-sol",
			wantResponses: "gpt-5.6-sol",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clean, responses, tool := codexImageModels(tt.model)
			if clean != tt.wantClean || responses != tt.wantResponses || tool != tt.wantToolModel {
				t.Errorf("got (%q, %q, %q), want (%q, %q, %q)", clean, responses, tool, tt.wantClean, tt.wantResponses, tt.wantToolModel)
			}
		})
	}
}

func TestCodexImageDataURL(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "blank is dropped", input: "  ", want: ""},
		{name: "data url passes through", input: "data:image/webp;base64,AAA", want: "data:image/webp;base64,AAA"},
		{name: "https url passes through", input: "https://cdn.example/a.png", want: "https://cdn.example/a.png"},
		{name: "http url passes through", input: "http://cdn.example/a.png", want: "http://cdn.example/a.png"},
		{name: "bare base64 is wrapped", input: "AAA", want: "data:image/png;base64,AAA"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := codexImageDataURL(tt.input); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// The usage counters decide what the dashboard bills, so a malformed or
// negative figure must discard the whole object rather than record half of it.
func TestNormalizeCodexImageUsage(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantNil    bool
		wantPrompt int
		wantTotal  int
		wantCached *int
		wantReason *int
	}{
		{
			name:       "responses style counters",
			input:      `{"input_tokens":10,"output_tokens":5}`,
			wantPrompt: 10,
			wantTotal:  15,
		},
		{
			name:       "chat style counters",
			input:      `{"prompt_tokens":7,"completion_tokens":3}`,
			wantPrompt: 7,
			wantTotal:  10,
		},
		{
			name:       "explicit total is honoured",
			input:      `{"input_tokens":10,"output_tokens":5,"total_tokens":99}`,
			wantPrompt: 10,
			wantTotal:  99,
		},
		{
			name:       "cached and reasoning details are carried",
			input:      `{"input_tokens":10,"output_tokens":5,"input_tokens_details":{"cached_tokens":4},"output_tokens_details":{"reasoning_tokens":2}}`,
			wantPrompt: 10,
			wantTotal:  15,
			wantCached: new(4),
			wantReason: new(2),
		},
		{name: "missing input", input: `{"output_tokens":5}`, wantNil: true},
		{name: "missing output", input: `{"input_tokens":5}`, wantNil: true},
		{name: "negative input", input: `{"input_tokens":-1,"output_tokens":5}`, wantNil: true},
		{name: "fractional output", input: `{"input_tokens":1,"output_tokens":1.5}`, wantNil: true},
		{name: "not an object", input: `"nope"`, wantNil: true},
		{
			name:       "unusable cached detail is dropped, not invented",
			input:      `{"input_tokens":10,"output_tokens":5,"input_tokens_details":{"cached_tokens":-2}}`,
			wantPrompt: 10,
			wantTotal:  15,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var raw any
			if err := json.Unmarshal([]byte(tt.input), &raw); err != nil {
				t.Fatalf("parse fixture: %v", err)
			}
			got := normalizeCodexImageUsage(raw)
			if tt.wantNil {
				if got != nil {
					t.Fatalf("expected the usage to be discarded, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatal("expected a usage object, got nil")
			}
			if got.PromptTokens != tt.wantPrompt || got.TotalTokens != tt.wantTotal {
				t.Errorf("usage = %+v, want prompt=%d total=%d", got, tt.wantPrompt, tt.wantTotal)
			}
			assertOptionalToken(t, "cached", got.CachedTokens, tt.wantCached)
			assertOptionalToken(t, "reasoning", got.ReasoningTokens, tt.wantReason)
		})
	}
}

func assertOptionalToken(t *testing.T, name string, got, want *int) {
	t.Helper()
	switch {
	case want == nil && got != nil:
		t.Errorf("%s tokens = %d, want them absent", name, *got)
	case want != nil && got == nil:
		t.Errorf("%s tokens absent, want %d", name, *want)
	case want != nil && *got != *want:
		t.Errorf("%s tokens = %d, want %d", name, *got, *want)
	}
}

func TestParseCodexImageStream(t *testing.T) {
	t.Run("usage nested under response", func(t *testing.T) {
		stream := codexImageStream("aW1hZ2U=", `{"input_tokens":8,"output_tokens":2}`)
		image, usage := parseCodexImageStream(strings.NewReader(stream))
		if image != "aW1hZ2U=" {
			t.Errorf("image = %q, want aW1hZ2U=", image)
		}
		if usage == nil || usage.PromptTokens != 8 || usage.TotalTokens != 10 {
			t.Errorf("usage = %+v, want prompt=8 total=10", usage)
		}
	})

	t.Run("usage at the top level and response.done", func(t *testing.T) {
		stream := "event: response.output_item.done\n" +
			`data: {"item":{"type":"image_generation_call","result":"aW1n"}}` + "\n\n" +
			"event: response.done\n" +
			`data: {"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}}` + "\n\n"
		image, usage := parseCodexImageStream(strings.NewReader(stream))
		if image != "aW1n" {
			t.Errorf("image = %q, want aW1n", image)
		}
		if usage == nil || usage.PromptTokens != 3 || usage.TotalTokens != 7 {
			t.Errorf("usage = %+v, want prompt=3 total=7", usage)
		}
	})

	t.Run("no usage reported", func(t *testing.T) {
		stream := "event: response.output_item.done\n" +
			`data: {"item":{"type":"image_generation_call","result":"aW1n"}}` + "\n\n"
		_, usage := parseCodexImageStream(strings.NewReader(stream))
		if usage != nil {
			t.Errorf("usage = %+v, want none", usage)
		}
	})

	t.Run("no image reported", func(t *testing.T) {
		stream := "event: response.completed\n" +
			`data: {"response":{"usage":{"input_tokens":1,"output_tokens":1}}}` + "\n\n"
		image, _ := parseCodexImageStream(strings.NewReader(stream))
		if image != "" {
			t.Errorf("image = %q, want none so the caller errors", image)
		}
	})

	t.Run("a later image wins over an earlier one", func(t *testing.T) {
		stream := "event: response.output_item.done\n" +
			`data: {"item":{"type":"image_generation_call","result":"first"}}` + "\n\n" +
			"event: response.output_item.done\n" +
			`data: {"item":{"type":"image_generation_call","result":"second"}}` + "\n\n"
		image, _ := parseCodexImageStream(strings.NewReader(stream))
		if image != "second" {
			t.Errorf("image = %q, want the final one", image)
		}
	})
}

// The tool id has to ride the tool definition, and the caller has to be pinned
// to it, or the Responses call answers with text instead of an image.
func TestCodexImageBody_ToolModelPinsTheImageTool(t *testing.T) {
	req := &codexImageRequest{Prompt: "a red fox", Size: "1024x1024", Quality: "high"}
	_, responsesModel, toolModel := codexImageModels("gpt-image-2.5")
	body, err := codexImageBody(req, responsesModel, toolModel)
	if err != nil {
		t.Fatalf("build body: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("parse body: %v", err)
	}
	tools, _ := payload["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("expected one tool, got %v", payload["tools"])
	}
	tool := tools[0].(map[string]any)
	if tool["type"] != "image_generation" || tool["model"] != "gpt-image-2.5" || tool["action"] != "generate" {
		t.Errorf("tool = %v, want the image_generation tool pinned to the gpt-image model", tool)
	}
	if tool["size"] != "1024x1024" || tool["quality"] != "high" {
		t.Errorf("size/quality must ride the tool: %v", tool)
	}
	choice, _ := payload["tool_choice"].(map[string]any)
	if choice["type"] != "image_generation" {
		t.Errorf("tool_choice = %v, want the image_generation tool pinned", payload["tool_choice"])
	}
	if payload["stream"] != true || payload["store"] != false {
		t.Errorf("a Responses image call must stream and not store: %v", payload)
	}
}

// A reference image turns a generate into an edit, and each reference is
// bracketed by a marker so the model can tell them apart.
func TestCodexImageBody_ReferencesBecomeEditWithMarkers(t *testing.T) {
	req := &codexImageRequest{
		Prompt: "make it blue",
		Images: []string{"AAA", "https://cdn.example/b.png"},
	}
	_, responsesModel, toolModel := codexImageModels("gpt-image-2.5")
	body, err := codexImageBody(req, responsesModel, toolModel)
	if err != nil {
		t.Fatalf("build body: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("parse body: %v", err)
	}
	tool := payload["tools"].([]any)[0].(map[string]any)
	if tool["action"] != "edit" {
		t.Errorf("action = %v, want edit when a reference is present", tool["action"])
	}
	input := payload["input"].([]any)[0].(map[string]any)
	content := input["content"].([]any)
	if len(content) != 7 {
		t.Fatalf("expected 2 bracketed references plus the prompt, got %d parts", len(content))
	}
	if text := content[0].(map[string]any)["text"]; text != "<image name=image1>" {
		t.Errorf("first marker = %v", text)
	}
	second := content[4].(map[string]any)
	if second["image_url"] != "https://cdn.example/b.png" {
		t.Errorf("a remote reference must pass through unchanged, got %v", second["image_url"])
	}
	if detail := second["detail"]; detail != codexImageRefDetail {
		t.Errorf("detail = %v, want %q", detail, codexImageRefDetail)
	}
}

// Without a tool model the request must not pin a tool, and must not send the
// reasoning object the tool path needs.
func TestCodexImageBody_SuffixedModelCarriesNoTool(t *testing.T) {
	req := &codexImageRequest{Prompt: "a red fox"}
	_, responsesModel, toolModel := codexImageModels("gpt-5.6-sol-image")
	body, err := codexImageBody(req, responsesModel, toolModel)
	if err != nil {
		t.Fatalf("build body: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("parse body: %v", err)
	}
	if payload["tool_choice"] != "auto" {
		t.Errorf("tool_choice = %v, want auto", payload["tool_choice"])
	}
	if _, present := payload["reasoning"]; present {
		t.Errorf("no tool model means no reasoning object: %v", payload)
	}
}

// codexImagePlanGateUpstream rejects the first calls with the plan-gate body
// and answers the rest with a stream, so a test can see the retry as well as
// the absence of one.
type codexImagePlanGateUpstream struct {
	server *httptest.Server
	bodies []map[string]any
	reject int
	status int
	body   string
}

func newCodexImagePlanGateUpstream(t *testing.T, reject, status int, body string) *codexImagePlanGateUpstream {
	t.Helper()
	up := &codexImagePlanGateUpstream{reject: reject, status: status, body: body}
	up.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(raw, &payload)
		up.bodies = append(up.bodies, payload)
		if len(up.bodies) <= up.reject {
			w.WriteHeader(up.status)
			_, _ = w.Write([]byte(up.body))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(codexImageStream("aW1hZ2U=", `{"input_tokens":7,"output_tokens":3,"total_tokens":10}`)))
	}))
	t.Cleanup(up.server.Close)
	return up
}

func (up *codexImagePlanGateUpstream) wire() providers.ProviderConfig {
	return providers.ProviderConfig{
		BaseURL:    up.server.URL + "/backend-api/codex/responses",
		AuthHeader: "Authorization",
		AuthScheme: "bearer",
	}
}

const codexPlanGateBody = `{"detail":"The 'gpt-5.6-sol' model is not supported when using Codex with a ChatGPT account."}`

// A ChatGPT plan that rejects the main model must not lose the turn: the same
// request is retried once on the fallback main model, and the recovered attempt
// bills and locks exactly like a first-try success.
func TestHandleImages_Codex_PlanGateFallbackRetriesOnceOnTerra(t *testing.T) {
	up := newCodexImagePlanGateUpstream(t, 1, http.StatusBadRequest, codexPlanGateBody)
	overrideCodexProvider(t, up.wire())
	handler, repo := newCodexImageHandler(t)

	req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"codex/gpt-image-2.5","prompt":"a red fox","size":"1024x1024"}`))
	rec := httptest.NewRecorder()

	handler.HandleImages(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected the fallback retry to answer 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(up.bodies) != 2 {
		t.Fatalf("expected exactly one retry, got %d upstream calls", len(up.bodies))
	}
	if got := up.bodies[0]["model"]; got != codexImagesMainModel {
		t.Errorf("first call model = %v, want the main model %q", got, codexImagesMainModel)
	}
	if got := up.bodies[1]["model"]; got != "gpt-5.6-terra" {
		t.Errorf("retry model = %v, want the fallback main model", got)
	}
	if up.bodies[0]["prompt_cache_key"] != up.bodies[1]["prompt_cache_key"] {
		t.Errorf("the retry must reuse the request, got cache key %v then %v", up.bodies[0]["prompt_cache_key"], up.bodies[1]["prompt_cache_key"])
	}
	tools, _ := up.bodies[1]["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("expected the image tool on the retry, got %v", up.bodies[1]["tools"])
	}
	if got := tools[0].(map[string]any)["model"]; got != "gpt-image-2.5" {
		t.Errorf("retry tool model = %v, want the requested image model", got)
	}

	rows, err := repo.GetRecentUsageHistory(50)
	if err != nil {
		t.Fatalf("read usage history: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected exactly one usage row for the recovered turn, got %d: %+v", len(rows), rows)
	}
	conn, err := repo.GetProviderConnectionByID("conn-codex-img")
	if err != nil || conn == nil {
		t.Fatalf("read connection: %v", err)
	}
	if strings.Contains(conn.Data, "modelLock_") {
		t.Errorf("a recovered attempt must not lock the account, got %s", conn.Data)
	}
}

// Only the plan gate is rewritten: another rejection of the same status, the
// same text on another status, a request that is not tool-hosted, and a retry
// that is rejected again must all leave the single attempt the caller sees.
func TestHandleImages_Codex_PlanGateFallbackOnlyForThePlanGate(t *testing.T) {
	tests := []struct {
		name      string
		model     string
		reject    int
		status    int
		body      string
		wantCalls int
	}{
		{
			name:      "another 400 is not retried",
			model:     "codex/gpt-image-2.5",
			reject:    1,
			status:    http.StatusBadRequest,
			body:      `{"detail":"invalid value for 'size'"}`,
			wantCalls: 1,
		},
		{
			name:      "the plan gate text on another status is not retried",
			model:     "codex/gpt-image-2.5",
			reject:    1,
			status:    http.StatusInternalServerError,
			body:      codexPlanGateBody,
			wantCalls: 1,
		},
		{
			name:      "a request that is not tool-hosted is not retried",
			model:     "codex/gpt-5.6-sol-image",
			reject:    1,
			status:    http.StatusBadRequest,
			body:      codexPlanGateBody,
			wantCalls: 1,
		},
		{
			name:      "a rejected retry stops at two calls",
			model:     "codex/gpt-image-2.5",
			reject:    2,
			status:    http.StatusBadRequest,
			body:      codexPlanGateBody,
			wantCalls: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			up := newCodexImagePlanGateUpstream(t, tt.reject, tt.status, tt.body)
			overrideCodexProvider(t, up.wire())
			handler, repo := newCodexImageHandler(t)

			req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"`+tt.model+`","prompt":"a red fox","size":"1024x1024"}`))
			rec := httptest.NewRecorder()

			handler.HandleImages(rec, req)

			if rec.Code != http.StatusBadGateway {
				t.Fatalf("expected 502, got %d: %s", rec.Code, rec.Body.String())
			}
			if len(up.bodies) != tt.wantCalls {
				t.Errorf("upstream calls = %d, want %d", len(up.bodies), tt.wantCalls)
			}
			for _, body := range up.bodies {
				if body["model"] == "gpt-5.6-terra" && tt.wantCalls == 1 {
					t.Errorf("no fallback may be sent for this rejection, got %v", body["model"])
				}
			}
			if rows, err := repo.GetRecentUsageHistory(50); err == nil && len(rows) != 0 {
				t.Errorf("a failed turn must record no usage, got %+v", rows)
			}
		})
	}
}

// codexNativeUpstream is a fake native Images endpoint: it records the path,
// the Accept header and the body it received, and answers a canned payload.
type codexNativeUpstream struct {
	server *httptest.Server
	path   string
	accept string
	body   map[string]any
	calls  int
}

func newCodexNativeUpstream(t *testing.T, payload string, status int) *codexNativeUpstream {
	t.Helper()
	up := &codexNativeUpstream{}
	up.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up.calls++
		up.path = r.URL.Path
		up.accept = r.Header.Get("Accept")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &up.body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(up.server.Close)
	return up
}

func (up *codexNativeUpstream) wire() providers.ProviderConfig {
	return providers.ProviderConfig{
		BaseURL:    up.server.URL + "/backend-api/codex/responses",
		AuthHeader: "Authorization",
		AuthScheme: "bearer",
	}
}

// A GPT Image model with the output controls the native endpoint honours must
// go to the native Images endpoint — the Responses image_generation path has
// returned unsupported `complexity=medium` errors for these models.
func TestHandleImages_Codex_ToolModelGoesNative(t *testing.T) {
	up := newCodexNativeUpstream(t, `{"created":1,"data":[{"b64_json":"aW1hZ2U="}],"usage":{"input_tokens":11,"output_tokens":4,"total_tokens":15}}`, http.StatusOK)
	overrideCodexProvider(t, up.wire())
	handler, repo := newCodexImageHandler(t)

	req := httptest.NewRequest("POST", "/v1/images/generations",
		strings.NewReader(`{"model":"codex/gpt-image-2.5","prompt":"a red fox","n":1,"size":"auto","output_format":"png","quality":"high","background":"opaque"}`))
	rec := httptest.NewRecorder()

	handler.HandleImages(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if up.calls != 1 {
		t.Errorf("the native path is a single send, got %d calls", up.calls)
	}
	if up.path != "/backend-api/codex/images/generations" {
		t.Errorf("path = %q, want the native Images endpoint", up.path)
	}
	if up.accept != "application/json" {
		t.Errorf("accept = %q, want application/json", up.accept)
	}
	want := map[string]any{
		"model":         "gpt-image-2.5",
		"prompt":        "a red fox",
		"n":             float64(1),
		"size":          "auto",
		"quality":       "high",
		"background":    "opaque",
		"output_format": "png",
	}
	for key, value := range want {
		if up.body[key] != value {
			t.Errorf("body[%q] = %v, want %v", key, up.body[key], value)
		}
	}
	if _, present := up.body["input"]; present {
		t.Errorf("the native request carries a prompt, never a Responses input: %v", up.body)
	}

	var served map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &served); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	data, _ := served["data"].([]any)
	if len(data) != 1 {
		t.Fatalf("expected one image, got %v", served["data"])
	}
	if got := data[0].(map[string]any)["b64_json"]; got != "aW1hZ2U=" {
		t.Errorf("b64_json = %v, want the generated image", got)
	}

	row := codexUsageRow(t, repo, "gpt-image-2.5")
	if row.PromptTokens != 11 || row.CompletionTokens != 4 {
		t.Errorf("usage row = %+v, want prompt=11 completion=4", row)
	}
}

// A native payload that answers a URL must reach the caller as a URL, not as an
// empty image, and a payload with no usable counters must record nothing.
func TestHandleImages_Codex_NativeAnswersURL(t *testing.T) {
	up := newCodexNativeUpstream(t, `{"created":1,"data":[{"url":"https://cdn.example/a.png"}]}`, http.StatusOK)
	overrideCodexProvider(t, up.wire())
	handler, repo := newCodexImageHandler(t)

	req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"codex/gpt-image-2.5","prompt":"a red fox"}`))
	rec := httptest.NewRecorder()

	handler.HandleImages(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var served map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &served); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	data, _ := served["data"].([]any)
	if len(data) != 1 {
		t.Fatalf("expected one image, got %v", served["data"])
	}
	item := data[0].(map[string]any)
	if item["url"] != "https://cdn.example/a.png" {
		t.Errorf("url = %v, want the answered URL", item["url"])
	}
	if _, present := item["b64_json"]; present {
		t.Errorf("a URL answer must not carry an empty b64_json: %v", item)
	}
	if got := codexUsageRowOrNil(repo, "gpt-image-2.5"); got != nil {
		t.Errorf("no usable counters means no usage row, got %+v", got)
	}
}

// A native payload with neither bytes nor a URL is an error, and a zero row is
// never written for it.
func TestHandleImages_Codex_NativeWithoutImageIsAnError(t *testing.T) {
	up := newCodexNativeUpstream(t, `{"created":1,"data":[]}`, http.StatusOK)
	overrideCodexProvider(t, up.wire())
	handler, repo := newCodexImageHandler(t)

	req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"codex/gpt-image-2.5","prompt":"a red fox"}`))
	rec := httptest.NewRecorder()

	handler.HandleImages(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d: %s", rec.Code, rec.Body.String())
	}
	if up.path != "/backend-api/codex/images/generations" {
		t.Errorf("path = %q, want the native Images endpoint", up.path)
	}
	if got := codexUsageRowOrNil(repo, "gpt-image-2.5"); got != nil {
		t.Errorf("no image means no usage row, got %+v", got)
	}
}

// A request that asks for output the native endpoint has been observed to
// ignore keeps the Responses path instead of being silently rerouted.
func TestHandleImages_Codex_ToolModelWithUnsupportedControlsStaysOnResponses(t *testing.T) {
	up := newCodexImageUpstream(t, codexImageStream("aW1hZ2U=", `{"input_tokens":5,"output_tokens":2,"total_tokens":7}`), http.StatusOK)
	overrideCodexProvider(t, providers.ProviderConfig{
		BaseURL:    up.server.URL + "/backend-api/codex/responses",
		AuthHeader: "Authorization",
		AuthScheme: "bearer",
	})
	handler, _ := newCodexImageHandler(t)

	req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"codex/gpt-image-2.5","prompt":"a red fox","size":"1024x1024"}`))
	rec := httptest.NewRecorder()

	handler.HandleImages(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if up.path != "/backend-api/codex/responses" {
		t.Errorf("path = %q, want the Responses endpoint", up.path)
	}
	tools, _ := up.body["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["model"] != "gpt-image-2.5" {
		t.Errorf("the Responses request must still host the image tool, got %v", up.body["tools"])
	}
}
