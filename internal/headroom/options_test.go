package headroom

import (
	"context"
	json "encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// captureRequest runs one Compress against a fake proxy, returning the JSON body
// the client actually sent.
func captureRequest(t *testing.T, client *HeadroomClient) map[string]any {
	t.Helper()

	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read failed", http.StatusBadRequest)
			return
		}
		if err := json.Unmarshal(raw, &sent); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		// Echo the role so the client's validation accepts the response.
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"messages":[{"role":"user","content":"compressed"}],` +
			`"tokens_before":100,"tokens_after":10,"tokens_saved":90}`))
	}))
	t.Cleanup(server.Close)

	client.baseURL = server.URL
	body := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"a long question"}]}`)
	if _, did, err := client.Compress(context.Background(), body, "", 1000); err != nil || !did {
		t.Fatalf("expected compression to run, did=%v err=%v", did, err)
	}
	return sent
}

func TestOptions_DefaultsOmitTheFlag(t *testing.T) {
	sent := captureRequest(t, NewClient("http://127.0.0.1:1", "", nil))

	config, ok := sent["config"].(map[string]any)
	if !ok {
		t.Fatalf("request has no config object: %v", sent["config"])
	}
	if config["mode"] != "lossy_inline" {
		t.Errorf("mode changed: %v", config["mode"])
	}
	if _, present := config["compress_user_messages"]; present {
		t.Errorf("default client sent compress_user_messages: %v", config)
	}
}

func TestOptions_EnabledAddsTheFlag(t *testing.T) {
	sent := captureRequest(t, NewClient("http://127.0.0.1:1", "", nil, WithCompressUserMessages(true)))

	config, ok := sent["config"].(map[string]any)
	if !ok {
		t.Fatalf("request has no config object: %v", sent["config"])
	}
	if config["mode"] != "lossy_inline" {
		t.Errorf("mode must stay required alongside the new flag, got %v", config["mode"])
	}
	if config["compress_user_messages"] != true {
		t.Errorf("compress_user_messages not sent as true: %v", config["compress_user_messages"])
	}
}

func TestOptions_DisabledIsTheSamePayloadAsDefault(t *testing.T) {
	sent := captureRequest(t, NewClient("http://127.0.0.1:1", "", nil, WithCompressUserMessages(false)))

	config, ok := sent["config"].(map[string]any)
	if !ok {
		t.Fatalf("request has no config object: %v", sent["config"])
	}
	if _, present := config["compress_user_messages"]; present {
		t.Errorf("explicit false still sent the key: %v", config)
	}
}
