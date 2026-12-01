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

	"nox9go/proxy/internal/providers"
)

const (
	// cursorAgentRunURL is Cursor's AgentService Run RPC, on the agent host —
	// not the api2.cursor.sh base URL the provider entry carries. Upstream's
	// registry (open-sse/providers/registry/cursor.js) keeps these separate:
	// api2 serves the dashboard/usage RPCs, while Run lives on agent.api5 and
	// answers `unauthenticated` to a request aimed at api2. The privacy lane
	// (ghostMode false) uses agentn.api5 instead.
	cursorAgentRunURL = "https://agent.api5.cursor.sh/agent.v1.AgentService/Run"

	// cursorAgentRunPath is the Run RPC path, used when a connection overrides
	// the host (a test server, a proxy) through its configured base URL.
	cursorAgentRunPath = "/agent.v1.AgentService/Run"

	// cursorAPIBaseHost is the host the provider entry carries. It serves the
	// dashboard/usage RPCs only, so it is never a Run endpoint.
	cursorAPIBaseHost = "api2.cursor.sh"

	// cursorAgentResponseLimit bounds how much of one response is read, so a
	// server that never ends the body cannot grow the gateway's memory.
	cursorAgentResponseLimit = 8 << 20

	// cursorAgentErrorSnippet bounds the upstream error text echoed back.
	cursorAgentErrorSnippet = 512
)

// cursorTurnTimeout bounds one whole Run turn: the API-key exchange, the
// request, and every frame of the answer. Cursor's stream is bidirectional, so a
// server that stalls mid-handshake leaves the read blocked with no error at all;
// this budget turns that into a clear failure instead of a hang that an outer
// budget (the failing rows were cut at 45s and 150s) cancels with no reason.
var cursorTurnTimeout = 40 * time.Second

// cursorTimeoutError reports a turn that outlived cursorTurnTimeout. It carries
// the frames that did arrive, because a timed-out turn with no text is exactly
// where the protocol evidence matters.
type cursorTimeoutError struct {
	frames string
}

func (e *cursorTimeoutError) Error() string {
	return fmt.Sprintf("cursor AgentService Run: no assistant answer within %s (%s)", cursorTurnTimeout, e.frames)
}

// Unwrap lets errors.Is classify the timeout as a context deadline too.
func (e *cursorTimeoutError) Unwrap() error { return context.DeadlineExceeded }

// cursorTurn is one live AgentService Run stream. Cursor's Run RPC is
// bidirectional: the server sends requests on the same stream (the exec context
// handshake and the KV blob channel) and generates only after the client
// answers. The request body therefore stays open for the whole turn, and replies
// are written from the read loop, so no writer goroutine outlives the request.
type cursorTurn struct {
	ctx     context.Context
	resp    *http.Response
	replies *io.PipeWriter
	frames  *cursorFrameReader
	stop    func() bool
	read    int
	seen    []cursorFrame
}

// cursorStatusError carries an upstream HTTP status and a bounded snippet of
// the body it answered with. The caller decides the status the client sees, so
// the mapping lives with the client-facing error, not here.
type cursorStatusError struct {
	status int
	detail string
}

func (e *cursorStatusError) Error() string {
	if e.detail == "" {
		return fmt.Sprintf("cursor AgentService Run: upstream status %d", e.status)
	}
	return fmt.Sprintf("cursor AgentService Run: upstream status %d: %s", e.status, e.detail)
}

// cursorEndpoint picks the Run URL for a connection. The provider entry's base
// URL is api2, which does not serve Run, so only an override that names another
// host (a test server, a proxy, a self-hosted relay) is honoured.
func cursorEndpoint(cfg *providers.ProviderConfig) string {
	if cfg != nil {
		base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
		if base != "" && !strings.Contains(base, cursorAPIBaseHost) {
			return base + cursorAgentRunPath
		}
	}
	return cursorAgentRunURL
}

// cursorOpenTurn starts one AgentService Run turn on a stream that stays open
// for the whole turn. The request body is a pipe: the run_request frame is
// already buffered, so the transport never waits on it, and every later frame is
// a reply to a server request.
func cursorOpenTurn(ctx context.Context, client *http.Client, endpoint, accessToken, model, prompt string) (*cursorTurn, error) {
	if strings.TrimSpace(accessToken) == "" {
		return nil, errors.New("cursor: access token is required")
	}
	if model == "" {
		model = "default"
	}
	headers, err := cursorHeaders(accessToken)
	if err != nil {
		return nil, err
	}
	replies, replyWriter := io.Pipe()
	var body io.Reader = bytes.NewReader(cursorRunRequest(model, prompt))
	if cursorDuplexEndpoint(endpoint) {
		// The reply half of the stream stays open, so the server can ask for
		// the context handshake or a blob mid-turn.
		body = io.MultiReader(body, replies)
	} else {
		// A plain-HTTP endpoint cannot carry both halves at once, so the turn
		// sends its run_request and ends the body. A server request that needs
		// an answer fails loudly instead of stalling the read.
		_ = replyWriter.Close()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		_ = replyWriter.CloseWithError(err)
		return nil, fmt.Errorf("cursor AgentService Run: %w", err)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		_ = replyWriter.CloseWithError(err)
		return nil, fmt.Errorf("cursor AgentService Run: %w", err)
	}
	turn := &cursorTurn{ctx: ctx, resp: resp, replies: replyWriter, frames: newCursorFrameReader(resp.Body)}
	// A turn that expires while a reply is half written would otherwise block the
	// read loop on the pipe forever; the deadline closes the write side.
	turn.stop = context.AfterFunc(ctx, func() {
		_ = replyWriter.CloseWithError(ctx.Err())
	})
	return turn, nil
}

