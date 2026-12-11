package media

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nox9go/proxy/internal/db"
)

// A connection whose host cannot be turned into a URL used to end the image
// lane with nothing but a log line: the caller saw an empty 200 for a request
// that never left the gateway. The failure has to reach the caller as an error.
func TestHandleImages_MalformedTargetURLIsReportedNotSilent(t *testing.T) {
	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	seedOpenAIConn(t, database, "://not a url")
	repo := db.NewRepo(database)
	handler := newTestMediaHandler(repo)

	req := httptest.NewRequest("POST", "/v1/images/generations",
		strings.NewReader(`{"model":"openai/dall-e-3","prompt":"a red cube on a white table","n":1}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.HandleImages(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatalf("empty 200 for a request that never left the gateway: body=%q", rec.Body.String())
	}
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "create request") {
		t.Errorf("body does not name the failure: %s", rec.Body.String())
	}
}
