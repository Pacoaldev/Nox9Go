package executor

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nox9go/proxy/internal/providers"
	"nox9go/proxy/internal/proxy"
)

const cursorTestToken = "cursor-secret-token-0123456789"

// cursorAnswerFrame builds one AgentServerMessage frame carrying a text delta.
func cursorAnswerFrame(text string) []byte {
	textDelta := cursorString(1, text)
	update := cursorField(cursorFieldTextDelta, textDelta)
	return cursorWrapFrame(cursorField(cursorFieldInteractionUpdt, update))
}

// cursorTestErrorFrame builds the frame an upstream error arrives in.
func cursorTestErrorFrame(code, message string) []byte {
	body := []byte(`{"error":{"code":"` + code + `","message":"` + message + `"}}`)
	return cursorWrapFrame(body)
}

// cursorTestRequest is an OpenAI Chat Completions request aimed at a fake
// Cursor upstream. The connection still carries a machine id: the cursor-agent
// header set no longer sends one, so it must not affect the request.
func cursorTestRequest(body string, stream bool, client *http.Client) *Request {
	return &Request{
		Ctx:      context.Background(),
		Provider: "cursor",
		Client:   client,
		Config:   &providers.ProviderConfig{BaseURL: "http://cursor.test"},
		APIKey:   cursorTestToken,
		Body:     []byte(body),
		IsStream: stream,
		ConnData: map[string]any{"machineId": "11111111-1111-1111-1111-111111111111"},
	}
}

// cursorTestUpstream starts a fake Cursor AgentService and returns a request
// pointed at it.
func cursorTestUpstream(t *testing.T, handler http.HandlerFunc, body string, stream bool) *Request {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	req := cursorTestRequest(body, stream, server.Client())
	req.Config.BaseURL = server.URL
	return req
}