// cursorDuplexEndpoint reports whether a Run endpoint can carry both halves of
// the Connect stream at once. The RPC is bidirectional and Cursor serves it over
// HTTP/2; a plain-HTTP base URL (a local fake, a test server) has no full duplex,
// so there the request body ends with the run_request frame.
func cursorDuplexEndpoint(endpoint string) bool {
	return strings.HasPrefix(strings.ToLower(endpoint), "https://")
}

// next returns the next frame of the turn, answering the server's requests as
// they arrive: Cursor stalls until the client replies on the same stream, and a
// turn that never replies reads as a hang.
func (turn *cursorTurn) next() (cursorFrame, error) {
	frame, err := turn.frames.next()
	if err != nil {
		return frame, turn.mapError(err)
	}
	turn.read += len(frame.payload)
	if turn.read > cursorAgentResponseLimit {
		return frame, fmt.Errorf("cursor AgentService Run: response exceeds %d bytes", cursorAgentResponseLimit)
	}
	if len(turn.seen) < cursorFrameSummaryLimit {
		turn.seen = append(turn.seen, frame)
	}
	if frame.flags&cursorFlagTrailer == 0 {
		if reply := cursorServerReply(frame.payload); reply != nil {
			if _, err := turn.replies.Write(reply); err != nil {
				return frame, fmt.Errorf("cursor AgentService Run: reply to a server request frame: %w", err)
			}
		}
	}
	return frame, nil
}

// mapError turns a read failure into the reason the caller reports. A context
// deadline is this turn's total budget, and it names the budget and the frames
// that did arrive.
func (turn *cursorTurn) mapError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(turn.ctx.Err(), context.DeadlineExceeded) {
		return &cursorTimeoutError{frames: cursorFrameSummary(turn.seen)}
	}
	return err
}

// close releases the turn: the request body ends, so the transport stops writing
// and every goroutine it started returns, then the response is closed.
func (turn *cursorTurn) close() {
	if turn.stop != nil {
		turn.stop()
	}
	_ = turn.replies.Close()
	_ = turn.resp.Body.Close()
}

// cursorCheckStatus reports a non-2xx answer as a cursorStatusError carrying a
// bounded snippet. The caller owns the body and closes it.
func cursorCheckStatus(resp *http.Response) error {
	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, cursorAgentResponseLimit))
	return &cursorStatusError{status: resp.StatusCode, detail: cursorErrorSnippet(body)}
}

// answer drains one turn and returns the assistant text. When the turn carries
// no text it fails with the frames that arrived, so an empty turn is evidence
// instead of a silent blank answer.
func (turn *cursorTurn) answer() (string, error) {
	var text, reasoning strings.Builder
	for {
		frame, err := turn.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		if err := cursorStreamError(frame.payload); err != nil {
			return "", err
		}
		if frame.flags&cursorFlagTrailer != 0 {
			continue
		}
		delta, thinking := cursorFrameDeltas(frame.payload)
		text.WriteString(delta)
		reasoning.WriteString(thinking)
		if cursorFrameTurnEnded(frame.payload) {
			break
		}
	}
	if answer := strings.TrimSpace(text.String()); answer != "" {
		return answer, nil
	}
	if answer := strings.TrimSpace(reasoning.String()); answer != "" {
		return answer, nil
	}
	return "", fmt.Errorf("status %d, no assistant text (%s)", turn.resp.StatusCode, cursorFrameSummary(turn.seen))
}

// cursorRunOnce sends one text turn to Cursor's AgentService and returns the
// assistant text. It is the slice-0 spike of the cursor executor: no tools, no
// conversation history, no streaming — one request, one decoded answer.
func cursorRunOnce(ctx context.Context, accessToken, model, prompt string) (string, error) {
	turn, err := cursorOpenTurn(ctx, http.DefaultClient, cursorAgentRunURL, accessToken, model, prompt)
	if err != nil {
		return "", err
	}
	defer turn.close()
	if err := cursorCheckStatus(turn.resp); err != nil {
		return "", err
	}
	return turn.answer()
}

// cursorErrorSnippet trims an upstream error body to a short single-line
// message for the caller.
func cursorErrorSnippet(body []byte) string {
	text := strings.TrimSpace(string(body))
	if len(text) > cursorAgentErrorSnippet {
		text = text[:cursorAgentErrorSnippet]
	}
	return text
}

// cursorRedact removes the credential from text that reaches a client. Both
// spellings the connection may carry are replaced: the stored value and the
// "<label>::" form cursorCleanToken strips.
func cursorRedact(text, token string) string {
	for _, secret := range []string{token, cursorCleanToken(token)} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	return text
}
