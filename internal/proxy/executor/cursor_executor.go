package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	json "encoding/json/v2"

	"nox9go/proxy/internal/proxy"
)

// forwardCursorProto answers an OpenAI Chat Completions request through Cursor's
// AgentService Run RPC, which speaks Connect/protobuf over HTTP/2.
//
// It is retired: the Run stream is bidirectional and waits for mid-stream
// replies, so a live turn never completed (45s deadline, then an outer cut at
// 150s). ForwardCursor now uses the documented REST Cloud Agents API in
// cursor_rest.go. This path is kept only until the REST replacement is proven
// live, then it and its helpers are deleted.
func forwardCursorProto(w http.ResponseWriter, req *Request) error {
	token := cursorAccessToken(req)
	if token == "" {
		return proxy.UpstreamFailure(http.StatusUnauthorized,
			"cursor: the connection has no access token — import a Cursor access token in the dashboard (Cursor → Import) and try again")
	}
	model, prompt, err := cursorParsePrompt(req.Body)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(reqCtx(req), cursorTurnTimeout)
	defer cancel()
	client := req.Client
	if client == nil {
		client = http.DefaultClient
	}
	turn, err := cursorPostTurn(ctx, client, req.Config, token, model, prompt)
	if err != nil {
		return cursorUpstreamError(err, token)
	}
	defer turn.close()
	if err := cursorCheckStatus(turn.resp); err != nil {
		return cursorUpstreamError(err, token)
	}
	if req.IsStream {
		return cursorStreamAnswer(w, req, turn, token, model)
	}
	text, err := turn.answer()
	if err != nil {
		return cursorUpstreamError(err, token)
	}
	completion := map[string]any{
		"id":      cursorResponseID(),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": text},
			"finish_reason": "stop",
		}},
	}
	encoded, err := json.Marshal(completion)
	if err != nil {
		return fmt.Errorf("cursor: marshal completion: %w", err)
	}
	return jsonResponse(ctx, w, bytes.NewReader(encoded), req.TranslateResp, req.ResponseBuf)
}

// cursorStreamAnswer relays the frames of one Run turn as OpenAI SSE. The SSE
// headers stay unwritten until the first delta arrives, so a turn that fails
// before it said anything still returns a real status the router can act on.
func cursorStreamAnswer(w http.ResponseWriter, req *Request, turn *cursorTurn, token, model string) error {
	em := &cursorStreamEmitter{req: req, w: w, model: model, id: cursorResponseID(), created: time.Now().Unix()}
	var reasoning strings.Builder
	for {
		frame, err := turn.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var timedOut *cursorTimeoutError
			if errors.As(err, &timedOut) {
				return em.fail(http.StatusGatewayTimeout, cursorRedact(timedOut.Error(), token), err)
			}
			status, message := proxy.ClassifyStreamAbort(err)
			return em.fail(status, cursorRedact(message, token), err)
		}
		if err := cursorStreamError(frame.payload); err != nil {
			return em.fail(http.StatusBadGateway, cursorRedact("cursor: "+err.Error(), token), err)
		}
		if frame.flags&cursorFlagTrailer != 0 {
			continue
		}
		text, thinking := cursorFrameDeltas(frame.payload)
		if text != "" {
			if err := em.delta(text); err != nil {
				return err
			}
		} else {
			// A turn that only produced reasoning still has an answer to show,
			// which is the same fallback the buffered path takes.
			reasoning.WriteString(thinking)
		}
		if cursorFrameTurnEnded(frame.payload) {
			break
		}
	}
	if !em.textSent && strings.TrimSpace(reasoning.String()) != "" {
		if err := em.delta(strings.TrimSpace(reasoning.String())); err != nil {
			return err
		}
	}
	if !em.textSent {
		// A turn that produced no text is a failure, not an empty answer: the
		// frames observed are the only evidence of what the upstream did
		// instead, so they travel with the error.
		cause := fmt.Errorf("cursor AgentService Run: status %d, no assistant text (%s)",
			turn.resp.StatusCode, cursorFrameSummary(turn.seen))
		return em.fail(http.StatusBadGateway, cursorRedact(cause.Error(), token), cause)
	}
	return em.finish()
}

// cursorStreamEmitter writes the shared OpenAI chunk shape: one role chunk, the
// content chunks, the terminal chunk, then [DONE].
type cursorStreamEmitter struct {
	req      *Request
	w        http.ResponseWriter
	flusher  http.Flusher
	id       string
	model    string
	created  int64
	roleSent bool
	textSent bool
	opened   bool
}

func (e *cursorStreamEmitter) open() {
	if e.opened {
		return
	}
	e.opened = true
	e.flusher = proxy.WriteSSEHeaders(e.w)
}

func (e *cursorStreamEmitter) write(chunk map[string]any) error {
	encoded, err := json.Marshal(chunk)
	if err != nil {
		return fmt.Errorf("cursor: marshal chunk: %w", err)
	}
	e.open()
	if _, err := fmt.Fprintf(e.w, "data: %s\n\n", encoded); err != nil {
		return err
	}
	if e.flusher != nil {
		e.flusher.Flush()
	}
	return nil
}

