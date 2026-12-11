package media

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"nox9go/proxy/internal/db"
)

// nanobananaUpstream is an httptest stand-in for NanoBanana's submit + poll
// endpoints. It records what the lane sent and answers with the canned bodies
// each test installs, so the async submit/poll protocol is exercised without a
// network call.
type nanobananaUpstream struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex

	submitStatus  int
	submitBodyOut string
	submitCalls   int
	submitBody    map[string]any
	submitAuth    string

	pollResponses []string
	pollCalls     int
	pollTaskIDs   []string
	pollAuth      []string
}

func newNanobananaUpstream(t *testing.T) *nanobananaUpstream {
	t.Helper()
	up := &nanobananaUpstream{
		t:             t,
		submitStatus:  http.StatusOK,
		submitBodyOut: `{"code":200,"data":{"taskId":"task-1"}}`,
		pollResponses: []string{`{"code":200,"data":{"successFlag":1,"response":{"resultImageUrl":"https://cdn.example/nb.png"}}}`},
	}
	up.server = httptest.NewServer(http.HandlerFunc(up.handle))
	t.Cleanup(up.server.Close)
	return up
}

func (up *nanobananaUpstream) handle(w http.ResponseWriter, r *http.Request) {
	up.mu.Lock()
	defer up.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")

	switch {
	case strings.HasSuffix(r.URL.Path, "/generate"):
		up.submitCalls++
		up.submitAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &up.submitBody)
		w.WriteHeader(up.submitStatus)
		_, _ = io.WriteString(w, up.submitBodyOut)
	case strings.HasSuffix(r.URL.Path, "/record-info"):
		idx := up.pollCalls
		up.pollCalls++
		up.pollTaskIDs = append(up.pollTaskIDs, r.URL.Query().Get("taskId"))
		up.pollAuth = append(up.pollAuth, r.Header.Get("Authorization"))
		body := `{"code":200,"data":{"successFlag":0}}`
		if len(up.pollResponses) > 0 {
			if idx < len(up.pollResponses) {
				body = up.pollResponses[idx]
			} else {
				body = up.pollResponses[len(up.pollResponses)-1]
			}
		}
		_, _ = io.WriteString(w, body)
	default:
		up.t.Errorf("unexpected nanobanana path %s", r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}

// use points the lane at this fake for submit and poll.
func (up *nanobananaUpstream) use(t *testing.T) {
	t.Helper()
	overrideNanobananaURLs(t,
		up.server.URL+"/api/v1/nanobanana/generate",
		up.server.URL+"/api/v1/nanobanana/record-info")
}

func (up *nanobananaUpstream) snapshot() (map[string]any, int, []string, []string) {
	up.mu.Lock()
	defer up.mu.Unlock()
	body := make(map[string]any, len(up.submitBody))
	for k, v := range up.submitBody {
		body[k] = v
	}
	return body, up.submitCalls, append([]string(nil), up.pollTaskIDs...), append([]string(nil), up.pollAuth...)
}

// overrideNanobananaURLs redirects the lane's two constants at test fakes and
// restores them afterwards.
func overrideNanobananaURLs(t *testing.T, submit, poll string) {
	t.Helper()
	origSubmit, origPoll := nanobananaSubmitBaseURL, nanobananaPollBaseURL
	nanobananaSubmitBaseURL, nanobananaPollBaseURL = submit, poll
	t.Cleanup(func() {
		nanobananaSubmitBaseURL, nanobananaPollBaseURL = origSubmit, origPoll
	})
}

// fastNanobananaPoll shrinks the 1500 ms production poll interval to 1 ms so a
// multi-poll case finishes in milliseconds.
func fastNanobananaPoll(t *testing.T) {
	t.Helper()
	orig := nanobananaPollInterval
	nanobananaPollInterval = time.Millisecond
	t.Cleanup(func() { nanobananaPollInterval = orig })
}

func newNanobananaHandler(t *testing.T) *MediaHandler {
	t.Helper()
	database, cleanup := setupMultimodalTestDB(t)
	t.Cleanup(cleanup)
	data, _ := json.Marshal(map[string]any{"apiKey": "sk-nb-TEST"})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-nb', 'nanobanana', 'apikey', 'NanoBanana Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(data)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	return newTestMediaHandler(db.NewRepo(database))
}

func nanobananaImagesRequest(body string) (*http.Request, *httptest.ResponseRecorder) {
	req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req, httptest.NewRecorder()
}

func nanobananaImageURL(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct {
		Data []struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("parse response: %v: %s", err, rec.Body.String())
	}
	if len(resp.Data) == 0 {
		t.Fatalf("response carries no image: %s", rec.Body.String())
	}
	return resp.Data[0].URL
}

// The submit body is NanoBanana's contract: the misspelled type values, the
// aspect ratio instead of the pixel size, the image count and a callback URL.
func TestHandleImages_Nanobanana_SubmitBody(t *testing.T) {
	up := newNanobananaUpstream(t)
	up.use(t)
	fastNanobananaPoll(t)
	handler := newNanobananaHandler(t)

	req, rec := nanobananaImagesRequest(`{"model":"nanobanana/nanobanana-pro","prompt":"a red cube on a white table","n":2,"size":"1792x1024"}`)
	handler.HandleImages(rec, req)

	body, submitCalls, _, _ := up.snapshot()
	if submitCalls != 1 {
		t.Fatalf("submit calls = %d, want 1", submitCalls)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := body["type"]; got != "TEXTTOIAMGE" {
		t.Errorf("type = %v, want TEXTTOIAMGE", got)
	}
	if got := body["numImages"]; got != float64(2) {
		t.Errorf("numImages = %v, want 2", got)
	}
	if got := body["image_size"]; got != "16:9" {
		t.Errorf("image_size = %v, want 16:9", got)
	}
	if cb, _ := body["callBackUrl"].(string); strings.TrimSpace(cb) == "" {
		t.Errorf("callBackUrl missing: %v", body["callBackUrl"])
	}
}

// A record-info answer with successFlag 1 and a resultImageUrl becomes the
// OpenAI images answer, and the poll repeats until the task is terminal.
func TestHandleImages_Nanobanana_PollReturnsResultURL(t *testing.T) {
	up := newNanobananaUpstream(t)
	up.pollResponses = []string{
		`{"code":200,"data":{"successFlag":0}}`,
		`{"code":200,"data":{"successFlag":1,"response":{"resultImageUrl":"https://cdn.example/result.png"}}}`,
	}
	up.use(t)
	fastNanobananaPoll(t)
	handler := newNanobananaHandler(t)

	req, rec := nanobananaImagesRequest(`{"model":"nanobanana/nanobanana-flash","prompt":"a red cube"}`)
	handler.HandleImages(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := nanobananaImageURL(t, rec); got != "https://cdn.example/result.png" {
		t.Errorf("image url = %q, want https://cdn.example/result.png", got)
	}
	_, _, taskIDs, pollAuth := up.snapshot()
	if len(taskIDs) != 2 {
		t.Fatalf("poll calls = %d (%v), want 2", len(taskIDs), taskIDs)
	}
	for _, id := range taskIDs {
		if id != "task-1" {
			t.Errorf("poll taskId = %q, want task-1", id)
		}
	}
	for _, auth := range pollAuth {
		if auth != "Bearer sk-nb-TEST" {
			t.Errorf("poll Authorization = %q, want bearer key", auth)
		}
	}
}

// resultImageUrl absent falls back to originImageUrl.
func TestHandleImages_Nanobanana_PollFallsBackToOriginURL(t *testing.T) {
	up := newNanobananaUpstream(t)
	up.pollResponses = []string{`{"code":200,"data":{"successFlag":1,"response":{"originImageUrl":"https://cdn.example/origin.png"}}}`}
	up.use(t)
	fastNanobananaPoll(t)
	handler := newNanobananaHandler(t)

	req, rec := nanobananaImagesRequest(`{"model":"nanobanana/nanobanana-flash","prompt":"a red cube"}`)
	handler.HandleImages(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := nanobananaImageURL(t, rec); got != "https://cdn.example/origin.png" {
		t.Errorf("image url = %q, want https://cdn.example/origin.png", got)
	}
}

// successFlag 2 (or 3) is a failure carrying errorMessage; the caller must see
// that message, not a generic poll timeout.
func TestHandleImages_Nanobanana_PollFailureFlag(t *testing.T) {
	up := newNanobananaUpstream(t)
	up.pollResponses = []string{`{"code":200,"data":{"successFlag":2,"errorMessage":"content policy violation"}}`}
	up.use(t)
	fastNanobananaPoll(t)
	handler := newNanobananaHandler(t)

	req, rec := nanobananaImagesRequest(`{"model":"nanobanana/nanobanana-flash","prompt":"a red cube"}`)
	handler.HandleImages(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatalf("failure flag answered 200: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "content policy violation") {
		t.Errorf("body does not carry errorMessage: %s", rec.Body.String())
	}
}

// A submit code other than 200 is an error carrying msg.
func TestHandleImages_Nanobanana_SubmitCodeError(t *testing.T) {
	up := newNanobananaUpstream(t)
	up.submitBodyOut = `{"code":401,"msg":"invalid api key"}`
	up.use(t)
	fastNanobananaPoll(t)
	handler := newNanobananaHandler(t)

	req, rec := nanobananaImagesRequest(`{"model":"nanobanana/nanobanana-flash","prompt":"a red cube"}`)
	handler.HandleImages(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatalf("submit error answered 200: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invalid api key") {
		t.Errorf("body does not carry msg: %s", rec.Body.String())
	}
}

// A 200 submit without a taskId cannot be polled and must be an error.
func TestHandleImages_Nanobanana_MissingTaskID(t *testing.T) {
	up := newNanobananaUpstream(t)
	up.submitBodyOut = `{"code":200,"data":{}}`
	up.use(t)
	fastNanobananaPoll(t)
	handler := newNanobananaHandler(t)

	req, rec := nanobananaImagesRequest(`{"model":"nanobanana/nanobanana-flash","prompt":"a red cube"}`)
	handler.HandleImages(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatalf("missing taskId answered 200: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "taskId") {
		t.Errorf("body does not name the missing taskId: %s", rec.Body.String())
	}
}

// A plaintext poll to a remote host would send the task id and the API key in
// the clear; the lane refuses it before dialing. Loopback (the test fake) is
// allowed, a public http host is not.
func TestHandleImages_Nanobanana_NonHTTPSPollRefused(t *testing.T) {
	up := newNanobananaUpstream(t)
	fastNanobananaPoll(t)
	overrideNanobananaURLs(t,
		up.server.URL+"/api/v1/nanobanana/generate",
		"http://api.nanobananaapi.ai/api/v1/nanobanana/record-info")
	handler := newNanobananaHandler(t)

	req, rec := nanobananaImagesRequest(`{"model":"nanobanana/nanobanana-flash","prompt":"a red cube"}`)
	handler.HandleImages(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatalf("non-https poll answered 200: %s", rec.Body.String())
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "poll") {
		t.Errorf("body does not name the refused poll: %s", rec.Body.String())
	}
	_, _, taskIDs, _ := up.snapshot()
	if len(taskIDs) != 0 {
		t.Errorf("a poll reached the fake despite the refusal: %q", taskIDs)
	}
}
