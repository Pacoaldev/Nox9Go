package executor

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	json "encoding/json/v2"

	"nox9go/proxy/internal/proxy"
)

// cursorRESTBase is the documented Cloud Agents API host. It is not the host the
// reverse-engineered IDE protocol used (api2.cursor.sh / agent.api5.cursor.sh):
// the public API answers on api.cursor.com and rejects a bad key with
// 401 {"code":"error","message":"Invalid Service Token"}.
const cursorRESTDefaultBase = "https://api.cursor.com"

// cursorRESTBase is a variable so tests can point the executor at a fake
// upstream; production always uses the documented host.
var cursorRESTBase = cursorRESTDefaultBase

// cursorRESTTurnTimeout bounds one whole turn. Creating a cloud agent and
// letting it produce its first tokens is slower than a plain completion: the
// reverse-engineered path was cut off at 45s by the outer client before it ever
// answered, and the run has to be created, started and streamed here, so the
// budget is set well above that instead of inheriting it.
const cursorRESTTurnTimeout = 150 * time.Second

// The caps keep a hostile or broken upstream from growing the turn without
// bound (§8.G): one event, and the whole turn.
const (
	cursorRESTMaxEventBytes = 1 << 20  // 1 MiB per SSE event
	cursorRESTMaxTurnBytes  = 32 << 20 // 32 MiB per turn
)

// ForwardCursor answers an OpenAI Chat Completions request through Cursor's
// documented Cloud Agents REST API: one request creates an agent and its first
// run, and the run's SSE stream is relayed back as the OpenAI shapes the router
// already understands.
//
// It replaces the hand-built Connect/protobuf AgentService path, which never
// completed a live turn: that protocol is bidirectional and the server waits
// for mid-stream replies the executor could not supply.
func ForwardCursor(w http.ResponseWriter, req *Request) error {
	token := cursorAccessToken(req)
	if token == "" {
		return proxy.UpstreamFailure(http.StatusUnauthorized,
			"cursor: the connection carries no API key — add a Cursor API key (cursor.com/dashboard/api) in the dashboard and try again")
	}
	model, prompt, err := cursorParsePrompt(req.Body)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(reqCtx(req), cursorRESTTurnTimeout)
	defer cancel()
	client := req.Client
	if client == nil {
		client = http.DefaultClient
	}

	agentID, runID, err := cursorRESTCreate(ctx, client, token, model, prompt)
	if err != nil {
		return cursorRESTError(err, token)
	}
	if req.IsStream {
		return cursorRESTStreamAnswer(ctx, client, w, req, agentID, runID, token, model)
	}
	text, err := cursorRESTCollect(ctx, client, agentID, runID, token)
	if err != nil {
		return cursorRESTError(err, token)
	}
	return cursorRESTComplete(ctx, w, req, model, text)
}