func (e *cursorStreamEmitter) delta(text string) error {
	delta := map[string]any{"content": text}
	if !e.roleSent {
		e.roleSent = true
		delta["role"] = "assistant"
	}
	if e.req.TTFT != nil && *e.req.TTFT == 0 && !e.req.StartTime.IsZero() {
		*e.req.TTFT = time.Since(e.req.StartTime).Milliseconds()
	}
	e.textSent = true
	return e.write(map[string]any{
		"id":      e.id,
		"object":  "chat.completion.chunk",
		"created": e.created,
		"model":   e.model,
		"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": nil}},
	})
}

// finish closes the stream with the terminal chunk and [DONE].
func (e *cursorStreamEmitter) finish() error {
	if err := e.write(map[string]any{
		"id":      e.id,
		"object":  "chat.completion.chunk",
		"created": e.created,
		"model":   e.model,
		"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
	}); err != nil {
		return err
	}
	e.open()
	if _, err := io.WriteString(e.w, "data: [DONE]\n\n"); err != nil {
		return err
	}
	if e.flusher != nil {
		e.flusher.Flush()
	}
	return nil
}

// fail reports an upstream failure after the stream opened: the client gets one
// OpenAI error frame and the terminator instead of a stream that never ends,
// and the cause is returned so the caller still records the failure.
func (e *cursorStreamEmitter) fail(status int, message string, cause error) error {
	if !e.opened {
		return &proxy.UpstreamError{StatusCode: status, Body: jsonErrorBody(message, "upstream_error", status)}
	}
	if _, err := e.w.Write(proxy.BuildStreamErrorBytes(status, message, proxy.SSEFormatOpenAI)); err == nil && e.flusher != nil {
		e.flusher.Flush()
	}
	return cause
}

// cursorUpstreamError turns an executor-level failure into the OpenAI-style
// error with the status the client should see. The credential is redacted first,
// and only a bounded snippet of the upstream body survives.
func cursorUpstreamError(err error, token string) error {
	var rejected *cursorKeyRejectedError
	if errors.As(err, &rejected) {
		return proxy.UpstreamFailure(http.StatusUnauthorized, cursorRedact(rejected.Error(), token))
	}
	var timedOut *cursorTimeoutError
	if errors.As(err, &timedOut) {
		return proxy.UpstreamFailure(http.StatusGatewayTimeout, cursorRedact(timedOut.Error(), token))
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return proxy.UpstreamFailure(http.StatusGatewayTimeout, cursorRedact(
			fmt.Sprintf("cursor: the turn did not answer within %s", cursorTurnTimeout), token))
	}
	var statusErr *cursorStatusError
	if errors.As(err, &statusErr) {
		status := statusErr.status
		// A 4xx is the client's to act on, so it passes through; an upstream
		// 5xx or a nonsense status is a gateway problem and becomes a 502.
		if status < http.StatusBadRequest || status >= http.StatusInternalServerError {
			status = http.StatusBadGateway
		}
		message := cursorRedact(statusErr.Error(), token)
		return &proxy.UpstreamError{StatusCode: status, Body: jsonErrorBody(message, "upstream_error", status)}
	}
	return proxy.UpstreamFailure(http.StatusBadGateway, cursorRedact("cursor: "+err.Error(), token))
}

// cursorParsePrompt reads the OpenAI body and folds the conversation into the
// single prompt the run_request carries, keeping the roles it was given.
func cursorParsePrompt(body []byte) (string, string, error) {
	var envelope struct {
		Model    string            `json:"model"`
		Messages []deepSeekMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return "", "", proxy.UpstreamFailure(http.StatusBadRequest, "cursor: parse request: "+err.Error())
	}
	prompt := deepSeekMessagesToPrompt(envelope.Messages, 0, false)
	if strings.TrimSpace(prompt) == "" {
		return "", "", proxy.UpstreamFailure(http.StatusBadRequest, "cursor: request carried no text content")
	}
	return cursorModel(envelope.Model), prompt, nil
}

// cursorModel strips the provider prefix a client may have typed ("cu/gpt-5.2")
// and falls back to the model Cursor serves when the request names none.
func cursorModel(model string) string {
	name := strings.TrimSpace(model)
	if _, after, ok := strings.Cut(name, "/"); ok {
		name = strings.TrimSpace(after)
	}
	if name == "" {
		return "default"
	}
	return name
}

// cursorAccessToken reads the Cursor OAuth token the connection carries.
func cursorAccessToken(req *Request) string {
	if token := strings.TrimSpace(req.APIKey); token != "" {
		return token
	}
	if req.ConnData == nil {
		return ""
	}
	for _, key := range []string{"accessToken", "apiKey"} {
		if token, ok := req.ConnData[key].(string); ok && strings.TrimSpace(token) != "" {
			return strings.TrimSpace(token)
		}
	}
	return ""
}

func cursorResponseID() string {
	return fmt.Sprintf("chatcmpl-cursor-%d", time.Now().UnixNano())
}