// cursorDecodeRunBody decodes the framed run_request the executor sent and
// returns the model ids it carries plus the prompt, as one string per field.
func cursorDecodeRunBody(t *testing.T, body []byte) (modelFields string, prompt string) {
	t.Helper()
	frames, err := cursorParseFrames(body)
	if err != nil {
		t.Fatalf("parse sent frames: %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("sent %d frame(s), want 1", len(frames))
	}
	run := cursorNested(t, frames[0].payload, 1, "AgentClientMessage.run_request")
	action := cursorNested(t, run, 2, "RunRequest.conversation_action")
	userAction := cursorNested(t, action, 1, "ConversationAction.user_action")
	userMessage := cursorNested(t, userAction, 1, "UserMessageAction.user_message")
	modelDetails := cursorNested(t, run, 3, "RunRequest.model_details")
	requested := cursorNested(t, run, 9, "RunRequest.requested_model")
	modelID := cursorNestedString(t, modelDetails, 1, "ModelDetails.model_id")
	requestedID := cursorNestedString(t, requested, 1, "RequestedModel.model_id")
	return modelID + "|" + requestedID, cursorNestedString(t, userMessage, 1, "UserMessage.text")
}

// cursorNested returns the payload of one length-delimited field.
func cursorNested(t *testing.T, payload []byte, field int, what string) []byte {
	t.Helper()
	for _, decoded := range cursorDecodeMessage(payload) {
		if decoded.num == field {
			return decoded.value
		}
	}
	t.Fatalf("%s: field %d missing", what, field)
	return nil
}

// cursorNestedString returns one length-delimited field as text.
func cursorNestedString(t *testing.T, payload []byte, field int, what string) string {
	t.Helper()
	return string(cursorNested(t, payload, field, what))
}

func TestForwardCursorRunRequest(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantModel  string
		wantPrompt string
	}{
		{
			name:       "single user turn",
			body:       `{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"}]}`,
			wantModel:  "gpt-5.2",
			wantPrompt: "hi",
		},
		{
			name:       "system turn is folded in front",
			body:       `{"model":"gpt-5.2","messages":[{"role":"system","content":"be terse"},{"role":"user","content":"hi"}]}`,
			wantModel:  "gpt-5.2",
			wantPrompt: "be terse\n\nhi",
		},
		{
			name:       "provider prefix is stripped",
			body:       `{"model":"cu/claude-4.5-sonnet","messages":[{"role":"user","content":"hi"}]}`,
			wantModel:  "claude-4.5-sonnet",
			wantPrompt: "hi",
		},
		{
			name:       "assistant history keeps its role label",
			body:       `{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"hello"},{"role":"user","content":"again"}]}`,
			wantModel:  "gpt-5.2",
			wantPrompt: "User: hi\n\nAssistant: hello\n\nUser: again",
		},
		{
			name:       "tool result keeps the tool name",
			body:       `{"model":"gpt-5.2","messages":[{"role":"user","content":"run it"},{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"bash","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"ls output"}]}`,
			wantModel:  "gpt-5.2",
			wantPrompt: "User: run it\n\nAssistant: [called bash with {}]\n\nTool result (bash) ls output",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sentBody []byte
			var gotAuth, gotContentType, gotTraceparent, gotBackendTraceparent string
			var gotRequestID, gotOriginalRequestID string
			req := cursorTestUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				gotAuth = r.Header.Get("authorization")
				gotContentType = r.Header.Get("content-type")
				gotTraceparent = r.Header.Get("traceparent")
				gotBackendTraceparent = r.Header.Get("backend-traceparent")
				gotRequestID = r.Header.Get("x-request-id")
				gotOriginalRequestID = r.Header.Get("x-original-request-id")
				if r.URL.Path != cursorAgentRunPath {
					t.Errorf("path = %q, want %q", r.URL.Path, cursorAgentRunPath)
				}
				// The Run stream stays open for the whole turn, so the handler reads
				// the run_request frame rather than waiting for the body to end.
				sentBody, _ = cursorTestReadFrame(r.Body)
				_, _ = w.Write(cursorAnswerFrame("Hi"))
			}, tt.body, false)

			err := forwardCursorProto(httptest.NewRecorder(), req)
			if err != nil {
				t.Fatalf("ForwardCursor: %v", err)
			}

			encodedModel, prompt := cursorDecodeRunBody(t, sentBody)
			if want := tt.wantModel + "|" + tt.wantModel; encodedModel != want {
				t.Errorf("run_request model fields = %q, want %q", encodedModel, want)
			}
			if prompt != tt.wantPrompt {
				t.Errorf("run_request prompt = %q, want %q", prompt, tt.wantPrompt)
			}
			if gotAuth != "Bearer "+cursorTestToken {
				t.Errorf("authorization = %q, want the bearer token", gotAuth)
			}
			if gotContentType != "application/connect+proto" {
				t.Errorf("content-type = %q, want application/connect+proto", gotContentType)
			}
			if !cursorTraceparentShape.MatchString(gotTraceparent) {
				t.Errorf("traceparent = %q, want the W3C shape 00-<32 hex>-<16 hex>-01", gotTraceparent)
			}
			if gotBackendTraceparent != gotTraceparent {
				t.Errorf("backend-traceparent = %q, want the traceparent value %q", gotBackendTraceparent, gotTraceparent)
			}
			if gotRequestID == "" || gotRequestID != gotOriginalRequestID {
				t.Errorf("x-original-request-id = %q, want the x-request-id value %q", gotOriginalRequestID, gotRequestID)
			}
		})
	}
}

