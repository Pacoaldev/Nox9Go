package executor

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nox9go/proxy/internal/proxy"
)

// The Run RPC is bidirectional. These tests drive that half of the protocol:
// the upstream sends a request mid-stream and only generates once the client
// answers on the same stream, so a client that only reads hangs.

const cursorTestBody = `{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"}]}`

// cursorTestReadFrame reads one Connect frame from a live stream.
func cursorTestReadFrame(r io.Reader) ([]byte, error) {
	header := make([]byte, 5)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, err
	}
	frame := make([]byte, 5+int(binary.BigEndian.Uint32(header[1:])))
	copy(frame, header)
	if _, err := io.ReadFull(r, frame[5:]); err != nil {
		return nil, err
	}
	return frame, nil
}

// cursorTestAwaitReply reads one frame from the client's half of the stream. The
// bounded wait is the assertion: a client that never replies fails the test
// instead of hanging it, and closing the connection unblocks the read.
func cursorTestAwaitReply(t *testing.T, r io.Reader) ([]byte, bool) {
	t.Helper()
	type reply struct {
		frame []byte
		err   error
	}
	done := make(chan reply, 1)
	go func() {
		frame, err := cursorTestReadFrame(r)
		done <- reply{frame: frame, err: err}
	}()
	select {
	case result := <-done:
		if result.err != nil {
			t.Errorf("read the client's reply frame: %v", result.err)
			return nil, false
		}
		return result.frame, true
	case <-time.After(5 * time.Second):
		t.Error("the client never replied on the Run stream; the upstream stalls without it")
		return nil, false
	}
}

// cursorTestDuplexUpstream starts a fake AgentService that speaks HTTP/2. Only
// HTTP/2 carries both halves of a Connect stream at once, which is the transport
// the real Run endpoint uses.
func cursorTestDuplexUpstream(t *testing.T, handler http.HandlerFunc, stream bool) *Request {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	req := cursorTestRequest(cursorTestBody, stream, server.Client())
	req.Config.BaseURL = server.URL
	return req
}

// cursorTestExecContextFrame is the context handshake Cursor sends right after
// the run request: ExecServerMessage { id = 1, exec_id = 15,
// request_context_args = 10 } inside AgentServerMessage.exec_server_message.
func cursorTestExecContextFrame(messageID uint64, execID string) []byte {
	exec := bytes.Join([][]byte{
		cursorVarintField(1, messageID),
		cursorString(15, execID),
		cursorField(10, nil),
	}, nil)
	return cursorWrapFrame(cursorField(2, exec))
}

// cursorTestKVGetBlobFrame is the blob request Cursor sends for a referenced
// blob: KvServerMessage { id = 1, get_blob_args = 2, request_metadata = 4 }.
func cursorTestKVGetBlobFrame(messageID uint64, metadata string) []byte {
	kv := bytes.Join([][]byte{
		cursorVarintField(1, messageID),
		cursorField(2, cursorField(1, []byte("blob-id"))),
		cursorField(4, []byte(metadata)),
	}, nil)
	return cursorWrapFrame(cursorField(4, kv))
}

// cursorTestKVSetBlobFrame is the turn-save request Cursor sends when a turn
// ends: KvServerMessage { id = 1, set_blob_args = 3, request_metadata = 4 }.
func cursorTestKVSetBlobFrame(messageID uint64, metadata string) []byte {
	setBlob := bytes.Join([][]byte{
		cursorField(1, []byte("blob-id")),
		cursorField(2, []byte(`{"role":"assistant"}`)),
	}, nil)
	kv := bytes.Join([][]byte{
		cursorVarintField(1, messageID),
		cursorField(3, setBlob),
		cursorField(4, []byte(metadata)),
	}, nil)
	return cursorWrapFrame(cursorField(4, kv))
}

// cursorTestHeartbeatFrame is InteractionUpdate.heartbeat (field 13): the frame
// a stalled Cursor turn emits while it waits for the client.
func cursorTestHeartbeatFrame() []byte {
	return cursorWrapFrame(cursorField(1, cursorField(13, nil)))
}

// cursorTestTurnEndedFrame is InteractionUpdate.turn_ended (field 14), the
// server's end-of-turn signal on a stream that stays open afterwards.
func cursorTestTurnEndedFrame() []byte {
	return cursorWrapFrame(cursorField(1, cursorField(14, nil)))
}

// cursorTestField returns one decoded field or fails the test.
func cursorTestField(t *testing.T, payload []byte, num int) cursorFieldValue {
	t.Helper()
	for _, field := range cursorDecodeMessage(payload) {
		if field.num == num {
			return field
		}
	}
	t.Fatalf("field %d missing from %q", num, payload)
	return cursorFieldValue{}
}