// cursorRESTCreate opens an agent with no repository and no environment, which
// the API allows, and returns the ids that address its first run.
func cursorRESTCreate(ctx context.Context, client *http.Client, token, model, prompt string) (string, string, error) {
	body := map[string]any{"prompt": map[string]any{"text": prompt}}
	// "default" is not a model id the API knows: omitting the field is what
	// asks the account default to resolve, in that order of user, team, system.
	if model != "" && model != "default" {
		body["model"] = map[string]any{"id": model}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return "", "", fmt.Errorf("cursor: marshal create: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cursorRESTBase+"/v1/agents", bytes.NewReader(encoded))
	if err != nil {
		return "", "", fmt.Errorf("cursor: build create: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("cursor: create agent: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, cursorRESTMaxEventBytes))
	if err != nil {
		return "", "", fmt.Errorf("cursor: read create: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", "", &cursorRESTRejectedError{
			detail:  "cursor: the API key was rejected (" + cursorRESTMessage(raw) + ")",
			status:  resp.StatusCode,
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", &cursorRESTStatusError{
			status:  resp.StatusCode,
			detail:  "cursor: create agent: " + cursorRESTMessage(raw),
		}
	}

	var created struct {
		Agent struct {
			ID          string `json:"id"`
			LatestRunID string `json:"latestRunId"`
		} `json:"agent"`
		Run struct {
			ID string `json:"id"`
		} `json:"run"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		return "", "", fmt.Errorf("cursor: parse create: %w", err)
	}
	agentID := strings.TrimSpace(created.Agent.ID)
	runID := strings.TrimSpace(created.Run.ID)
	if runID == "" {
		runID = strings.TrimSpace(created.Agent.LatestRunID)
	}
	if agentID == "" || runID == "" {
		return "", "", fmt.Errorf("cursor: create agent returned no run to follow (%s)", cursorRESTMessage(raw))
	}
	return agentID, runID, nil
}

// cursorRESTStreamAnswer relays the run's SSE events as OpenAI SSE. The stream
// headers stay unwritten until the first delta arrives, so a turn that fails
// before it said anything still returns a real status the router can act on.
func cursorRESTStreamAnswer(ctx context.Context, client *http.Client, w http.ResponseWriter, req *Request, agentID, runID, token, model string) error {
	em := &cursorStreamEmitter{req: req, w: w, model: model, id: cursorResponseID(), created: time.Now().Unix()}
	events, err := cursorRESTEvents(ctx, client, agentID, runID, token)
	if err != nil {
		if errors.Is(err, errCursorStreamExpired) {
			text, pollErr := cursorRESTFinal(ctx, client, agentID, runID, token)
			if pollErr != nil {
				return cursorRESTError(pollErr, token)
			}
			if strings.TrimSpace(text) == "" {
				cause := fmt.Errorf("cursor: the run finished without assistant text")
				return em.fail(http.StatusBadGateway, cursorRedact(cause.Error(), token), cause)
			}
			if err := em.delta(text); err != nil {
				return err
			}
			return em.finish()
		}
		var rejected *cursorRESTRejectedError
		if errors.As(err, &rejected) {
			return em.fail(http.StatusUnauthorized, cursorRedact(rejected.Error(), token), err)
		}
		var statusErr *cursorRESTStatusError
		if errors.As(err, &statusErr) {
			return em.fail(upstreamStatus(statusErr.status), cursorRedact(statusErr.Error(), token), err)
		}
		return em.fail(http.StatusBadGateway, cursorRedact("cursor: "+err.Error(), token), err)
	}
	defer events.close()

	var seen []string
	for {
		event, err := events.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				return em.fail(http.StatusGatewayTimeout, cursorRedact(cursorRESTTimeoutMessage(), token), err)
			}
			status, message := proxy.ClassifyStreamAbort(err)
			return em.fail(status, cursorRedact(message, token), err)
		}
		seen = append(seen, event.name)
		switch event.name {
		case "assistant":
			if text := event.text(); text != "" {
				if err := em.delta(text); err != nil {
					return err
				}
			}
		case "error":
			cause := fmt.Errorf("cursor: upstream error %s: %s", event.code(), event.message())
			return em.fail(http.StatusBadGateway, cursorRedact(cause.Error(), token), cause)
		case "result", "done":
			// Terminal. A result may be the only place the answer appears, so
			// it still counts as content when no delta was streamed.
			if !em.textSent {
				if text := event.text(); strings.TrimSpace(text) != "" {
					if err := em.delta(text); err != nil {
						return err
					}
				}
			}
			if event.name == "done" {
				return cursorRESTFinish(em, token, seen)
			}
		case "status", "thinking", "heartbeat":
			// Heartbeats keep the connection alive and reasoning is not answer
			// content; both are deliberately not forwarded.
		}
	}
	return cursorRESTFinish(em, token, seen)
}

// cursorRESTFinish closes a stream that produced text and fails one that did
// not: an empty turn is an error, and the event names are the evidence of what
// the upstream did instead.
func cursorRESTFinish(em *cursorStreamEmitter, token string, seen []string) error {
	if !em.textSent {
		cause := fmt.Errorf("cursor: the run ended without assistant text (events: %s)", cursorRESTSeen(seen))
		return em.fail(http.StatusBadGateway, cursorRedact(cause.Error(), token), cause)
	}
	return em.finish()
}

// cursorRESTCollect consumes the run without streaming and returns the whole
// answer for the buffered completion path.
func cursorRESTCollect(ctx context.Context, client *http.Client, agentID, runID, token string) (string, error) {
	events, err := cursorRESTEvents(ctx, client, agentID, runID, token)
	if err != nil {
		if errors.Is(err, errCursorStreamExpired) {
			return cursorRESTFinal(ctx, client, agentID, runID, token)
		}
		return "", err
	}
	defer events.close()

	var answer strings.Builder
	var result string
	var seen []string
	for {
		event, err := events.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		seen = append(seen, event.name)
		switch event.name {
		case "assistant":
			answer.WriteString(event.text())
		case "error":
			return "", fmt.Errorf("cursor: upstream error %s: %s", event.code(), event.message())
		case "result":
			result = event.text()
			if answer.Len() == 0 && strings.TrimSpace(result) != "" {
				answer.WriteString(result)
			}
		case "done":
			if strings.TrimSpace(answer.String()) == "" {
				return "", fmt.Errorf("cursor: the run ended without assistant text (events: %s)", cursorRESTSeen(seen))
			}
			return answer.String(), nil
		}
	}
	if strings.TrimSpace(answer.String()) == "" {
		return "", fmt.Errorf("cursor: the run ended without assistant text (events: %s)", cursorRESTSeen(seen))
	}
	return answer.String(), nil
}

// cursorRESTComplete writes the buffered OpenAI completion, the same shape the
// protobuf path produced.
func cursorRESTComplete(ctx context.Context, w http.ResponseWriter, req *Request, model, text string) error {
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

// errCursorStreamExpired reports the 410 the API sends once a run's stream has
// aged out; the answer is still readable from the run itself.
var errCursorStreamExpired = errors.New("cursor: stream expired")

// cursorRESTRejectedError marks a credential the API refused. It is distinct
// from a status error so the router can answer 401 instead of a generic 502.
type cursorRESTRejectedError struct {
	detail string
	status int
}

func (e *cursorRESTRejectedError) Error() string { return e.detail }

// cursorRESTStatusError is any other non-2xx answer from the API.
type cursorRESTStatusError struct {
	status int
	detail string
}

func (e *cursorRESTStatusError) Error() string { return e.detail }

// cursorRESTEvents opens the run's SSE stream. The caller closes it.
func cursorRESTEvents(ctx context.Context, client *http.Client, agentID, runID, token string) (*cursorRESTStream, error) {
	endpoint := fmt.Sprintf("%s/v1/agents/%s/runs/%s/stream",
		cursorRESTBase, url.PathEscape(agentID), url.PathEscape(runID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("cursor: build stream: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-store")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cursor: open stream: %w", err)
	}
	if resp.StatusCode == http.StatusGone {
		resp.Body.Close()
		return nil, errCursorStreamExpired
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		return nil, &cursorRESTRejectedError{
			detail:  "cursor: the API key was rejected (" + cursorRESTMessage(raw) + ")",
			status:  resp.StatusCode,
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		return nil, &cursorRESTStatusError{
			status:  resp.StatusCode,
			detail:  "cursor: open stream: " + cursorRESTMessage(raw),
		}
	}
	return &cursorRESTStream{resp: resp, reader: bufio.NewReaderSize(resp.Body, 64<<10)}, nil
}

// cursorRESTFinal reads a run whose stream is gone.
func cursorRESTFinal(ctx context.Context, client *http.Client, agentID, runID, token string) (string, error) {
	endpoint := fmt.Sprintf("%s/v1/agents/%s/runs/%s",
		cursorRESTBase, url.PathEscape(agentID), url.PathEscape(runID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("cursor: build run: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("cursor: read run: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, cursorRESTMaxEventBytes))
	if err != nil {
		return "", fmt.Errorf("cursor: read run: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &cursorRESTStatusError{
			status:  resp.StatusCode,
			detail:  "cursor: read run: " + cursorRESTMessage(raw),
		}
	}
	var run struct {
		Text   string `json:"text"`
		Result struct {
			Text string `json:"text"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &run); err != nil {
		return "", fmt.Errorf("cursor: parse run: %w", err)
	}
	if text := strings.TrimSpace(run.Text); text != "" {
		return run.Text, nil
	}
	return run.Result.Text, nil
}

// cursorRESTStream is one open SSE stream: named events, framed by blank lines.
type cursorRESTStream struct {
	resp   *http.Response
	reader *bufio.Reader
	total  int
}

func (s *cursorRESTStream) close() {
	if s.resp != nil && s.resp.Body != nil {
		s.resp.Body.Close()
	}
}

type cursorRESTEvent struct {
	name string
	data []byte
}

// next reads one framed event, honouring the per-event and per-turn caps.
func (s *cursorRESTStream) next() (cursorRESTEvent, error) {
	var event cursorRESTEvent
	var data strings.Builder
	for {
		line, err := s.reader.ReadString('\n')
		if err != nil && line == "" {
			if errors.Is(err, io.EOF) && (event.name != "" || data.Len() > 0) {
				event.data = []byte(data.String())
				return event, nil
			}
			return event, err
		}
		s.total += len(line)
		if s.total > cursorRESTMaxTurnBytes {
			return event, fmt.Errorf("cursor: the run exceeded %d bytes", cursorRESTMaxTurnBytes)
		}
		trimmed := strings.TrimRight(line, "\r\n")
		switch {
		case trimmed == "":
			if event.name == "" && data.Len() == 0 {
				continue // keep-alive blank line
			}
			event.data = []byte(data.String())
			if event.name == "" {
				event.name = cursorRESTEventName(event.data)
			}
			return event, nil
		case strings.HasPrefix(trimmed, ":"):
			continue // SSE comment
		case strings.HasPrefix(trimmed, "event:"):
			event.name = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
		case strings.HasPrefix(trimmed, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(trimmed, "data:")), " "))
			if data.Len() > cursorRESTMaxEventBytes {
				return event, fmt.Errorf("cursor: one event exceeded %d bytes", cursorRESTMaxEventBytes)
			}
		}
	}
}

// cursorRESTEventName falls back to the JSON discriminator when the stream
// carries the type inside the payload instead of an "event:" line.
func cursorRESTEventName(data []byte) string {
	var probe struct {
		Type  string `json:"type"`
		Event string `json:"event"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return ""
	}
	if probe.Type != "" {
		return probe.Type
	}
	return probe.Event
}

func (e cursorRESTEvent) payload() struct {
	Text    string `json:"text"`
	Code    string `json:"code"`
	Message string `json:"message"`
} {
	var out struct {
		Text    string `json:"text"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(e.data, &out)
	return out
}

func (e cursorRESTEvent) text() string    { return e.payload().Text }
func (e cursorRESTEvent) code() string    { return e.payload().Code }
func (e cursorRESTEvent) message() string { return e.payload().Message }

// cursorRESTMessage extracts the upstream error text without trusting its shape.
func cursorRESTMessage(raw []byte) string {
	var envelope struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err == nil {
		for _, candidate := range []string{envelope.Message, envelope.Error.Message} {
			if strings.TrimSpace(candidate) != "" {
				return candidate
			}
		}
		for _, candidate := range []string{envelope.Code, envelope.Error.Code} {
			if strings.TrimSpace(candidate) != "" {
				return candidate
			}
		}
	}
	text := strings.TrimSpace(string(raw))
	if len(text) > 200 {
		text = text[:200] + "…"
	}
	if text == "" {
		return "empty body"
	}
	return text
}

// cursorRESTSeen renders the event names of a text-less turn, capped so the
// message stays readable.
func cursorRESTSeen(seen []string) string {
	if len(seen) == 0 {
		return "none"
	}
	if len(seen) > 8 {
		seen = append(seen[:8:8], "…")
	}
	return strings.Join(seen, ", ")
}

func cursorRESTTimeoutMessage() string {
	return fmt.Sprintf("cursor: the run did not answer within %s", cursorRESTTurnTimeout)
}

// upstreamStatus keeps a 4xx the client can act on and turns anything else into
// a gateway error, the same policy as the previous path.
func upstreamStatus(status int) int {
	if status < http.StatusBadRequest || status >= http.StatusInternalServerError {
		return http.StatusBadGateway
	}
	return status
}

// cursorRESTError maps a failure before the stream opened onto the OpenAI error
// the client sees, redacting the credential first.
func cursorRESTError(err error, token string) error {
	var rejected *cursorRESTRejectedError
	if errors.As(err, &rejected) {
		return proxy.UpstreamFailure(http.StatusUnauthorized, cursorRedact(rejected.Error(), token))
	}
	var statusErr *cursorRESTStatusError
	if errors.As(err, &statusErr) {
		status := upstreamStatus(statusErr.status)
		return &proxy.UpstreamError{StatusCode: status, Body: jsonErrorBody(cursorRedact(statusErr.Error(), token), "upstream_error", status)}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return proxy.UpstreamFailure(http.StatusGatewayTimeout, cursorRedact(cursorRESTTimeoutMessage(), token))
	}
	return proxy.UpstreamFailure(http.StatusBadGateway, cursorRedact("cursor: "+err.Error(), token))
}
