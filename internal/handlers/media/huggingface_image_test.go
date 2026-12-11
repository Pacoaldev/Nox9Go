package media

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"nox9go/proxy/internal/db"
	"nox9go/proxy/internal/handlers/chat"
)

// huggingfaceUpstream is an httptest stand-in for the HuggingFace Inference
// Providers router (or a self-hosted TGI container). It records every POST the
// lane sends and answers according to the mode the test selects, so the lane's
// URL building, body shape and response parsing are exercised without a network
// call.
type huggingfaceUpstream struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex

	mode   string
	status int
	blob   []byte
	posts  []huggingfacePost
	gets   int
}

type huggingfacePost struct {
	path string
	body map[string]any
	auth string
}

func newHuggingfaceUpstream(t *testing.T) *huggingfaceUpstream {
	t.Helper()
	up := &huggingfaceUpstream{
		t:      t,
		mode:   "json-url",
		status: http.StatusOK,
		blob:   []byte("fake-image-bytes"),
	}
	up.server = httptest.NewServer(http.HandlerFunc(up.handle))
	t.Cleanup(up.server.Close)
	return up
}

func (up *huggingfaceUpstream) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		up.mu.Lock()
		up.gets++
		blob := up.blob
		up.mu.Unlock()
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(blob)
		return
	}

	raw, _ := readAll(r)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)

	up.mu.Lock()
	up.posts = append(up.posts, huggingfacePost{path: r.URL.Path, body: body, auth: r.Header.Get("Authorization")})
	mode, status, blob := up.mode, up.status, up.blob
	up.mu.Unlock()

	blobURL := up.server.URL + "/blob.png"
	switch mode {
	case "nonjson":
		w.Header().Set("Content-Type", "image/png")
		w.WriteHeader(status)
		_, _ = w.Write(blob)
	case "json-empty":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"images":[]}`))
	case "json-bare":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"image":{"url":"` + blobURL + `"}}`))
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"images":[{"url":"` + blobURL + `"}]}`))
	}
}

// use points the lane's router base at this fake.
func (up *huggingfaceUpstream) use(t *testing.T) {
	t.Helper()
	overrideHuggingfaceBaseURL(t, up.server.URL)
}

func (up *huggingfaceUpstream) snapshot() ([]huggingfacePost, int) {
	up.mu.Lock()
	defer up.mu.Unlock()
	return append([]huggingfacePost(nil), up.posts...), up.gets
}

func overrideHuggingfaceBaseURL(t *testing.T, base string) {
	t.Helper()
	orig := huggingfaceRouterBaseURL
	huggingfaceRouterBaseURL = base
	t.Cleanup(func() { huggingfaceRouterBaseURL = orig })
}

// newHuggingfaceHandler seeds one active huggingface connection. baseURL is the
// per-connection endpoint override; an empty value leaves the router base in
// use.
func newHuggingfaceHandler(t *testing.T, baseURL string) *MediaHandler {
	t.Helper()
	database, cleanup := setupMultimodalTestDB(t)
	t.Cleanup(cleanup)
	payload := map[string]any{"apiKey": "sk-hf-TEST"}
	if baseURL != "" {
		payload["baseUrl"] = baseURL
	}
	data, _ := json.Marshal(payload)
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-hf', 'huggingface', 'apikey', 'HuggingFace Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(data)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	return newTestMediaHandler(db.NewRepo(database))
}

// runHuggingfaceLane invokes the lane the way the media handler will: the
// resolved model travels in modelInfo, the raw body is the caller's.
func runHuggingfaceLane(t *testing.T, handler *MediaHandler, model, body string) (*httptest.ResponseRecorder, error) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	modelInfo := &chat.ModelInfo{Provider: "huggingface", Model: model}
	return rec, handler.handleHuggingfaceImage(rec, req, []byte(body), modelInfo)
}

type huggingfaceAnswer struct {
	Data []struct {
		B64JSON string `json:"b64_json"`
		URL     string `json:"url"`
	} `json:"data"`
}

func parseHuggingfaceAnswer(t *testing.T, rec *httptest.ResponseRecorder) huggingfaceAnswer {
	t.Helper()
	var answer huggingfaceAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("parse answer: %v: %s", err, rec.Body.String())
	}
	return answer
}

// A mapped text-to-image model and a mapped edit model must resolve to their
// fal-ai path on the router base; the model id itself never reaches the URL.
func TestHandleHuggingfaceImage_URLFromModelMap(t *testing.T) {
	tests := []struct {
		name     string
		model    string
		body     string
		wantPath string
	}{
		{
			name:     "text to image",
			model:    "black-forest-labs/FLUX.1-schnell",
			body:     `{"model":"huggingface/black-forest-labs/FLUX.1-schnell","prompt":"a red cube"}`,
			wantPath: "/fal-ai/fal-ai/flux/schnell",
		},
		{
			name:     "image to image",
			model:    "black-forest-labs/FLUX.1-Kontext-dev",
			body:     `{"model":"huggingface/black-forest-labs/FLUX.1-Kontext-dev","prompt":"make it blue","image":"data:image/png;base64,AAAA"}`,
			wantPath: "/fal-ai/fal-ai/flux-kontext/dev",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			up := newHuggingfaceUpstream(t)
			up.use(t)
			handler := newHuggingfaceHandler(t, "")
			rec, err := runHuggingfaceLane(t, handler, tt.model, tt.body)
			if err != nil {
				t.Fatalf("lane error: %v", err)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			posts, _ := up.snapshot()
			if len(posts) != 1 {
				t.Fatalf("upstream calls = %d, want 1", len(posts))
			}
			if posts[0].path != tt.wantPath {
				t.Errorf("path = %q, want %q", posts[0].path, tt.wantPath)
			}
		})
	}
}

// Every mapped model is served by fal-ai, which wants prompt/sync_mode plus the
// optional num_images and image_size (OpenAI "WxH" -> {width,height}).
func TestHandleHuggingfaceImage_FalBodyShape(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.use(t)
	handler := newHuggingfaceHandler(t, "")
	rec, err := runHuggingfaceLane(t, handler, "black-forest-labs/FLUX.1-schnell",
		`{"model":"huggingface/black-forest-labs/FLUX.1-schnell","prompt":"a red cube","n":3,"size":"1024x768"}`)
	if err != nil {
		t.Fatalf("lane error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	posts, _ := up.snapshot()
	if len(posts) != 1 {
		t.Fatalf("upstream calls = %d, want 1", len(posts))
	}
	body := posts[0].body
	if body["prompt"] != "a red cube" {
		t.Errorf("prompt = %v, want a red cube", body["prompt"])
	}
	if body["sync_mode"] != true {
		t.Errorf("sync_mode = %v, want true", body["sync_mode"])
	}
	if body["num_images"] != float64(3) {
		t.Errorf("num_images = %v, want 3", body["num_images"])
	}
	size, _ := body["image_size"].(map[string]any)
	if size["width"] != float64(1024) || size["height"] != float64(768) {
		t.Errorf("image_size = %v, want {1024 768}", body["image_size"])
	}
	if posts[0].auth != "Bearer sk-hf-TEST" {
		t.Errorf("Authorization = %q, want bearer key", posts[0].auth)
	}
}

// n = 1 and no size leave both optional fields out of the fal body; a size
// that is not "WxH" is left to the provider default.
func TestHandleHuggingfaceImage_FalBodyOmitsOptionalFields(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.use(t)
	handler := newHuggingfaceHandler(t, "")
	if _, err := runHuggingfaceLane(t, handler, "black-forest-labs/FLUX.1-schnell",
		`{"model":"huggingface/black-forest-labs/FLUX.1-schnell","prompt":"a red cube","n":1,"size":"16:9"}`); err != nil {
		t.Fatalf("lane error: %v", err)
	}
	posts, _ := up.snapshot()
	if len(posts) != 1 {
		t.Fatalf("upstream calls = %d, want 1", len(posts))
	}
	body := posts[0].body
	if _, ok := body["num_images"]; ok {
		t.Errorf("num_images present for n = 1: %v", body["num_images"])
	}
	if _, ok := body["image_size"]; ok {
		t.Errorf("image_size present for a non-WxH size: %v", body["image_size"])
	}
}

// An edit model sent without a source image must fail before dialing, and the
// error must tell the caller where to put the image.
func TestHandleHuggingfaceImage_EditWithoutSourceImageErrors(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.use(t)
	handler := newHuggingfaceHandler(t, "")
	_, err := runHuggingfaceLane(t, handler, "Qwen/Qwen-Image-Edit-2511",
		`{"model":"huggingface/Qwen/Qwen-Image-Edit-2511","prompt":"make it blue"}`)
	if err == nil {
		t.Fatal("edit model without a source image was accepted")
	}
	msg := err.Error()
	if !strings.Contains(msg, "image") || !strings.Contains(msg, "images") {
		t.Errorf("error does not tell the caller to send image/images: %v", err)
	}
	posts, gets := up.snapshot()
	if len(posts) != 0 || gets != 0 {
		t.Errorf("request reached upstream: posts=%d gets=%d", len(posts), gets)
	}
}

// An edit model places the source image where the mapping says: image_urls is
// the default, and a bare base64 ref becomes a data URI.
func TestHandleHuggingfaceImage_EditSendsSourceImage(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.use(t)
	handler := newHuggingfaceHandler(t, "")
	if _, err := runHuggingfaceLane(t, handler, "Qwen/Qwen-Image-Edit-2511",
		`{"model":"huggingface/Qwen/Qwen-Image-Edit-2511","prompt":"make it blue","image":"QUJDRA=="}`); err != nil {
		t.Fatalf("lane error: %v", err)
	}
	posts, _ := up.snapshot()
	if len(posts) != 1 {
		t.Fatalf("upstream calls = %d, want 1", len(posts))
	}
	refs, ok := posts[0].body["image_urls"].([]any)
	if !ok || len(refs) != 1 {
		t.Fatalf("image_urls = %v, want one entry", posts[0].body["image_urls"])
	}
	if refs[0] != "data:image/png;base64,QUJDRA==" {
		t.Errorf("image_urls[0] = %v, want a data URI", refs[0])
	}
}

// The single-image fal edit field (FLUX.1 Kontext) carries image_url instead of
// the image_urls array.
func TestHandleHuggingfaceImage_KontextUsesImageURLField(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.use(t)
	handler := newHuggingfaceHandler(t, "")
	if _, err := runHuggingfaceLane(t, handler, "black-forest-labs/FLUX.1-Kontext-dev",
		`{"model":"huggingface/black-forest-labs/FLUX.1-Kontext-dev","prompt":"make it blue","images":["https://example.com/in.png"]}`); err != nil {
		t.Fatalf("lane error: %v", err)
	}
	posts, _ := up.snapshot()
	if len(posts) != 1 {
		t.Fatalf("upstream calls = %d, want 1", len(posts))
	}
	if _, ok := posts[0].body["image_urls"]; ok {
		t.Errorf("image_urls present for a single-image edit field: %v", posts[0].body["image_urls"])
	}
	if posts[0].body["image_url"] != "https://example.com/in.png" {
		t.Errorf("image_url = %v, want the source URL", posts[0].body["image_url"])
	}
}

// fal answers JSON {"images":[{"url":"..."}]}; the lane fetches each URL and
// answers the OpenAI images shape with b64_json.
func TestHandleHuggingfaceImage_JSONImagesToB64(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.blob = []byte("image-bytes-here")
	up.use(t)
	handler := newHuggingfaceHandler(t, "")
	rec, err := runHuggingfaceLane(t, handler, "black-forest-labs/FLUX.1-schnell",
		`{"model":"huggingface/black-forest-labs/FLUX.1-schnell","prompt":"a red cube"}`)
	if err != nil {
		t.Fatalf("lane error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	answer := parseHuggingfaceAnswer(t, rec)
	if len(answer.Data) != 1 {
		t.Fatalf("data entries = %d, want 1", len(answer.Data))
	}
	want := base64.StdEncoding.EncodeToString(up.blob)
	if answer.Data[0].B64JSON != want {
		t.Errorf("b64_json = %q, want %q", answer.Data[0].B64JSON, want)
	}
	_, gets := up.snapshot()
	if gets != 1 {
		t.Errorf("image fetches = %d, want 1", gets)
	}
}

// A bare "image" field is accepted as well as the "images" array.
func TestHandleHuggingfaceImage_BareImageFieldToB64(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.mode = "json-bare"
	up.blob = []byte("bare-image-bytes")
	up.use(t)
	handler := newHuggingfaceHandler(t, "")
	rec, err := runHuggingfaceLane(t, handler, "black-forest-labs/FLUX.1-schnell",
		`{"model":"huggingface/black-forest-labs/FLUX.1-schnell","prompt":"a red cube"}`)
	if err != nil {
		t.Fatalf("lane error: %v", err)
	}
	answer := parseHuggingfaceAnswer(t, rec)
	if len(answer.Data) != 1 {
		t.Fatalf("data entries = %d, want 1", len(answer.Data))
	}
	if want := base64.StdEncoding.EncodeToString(up.blob); answer.Data[0].B64JSON != want {
		t.Errorf("b64_json = %q, want %q", answer.Data[0].B64JSON, want)
	}
}

// A non-JSON answer is raw image bytes: the body itself becomes b64_json.
func TestHandleHuggingfaceImage_NonJSONBytesToB64(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.mode = "nonjson"
	up.blob = []byte("raw-image-bytes")
	up.use(t)
	handler := newHuggingfaceHandler(t, "")
	rec, err := runHuggingfaceLane(t, handler, "black-forest-labs/FLUX.1-schnell",
		`{"model":"huggingface/black-forest-labs/FLUX.1-schnell","prompt":"a red cube"}`)
	if err != nil {
		t.Fatalf("lane error: %v", err)
	}
	answer := parseHuggingfaceAnswer(t, rec)
	if len(answer.Data) != 1 {
		t.Fatalf("data entries = %d, want 1", len(answer.Data))
	}
	if want := base64.StdEncoding.EncodeToString(up.blob); answer.Data[0].B64JSON != want {
		t.Errorf("b64_json = %q, want %q", answer.Data[0].B64JSON, want)
	}
}

// A JSON answer carrying no image is an error, not an empty 200.
func TestHandleHuggingfaceImage_NoImageInAnswerErrors(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.mode = "json-empty"
	up.use(t)
	handler := newHuggingfaceHandler(t, "")
	_, err := runHuggingfaceLane(t, handler, "black-forest-labs/FLUX.1-schnell",
		`{"model":"huggingface/black-forest-labs/FLUX.1-schnell","prompt":"a red cube"}`)
	if err == nil {
		t.Fatal("a JSON answer without an image was accepted")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "no image") {
		t.Errorf("error does not say the provider returned no image: %v", err)
	}
}

// A model that is not in the router map has no fal path to reach, and the error
// must name it.
func TestHandleHuggingfaceImage_MissingMappingNamesModel(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.use(t)
	handler := newHuggingfaceHandler(t, "")
	_, err := runHuggingfaceLane(t, handler, "some-org/Unknown-Model",
		`{"model":"huggingface/some-org/Unknown-Model","prompt":"a red cube"}`)
	if err == nil {
		t.Fatal("unmapped model was accepted")
	}
	if !strings.Contains(err.Error(), "some-org/Unknown-Model") {
		t.Errorf("error does not name the model: %v", err)
	}
	posts, gets := up.snapshot()
	if len(posts) != 0 || gets != 0 {
		t.Errorf("request reached upstream: posts=%d gets=%d", len(posts), gets)
	}
}

// A per-connection base URL keeps the self-hosted (TGI) contract: the model id
// is the path and the body is the legacy {"inputs": prompt} shape, with a raw
// byte answer becoming b64_json.
func TestHandleHuggingfaceImage_CustomBaseURLPassthrough(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.mode = "nonjson"
	up.blob = []byte("self-hosted-bytes")
	handler := newHuggingfaceHandler(t, up.server.URL)
	rec, err := runHuggingfaceLane(t, handler, "my-org/my-tgi-model",
		`{"model":"huggingface/my-org/my-tgi-model","prompt":"a red cube"}`)
	if err != nil {
		t.Fatalf("lane error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	posts, _ := up.snapshot()
	if len(posts) != 1 {
		t.Fatalf("upstream calls = %d, want 1", len(posts))
	}
	if posts[0].path != "/my-org/my-tgi-model" {
		t.Errorf("path = %q, want /my-org/my-tgi-model", posts[0].path)
	}
	if posts[0].body["inputs"] != "a red cube" {
		t.Errorf("legacy inputs = %v, want the prompt", posts[0].body["inputs"])
	}
	answer := parseHuggingfaceAnswer(t, rec)
	if len(answer.Data) != 1 {
		t.Fatalf("data entries = %d, want 1", len(answer.Data))
	}
	if want := base64.StdEncoding.EncodeToString(up.blob); answer.Data[0].B64JSON != want {
		t.Errorf("b64_json = %q, want %q", answer.Data[0].B64JSON, want)
	}
}

// On a custom endpoint the client-controlled model id lands in a URL path, so a
// traversal or query injection must be refused before dialing.
func TestHandleHuggingfaceImage_CustomBaseRejectsTraversal(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	handler := newHuggingfaceHandler(t, up.server.URL)
	_, err := runHuggingfaceLane(t, handler, "../../etc/passwd",
		`{"model":"huggingface/../../etc/passwd","prompt":"a red cube"}`)
	if err == nil {
		t.Fatal("traversal model was accepted")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "invalid model") {
		t.Errorf("error does not name the invalid model id: %v", err)
	}
	posts, gets := up.snapshot()
	if len(posts) != 0 || gets != 0 {
		t.Errorf("dialed despite the traversal guard: posts=%d gets=%d", len(posts), gets)
	}
}

// A request without a prompt cannot be sent to fal and must fail before dialing.
func TestHandleHuggingfaceImage_MissingPromptErrors(t *testing.T) {
	up := newHuggingfaceUpstream(t)
	up.use(t)
	handler := newHuggingfaceHandler(t, "")
	_, err := runHuggingfaceLane(t, handler, "black-forest-labs/FLUX.1-schnell",
		`{"model":"huggingface/black-forest-labs/FLUX.1-schnell"}`)
	if err == nil {
		t.Fatal("request without a prompt was accepted")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "prompt") {
		t.Errorf("error does not name the missing prompt: %v", err)
	}
	posts, _ := up.snapshot()
	if len(posts) != 0 {
		t.Errorf("dialed without a prompt: %d calls", len(posts))
	}
}

func readAll(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	return io.ReadAll(r.Body)
}