func TestForwardCursorAnswersServerRequests(t *testing.T) {
	tests := []struct {
		name string
		// frame is the request the upstream sends mid-turn.
		frame []byte
		// message is the AgentClientMessage field that must carry the reply.
		message int
		stream  bool
		check   func(t *testing.T, message []byte)
	}{
		{
			name:    "exec context handshake",
			frame:   cursorTestExecContextFrame(11, "exec-7"),
			message: 2, // AgentClientMessage.exec_client_message
			check: func(t *testing.T, message []byte) {
				t.Helper()
				if got := cursorTestField(t, message, 1).varint; got != 11 {
					t.Errorf("exec client message id = %d, want 11", got)
				}
				if got := string(cursorTestField(t, message, 15).value); got != "exec-7" {
					t.Errorf("exec client message exec_id = %q, want exec-7", got)
				}
				// request_context_result = 10 { success = 1 { request_context = 1 } }
				result := cursorTestField(t, message, 10).value
				success := cursorTestField(t, result, 1).value
				cursorTestField(t, success, 1)
			},
		},
		{
			name:    "kv get blob",
			frame:   cursorTestKVGetBlobFrame(3, "meta-1"),
			message: 3, // AgentClientMessage.kv_client_message
			check: func(t *testing.T, message []byte) {
				t.Helper()
				if got := cursorTestField(t, message, 1).varint; got != 3 {
					t.Errorf("kv client message id = %d, want 3", got)
				}
				// get_blob_result = 2 { blob_data = 1 }
				cursorTestField(t, cursorTestField(t, message, 2).value, 1)
				if got := string(cursorTestField(t, message, 4).value); got != "meta-1" {
					t.Errorf("request metadata = %q, want it echoed back as meta-1", got)
				}
			},
		},
		{
			name:    "kv set blob ack",
			frame:   cursorTestKVSetBlobFrame(5, "meta-2"),
			message: 3,
			stream:  true,
			check: func(t *testing.T, message []byte) {
				t.Helper()
				if got := cursorTestField(t, message, 1).varint; got != 5 {
					t.Errorf("kv client message id = %d, want 5", got)
				}
				cursorTestField(t, message, 3) // set_blob_result
				if got := string(cursorTestField(t, message, 4).value); got != "meta-2" {
					t.Errorf("request metadata = %q, want it echoed back as meta-2", got)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			replies := make(chan []byte, 1)
			req := cursorTestDuplexUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("content-type", "application/connect+proto")
				flusher, _ := w.(http.Flusher)
				if _, err := cursorTestReadFrame(r.Body); err != nil {
					t.Errorf("read the run_request frame: %v", err)
					return
				}
				if _, err := w.Write(tt.frame); err != nil {
					t.Errorf("write the server request frame: %v", err)
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
				reply, ok := cursorTestAwaitReply(t, r.Body)
				if !ok {
					return
				}
				replies <- reply
				// Only now does the model answer: the upstream generates after
				// the handshake, which is why an unanswered request hangs.
				_, _ = w.Write(cursorAnswerFrame("Hel"))
				_, _ = w.Write(cursorTestTurnEndedFrame())
				if flusher != nil {
					flusher.Flush()
				}
			}, tt.stream)

			rec := httptest.NewRecorder()
			if err := forwardCursorProto(rec, req); err != nil {
				t.Fatalf("ForwardCursor: %v", err)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			body := rec.Body.String()
			if tt.stream {
				frames := cursorSSEFrames(t, body)
				if len(frames) != 3 {
					t.Fatalf("got %d SSE frames, want 3 (content, finish, [DONE]): %q", len(frames), frames)
				}
				if !strings.Contains(frames[0], `"content":"Hel"`) {
					t.Errorf("first frame %s missing the answer text", frames[0])
				}
				if frames[2] != "[DONE]" {
					t.Errorf("last frame = %q, want [DONE]", frames[2])
				}
			} else if !strings.Contains(body, `"content":"Hel"`) {
				t.Errorf("body %s missing the assistant answer", body)
			}

			select {
			case reply := <-replies:
				frames, err := cursorParseFrames(reply)
				if err != nil {
					t.Fatalf("parse the client reply: %v", err)
				}
				if len(frames) != 1 {
					t.Fatalf("client reply carried %d frames, want 1", len(frames))
				}
				cursorTestField(t, frames[0].payload, tt.message)
				tt.check(t, cursorTestField(t, frames[0].payload, tt.message).value)
			case <-time.After(5 * time.Second):
				t.Fatal("the handler never received a reply")
			}
		})
	}
}

func TestForwardCursorStopsAtTurnEnded(t *testing.T) {
	// The stream stays open after the answer, the way Cursor's does. A client
	// that waits for EOF waits for the total budget instead of answering.
	restore := cursorTurnTimeout
	cursorTurnTimeout = 2 * time.Second
	t.Cleanup(func() { cursorTurnTimeout = restore })

	for _, stream := range []bool{false, true} {
		req := cursorTestDuplexUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("content-type", "application/connect+proto")
			flusher, _ := w.(http.Flusher)
			_, _ = cursorTestReadFrame(r.Body)
			_, _ = w.Write(cursorAnswerFrame("Hel"))
			_, _ = w.Write(cursorTestTurnEndedFrame())
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
		}, stream)

		rec := httptest.NewRecorder()
		if err := forwardCursorProto(rec, req); err != nil {
			t.Fatalf("stream=%v: ForwardCursor did not stop at turn_ended: %v", stream, err)
		}
		if !strings.Contains(rec.Body.String(), `"content":"Hel"`) {
			t.Errorf("stream=%v: body %s missing the answer", stream, rec.Body.String())
		}
	}
}

