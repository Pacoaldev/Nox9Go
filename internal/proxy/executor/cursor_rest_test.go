package executor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nox9go/proxy/internal/proxy"
)

// cursorRESTServer points the executor at a fake Cloud Agents API for the
// duration of one test and restores the documented host afterwards.
func cursorRESTServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	previous := cursorRESTBase
	cursorRESTBase = server.URL
	t.Cleanup(func() {
		cursorRESTBase = previous
		server.Close()
	})
	return server
}

// cursorRESTUpstream is a fake that creates an agent and streams the supplied
// SSE frames from the run, recording the create body it received.
func cursorRESTUpstream(t *testing.T, created *string, frames []string) *httptest.Server {
	t.Helper()
	return cursorRESTServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/agents":
			body := make([]byte, r.ContentLength)
			_, _ = r.Body.Read(body)
			if created != nil {
				*created = string(body)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"agent":{"id":"bc-1","latestRunId":"run-1"},"run":{"id":"run-1","status":"CREATING"}}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/stream"):
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			for _, frame := range frames {
				_, _ = w.Write([]byte(frame))
			}
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func cursorSSE(name, data string) string {
	return "event: " + name + "\ndata: " + data + "\n\n"
}

// TestForwardCursorRESTForwardsAssistantDeltas proves the whole REST turn: the
// agent is created, each assistant delta reaches the client as an OpenAI chunk,
// and the terminal frames close the stream.
func TestForwardCursorRESTForwardsAssistantDeltas(t *testing.T) {
	cursorRESTUpstream(t, nil, []string{
		cursorSSE("status", `{"runId":"run-1","status":"RUNNING"}`),
		cursorSSE("assistant", `{"text":"Hello "}`),
		cursorSSE("thinking", `{"text":"considering"}`),
		cursorSSE("assistant", `{"text":"world"}`),
		cursorSSE("heartbeat", `{}`),
		// The result carries no text on purpose: only the deltas can supply the
		// answer here, so a turn that stops forwarding them fails this test
		// instead of being masked by the terminal frame's copy.
		cursorSSE("result", `{"runId":"run-1","status":"FINISHED"}`),
		cursorSSE("done", `{}`),
	})
	recorder := httptest.NewRecorder()
	req := cursorTestRequest(`{"model":"cu/default","messages":[{"role":"user","content":"hi"}]}`, true, http.DefaultClient)
	req.Client = &http.Client{}
	if err := ForwardCursor(recorder, req); err != nil {
		t.Fatalf("ForwardCursor: %v", err)
	}
	body := recorder.Body.String()
	for _, want := range []string{"Hello ", "world", "[DONE]", "chat.completion.chunk"} {
		if !strings.Contains(body, want) {
			t.Errorf("stream missing %q:\n%s", want, body)
		}
	}
	// Reasoning is not answer content and must never reach the client.
	if strings.Contains(body, "considering") {
		t.Errorf("thinking text leaked into the answer:\n%s", body)
	}
}

// TestForwardCursorRESTErrorEventIsMapped keeps the upstream code and message.
func TestForwardCursorRESTErrorEventIsMapped(t *testing.T) {
	cursorRESTUpstream(t, nil, []string{
		cursorSSE("error", `{"code":"insufficient_credits","message":"out of credits"}`),
		cursorSSE("done", `{}`),
	})
	recorder := httptest.NewRecorder()
	req := cursorTestRequest(`{"model":"cu/default","messages":[{"role":"user","content":"hi"}]}`, true, &http.Client{})
	err := ForwardCursor(recorder, req)
	if err == nil {
		t.Fatalf("a run that errored must not succeed: %s", recorder.Body.String())
	}
	if !strings.Contains(err.Error(), "out of credits") {
		t.Errorf("error lost the upstream message: %v", err)
	}
}

// TestForwardCursorRESTNoTextIsAnError names the events instead of returning an
// empty answer, so a silent upstream is diagnosable.
func TestForwardCursorRESTNoTextIsAnError(t *testing.T) {
	cursorRESTUpstream(t, nil, []string{
		cursorSSE("status", `{"runId":"run-1","status":"RUNNING"}`),
		cursorSSE("done", `{}`),
	})
	recorder := httptest.NewRecorder()
	req := cursorTestRequest(`{"model":"cu/default","messages":[{"role":"user","content":"hi"}]}`, false, &http.Client{})
	err := ForwardCursor(recorder, req)
	if err == nil {
		t.Fatalf("a run with no text must be an error, got: %s", recorder.Body.String())
	}
	if !strings.Contains(err.Error(), "status") {
		t.Errorf("error does not name the events seen: %v", err)
	}
}

// TestForwardCursorRESTRejectedKeyIsA401 keeps a refused credential separate
// from a gateway failure so the dashboard can say what is wrong.
func TestForwardCursorRESTRejectedKeyIsA401(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			cursorRESTServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"code":"error","message":"Invalid Service Token"}`))
			})
			recorder := httptest.NewRecorder()
			req := cursorTestRequest(`{"model":"cu/default","messages":[{"role":"user","content":"hi"}]}`, false, &http.Client{})
			err := ForwardCursor(recorder, req)
			var upstreamErr *proxy.UpstreamError
			if !errors.As(err, &upstreamErr) {
				t.Fatalf("error = %T %v, want *proxy.UpstreamError", err, err)
			}
			if upstreamErr.StatusCode != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", upstreamErr.StatusCode)
			}
			if !strings.Contains(err.Error(), "Invalid Service Token") {
				t.Errorf("error lost the upstream reason: %v", err)
			}
		})
	}
}

// TestForwardCursorRESTCreateBody pins the create request: the model is omitted
// for the default so the account default resolves, and the prompt carries the
// whole conversation rather than only the last turn.
func TestForwardCursorRESTCreateBody(t *testing.T) {
	tests := []struct {
		name      string
		model     string
		wantModel string
	}{
		{name: "default omits the model", model: "cu/default", wantModel: ""},
		{name: "explicit model is sent", model: "cu/gpt-5.2", wantModel: "gpt-5.2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var created string
			cursorRESTUpstream(t, &created, []string{
				cursorSSE("assistant", `{"text":"ok"}`),
				cursorSSE("done", `{}`),
			})
			recorder := httptest.NewRecorder()
			req := cursorTestRequest(`{"model":"`+tt.model+`","messages":[`+
				`{"role":"system","content":"be terse"},`+
				`{"role":"user","content":"first question"},`+
				`{"role":"assistant","content":"first answer"},`+
				`{"role":"user","content":"second question"}]}`, true, &http.Client{})
			if err := ForwardCursor(recorder, req); err != nil {
				t.Fatalf("ForwardCursor: %v", err)
			}

			var sent struct {
				Prompt struct {
					Text string `json:"text"`
				} `json:"prompt"`
				Model *struct {
					ID string `json:"id"`
				} `json:"model"`
			}
			if err := json.Unmarshal([]byte(created), &sent); err != nil {
				t.Fatalf("decode create body %q: %v", created, err)
			}
			gotModel := ""
			if sent.Model != nil {
				gotModel = sent.Model.ID
			}
			if gotModel != tt.wantModel {
				t.Errorf("model = %q, want %q", gotModel, tt.wantModel)
			}
			for _, want := range []string{"be terse", "first question", "first answer", "second question"} {
				if !strings.Contains(sent.Prompt.Text, want) {
					t.Errorf("prompt dropped %q:\n%s", want, sent.Prompt.Text)
				}
			}
		})
	}
}

// TestForwardCursorRESTNonStreamCollects joins the deltas into one completion.
func TestForwardCursorRESTNonStreamCollects(t *testing.T) {
	cursorRESTUpstream(t, nil, []string{
		cursorSSE("assistant", `{"text":"Hello "}`),
		cursorSSE("assistant", `{"text":"world"}`),
		cursorSSE("result", `{"runId":"run-1","status":"FINISHED","text":"Hello world"}`),
		cursorSSE("done", `{}`),
	})
	recorder := httptest.NewRecorder()
	req := cursorTestRequest(`{"model":"cu/default","messages":[{"role":"user","content":"hi"}]}`, false, &http.Client{})
	if err := ForwardCursor(recorder, req); err != nil {
		t.Fatalf("ForwardCursor: %v", err)
	}
	var completion struct {
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &completion); err != nil {
		t.Fatalf("decode completion %q: %v", recorder.Body.String(), err)
	}
	if completion.Object != "chat.completion" {
		t.Errorf("object = %q, want chat.completion", completion.Object)
	}
	if len(completion.Choices) != 1 || completion.Choices[0].Message.Content != "Hello world" {
		t.Errorf("content = %q, want %q", completion.Choices[0].Message.Content, "Hello world")
	}
}

// TestForwardCursorRESTEventSizeCap refuses an event larger than the cap rather
// than buffering it without bound.
func TestForwardCursorRESTEventSizeCap(t *testing.T) {
	huge := strings.Repeat("a", cursorRESTMaxEventBytes+1024)
	cursorRESTUpstream(t, nil, []string{cursorSSE("assistant", `{"text":"`+huge+`"}`)})
	recorder := httptest.NewRecorder()
	req := cursorTestRequest(`{"model":"cu/default","messages":[{"role":"user","content":"hi"}]}`, false, &http.Client{})
	err := ForwardCursor(recorder, req)
	if err == nil {
		t.Fatal("an oversized event must be refused")
	}
	if !strings.Contains(err.Error(), "bytes") {
		t.Errorf("error does not mention the cap: %v", err)
	}
}

// TestForwardCursorRESTTurnTimeout maps a turn that never answers onto a 504
// instead of hanging.
func TestForwardCursorRESTTurnTimeout(t *testing.T) {
	// The handler sleeps rather than waiting on r.Context().Done(): a handler
	// blocked on its own context makes httptest's Close wait forever, which
	// turns this test into a hang instead of a failure.
	cursorRESTServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	recorder := httptest.NewRecorder()
	req := cursorTestRequest(`{"model":"cu/default","messages":[{"role":"user","content":"hi"}]}`, false, &http.Client{})
	req.Ctx = ctx
	err := ForwardCursor(recorder, req)
	var upstreamErr *proxy.UpstreamError
	if !errors.As(err, &upstreamErr) {
		t.Fatalf("error = %T %v, want *proxy.UpstreamError", err, err)
	}
	if upstreamErr.StatusCode != http.StatusGatewayTimeout {
		t.Errorf("status = %d, want 504", upstreamErr.StatusCode)
	}
}