func TestForwardCursorNonStream(t *testing.T) {
	req := cursorTestUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/connect+proto")
		_, _ = w.Write(cursorAnswerFrame("Hello there"))
	}, `{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"}]}`, false)

	rec := httptest.NewRecorder()
	if err := forwardCursorProto(rec, req); err != nil {
		t.Fatalf("ForwardCursor: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := rec.Body.String()
	for _, want := range []string{
		`"object":"chat.completion"`,
		`"model":"gpt-5.2"`,
		`"role":"assistant"`,
		`"content":"Hello there"`,
		`"finish_reason":"stop"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("response %s missing %s", got, want)
		}
	}
}

func TestForwardCursorMissingToken(t *testing.T) {
	req := cursorTestRequest(`{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"}]}`, false, nil)
	req.APIKey = ""
	req.ConnData = nil
	req.Client = failingCursorClient(t)

	rec := httptest.NewRecorder()
	err := forwardCursorProto(rec, req)
	if err == nil {
		t.Fatal("ForwardCursor succeeded without a token")
	}
	var upstreamErr *proxy.UpstreamError
	if !errors.As(err, &upstreamErr) {
		t.Fatalf("error = %T %v, want *proxy.UpstreamError", err, err)
	}
	if upstreamErr.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", upstreamErr.StatusCode)
	}
	body := string(upstreamErr.Body)
	if !strings.Contains(body, "access token") {
		t.Errorf("body = %s, want it to name the missing access token", body)
	}
}

// failingCursorClient fails the test if it is ever asked to reach a network:
// a request without a token must fail before any upstream call.
func failingCursorClient(t *testing.T) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("upstream was called: %s %s", r.Method, r.URL)
		return nil, errors.New("unexpected upstream call")
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestForwardCursorUpstreamFailure(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantStatus int
	}{
		{name: "unauthorized passes through", status: http.StatusUnauthorized, body: "bad token", wantStatus: http.StatusUnauthorized},
		{name: "forbidden passes through", status: http.StatusForbidden, body: "no scope", wantStatus: http.StatusForbidden},
		{name: "rate limit passes through", status: http.StatusTooManyRequests, body: "slow down", wantStatus: http.StatusTooManyRequests},
		{name: "upstream server error becomes a gateway error", status: http.StatusInternalServerError, body: "boom", wantStatus: http.StatusBadGateway},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := cursorTestUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				// The upstream body repeats the credential; the client must
				// never see it.
				_, _ = w.Write([]byte(tt.body + " token=" + cursorTestToken))
			}, `{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"}]}`, false)

			rec := httptest.NewRecorder()
			err := forwardCursorProto(rec, req)
			if err == nil {
				t.Fatal("ForwardCursor succeeded on an upstream failure")
			}
			var upstreamErr *proxy.UpstreamError
			if !errors.As(err, &upstreamErr) {
				t.Fatalf("error = %T %v, want *proxy.UpstreamError", err, err)
			}
			if upstreamErr.StatusCode != tt.wantStatus {
				t.Errorf("status = %d, want %d", upstreamErr.StatusCode, tt.wantStatus)
			}
			body := string(upstreamErr.Body)
			if !strings.Contains(body, tt.body) {
				t.Errorf("body = %s, want it to carry the upstream snippet %q", body, tt.body)
			}
			if strings.Contains(body, cursorTestToken) {
				t.Errorf("body = %s, leaks the access token", body)
			}
		})
	}
}

func TestForwardCursorStreamErrorFrameIsNotAHang(t *testing.T) {
	req := cursorTestUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/connect+proto")
		_, _ = w.Write(cursorTestErrorFrame("unauthenticated", "Error"))
	}, `{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"}]}`, false)

	rec := httptest.NewRecorder()
	err := forwardCursorProto(rec, req)
	if err == nil {
		t.Fatal("ForwardCursor succeeded on an upstream stream error")
	}
	var upstreamErr *proxy.UpstreamError
	if !errors.As(err, &upstreamErr) {
		t.Fatalf("error = %T %v, want *proxy.UpstreamError", err, err)
	}
	if upstreamErr.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", upstreamErr.StatusCode)
	}
	if body := string(upstreamErr.Body); !strings.Contains(body, "unauthenticated") {
		t.Errorf("body = %s, want it to carry the upstream reason", body)
	}
}

func TestForwardCursorEmptyAnswerIsAnError(t *testing.T) {
	req := cursorTestUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/connect+proto")
		_, _ = w.Write(cursorWrapFrame(cursorField(2, []byte("trailer"))))
	}, `{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"}]}`, false)

	if err := forwardCursorProto(httptest.NewRecorder(), req); err == nil {
		t.Fatal("ForwardCursor succeeded with no assistant text")
	}
}