func TestForwardCursorTurnTimesOut(t *testing.T) {
	restore := cursorTurnTimeout
	cursorTurnTimeout = 300 * time.Millisecond
	t.Cleanup(func() { cursorTurnTimeout = restore })

	for _, stream := range []bool{false, true} {
		req := cursorTestDuplexUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("content-type", "application/connect+proto")
			flusher, _ := w.(http.Flusher)
			_, _ = cursorTestReadFrame(r.Body)
			// A heartbeat and then nothing: the turn is alive but silent.
			_, _ = w.Write(cursorTestHeartbeatFrame())
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
		}, stream)

		err := forwardCursorProto(httptest.NewRecorder(), req)
		var upstreamErr *proxy.UpstreamError
		if !errors.As(err, &upstreamErr) {
			t.Fatalf("stream=%v: error = %T %v, want *proxy.UpstreamError", stream, err, err)
		}
		if upstreamErr.StatusCode != http.StatusGatewayTimeout {
			t.Errorf("stream=%v: status = %d, want 504", stream, upstreamErr.StatusCode)
		}
		body := string(upstreamErr.Body)
		for _, want := range []string{"no assistant answer within", "frame(s)"} {
			if !strings.Contains(body, want) {
				t.Errorf("stream=%v: body %s missing %q", stream, body, want)
			}
		}
	}
}

func TestForwardCursorNoTextNamesTheFrames(t *testing.T) {
	// A turn that ends without text is a failure the operator has to be able to
	// diagnose, so the frames that arrived travel with the error.
	for _, stream := range []bool{false, true} {
		req := cursorTestDuplexUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("content-type", "application/connect+proto")
			flusher, _ := w.(http.Flusher)
			_, _ = cursorTestReadFrame(r.Body)
			_, _ = w.Write(cursorTestHeartbeatFrame())
			_, _ = w.Write(cursorTestTurnEndedFrame())
			if flusher != nil {
				flusher.Flush()
			}
		}, stream)

		err := forwardCursorProto(httptest.NewRecorder(), req)
		var upstreamErr *proxy.UpstreamError
		if !errors.As(err, &upstreamErr) {
			t.Fatalf("stream=%v: error = %T %v, want *proxy.UpstreamError", stream, err, err)
		}
		body := string(upstreamErr.Body)
		for _, want := range []string{"no assistant text", "2 frame(s)", "flags="} {
			if !strings.Contains(body, want) {
				t.Errorf("stream=%v: body %s missing %q", stream, body, want)
			}
		}
	}
}

func TestForwardCursorRejectsOversizedFrame(t *testing.T) {
	req := cursorTestUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/connect+proto")
		header := make([]byte, 5)
		binary.BigEndian.PutUint32(header[1:], cursorFrameInflateLimit+1)
		_, _ = w.Write(header)
	}, cursorTestBody, false)

	err := forwardCursorProto(httptest.NewRecorder(), req)
	if err == nil {
		t.Fatal("ForwardCursor accepted a frame past the size cap")
	}
	var upstreamErr *proxy.UpstreamError
	if !errors.As(err, &upstreamErr) {
		t.Fatalf("error = %T %v, want *proxy.UpstreamError", err, err)
	}
	if body := string(upstreamErr.Body); !strings.Contains(body, "over the") {
		t.Errorf("body = %s, want it to name the frame size cap", body)
	}
}
