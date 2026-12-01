package executor

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"strings"
	"testing"
)

// cursorTestFrame wraps payload in a Connect frame with the given flags, the
// same layout the server sends: flag byte + big-endian uint32 length + payload.
func cursorTestFrame(flags byte, payload []byte) []byte {
	frame := make([]byte, 5+len(payload))
	frame[0] = flags
	frame[1] = byte(len(payload) >> 24)
	frame[2] = byte(len(payload) >> 16)
	frame[3] = byte(len(payload) >> 8)
	frame[4] = byte(len(payload))
	copy(frame[5:], payload)
	return frame
}

func cursorTestGzip(t *testing.T, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(payload); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestCursorFrameRoundTrip(t *testing.T) {
	tests := []struct {
		name    string
		payload []byte
	}{
		{name: "short payload", payload: []byte("hello")},
		{name: "empty payload", payload: nil},
		{name: "payload larger than one varint length byte", payload: bytes.Repeat([]byte{0x42}, 300)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frames, err := cursorParseFrames(cursorWrapFrame(tt.payload))
			if err != nil {
				t.Fatalf("cursorParseFrames: %v", err)
			}
			if len(frames) != 1 {
				t.Fatalf("frame count = %d, want 1", len(frames))
			}
			if frames[0].flags != 0 {
				t.Errorf("flags = %#x, want 0", frames[0].flags)
			}
			if !bytes.Equal(frames[0].payload, tt.payload) {
				t.Fatalf("payload = %q, want %q", frames[0].payload, tt.payload)
			}
		})
	}
}

func TestCursorParseFramesMultiple(t *testing.T) {
	first := []byte("one")
	second := []byte("second frame")
	body := append(cursorTestFrame(0, first), cursorTestFrame(0, second)...)

	frames, err := cursorParseFrames(body)
	if err != nil {
		t.Fatalf("cursorParseFrames: %v", err)
	}
	if len(frames) != 2 {
		t.Fatalf("frame count = %d, want 2", len(frames))
	}
	if !bytes.Equal(frames[0].payload, first) || !bytes.Equal(frames[1].payload, second) {
		t.Fatalf("payloads = %q/%q, want %q/%q", frames[0].payload, frames[1].payload, first, second)
	}
}

func TestCursorParseFramesGzip(t *testing.T) {
	payload := []byte("compressed frame body")
	frames, err := cursorParseFrames(cursorTestFrame(cursorFlagGzip, cursorTestGzip(t, payload)))
	if err != nil {
		t.Fatalf("cursorParseFrames: %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frame count = %d, want 1", len(frames))
	}
	if !bytes.Equal(frames[0].payload, payload) {
		t.Fatalf("payload = %q, want %q", frames[0].payload, payload)
	}
}

func TestCursorParseFramesErrors(t *testing.T) {
	tests := []struct {
		name string
		body []byte
	}{
		{
			name: "gzip flag without gzip content",
			body: cursorTestFrame(cursorFlagGzip, []byte("not gzip at all")),
		},
		{
			name: "truncated header",
			body: []byte{0x00, 0x00, 0x00},
		},
		{
			name: "length past end of body",
			body: []byte{0x00, 0x00, 0x00, 0x10, 0x00, 'a', 'b'},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frames, err := cursorParseFrames(tt.body)
			if err == nil {
				t.Fatalf("cursorParseFrames returned %d frames, want error", len(frames))
			}
		})
	}
}

func TestCursorRunRequestEncodesPromptAndModel(t *testing.T) {
	const (
		model  = "gpt-5"
		prompt = "say hi in one short sentence"
	)
	frames, err := cursorParseFrames(cursorRunRequest(model, prompt))
	if err != nil {
		t.Fatalf("cursorParseFrames: %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frame count = %d, want 1", len(frames))
	}
	if frames[0].flags != 0 {
		t.Errorf("flags = %#x, want 0", frames[0].flags)
	}

	// agent.v1.AgentClientMessage.run_request = field 1.
	client := cursorDecodeMessage(frames[0].payload)
	if len(client) != 1 || client[0].num != 1 {
		t.Fatalf("AgentClientMessage fields = %+v, want a single run_request (field 1)", client)
	}
	runRequest := cursorDecodeMessage(client[0].value)

	// RunRequest: 1 = empty ConversationStateStructure, 2 = conversation action,
	// 3 = model details, 9 = requested model.
	if len(runRequest) != 4 {
		t.Fatalf("RunRequest field count = %d, want 4", len(runRequest))
	}
	if runRequest[0].num != 1 || len(runRequest[0].value) != 0 {
		t.Errorf("field 1 = %+v, want an empty ConversationStateStructure", runRequest[0])
	}
	if runRequest[1].num != 2 || runRequest[2].num != 3 || runRequest[3].num != 9 {
		t.Fatalf("RunRequest field order = %d,%d,%d, want 2,3,9", runRequest[1].num, runRequest[2].num, runRequest[3].num)
	}

	// ConversationAction.user_action = field 1; UserMessageAction.user_message = field 1.
	action := cursorDecodeMessage(runRequest[1].value)
	if len(action) != 1 || action[0].num != 1 {
		t.Fatalf("ConversationAction fields = %+v, want a single user_action", action)
	}
	userAction := cursorDecodeMessage(action[0].value)
	if len(userAction) != 1 || userAction[0].num != 1 {
		t.Fatalf("UserMessageAction fields = %+v, want a single user_message", userAction)
	}
	userMessage := cursorDecodeMessage(userAction[0].value)
	if len(userMessage) < 3 {
		t.Fatalf("UserMessage fields = %d, want at least 3", len(userMessage))
	}
	// UserMessage: 1 = text, 2 = message uuid, 3 = empty selected_context, 4 = mode.
	if userMessage[0].num != 1 || string(userMessage[0].value) != prompt {
		t.Errorf("user message text = %q, want %q", userMessage[0].value, prompt)
	}
	if userMessage[1].num != 2 || len(userMessage[1].value) != 36 {
		t.Errorf("user message id = %q, want a 36-byte uuid", userMessage[1].value)
	}
	last := userMessage[len(userMessage)-1]
	if last.num != 4 || last.varint != 1 {
		t.Errorf("last UserMessage field = %+v, want mode (4) = 1", last)
	}

	// ModelDetails: 1, 3 and 4 all carry the model name; RequestedModel: 1 = model.
	details := cursorDecodeMessage(runRequest[2].value)
	if len(details) != 3 {
		t.Fatalf("ModelDetails field count = %d, want 3", len(details))
	}
	for _, field := range details {
		if string(field.value) != model {
			t.Errorf("ModelDetails field %d = %q, want %q", field.num, field.value, model)
		}
	}
	requested := cursorDecodeMessage(runRequest[3].value)
	if len(requested) != 2 || requested[0].num != 1 || string(requested[0].value) != model {
		t.Fatalf("RequestedModel fields = %+v, want field 1 = %q", requested, model)
	}
	if requested[1].num != 7 || requested[1].varint != 1 {
		t.Errorf("RequestedModel field 7 = %+v, want varint 1", requested[1])
	}
}

func TestCursorTextFromFrames(t *testing.T) {
	// agent.v1.AgentServerMessage.interaction_update = field 1;
	// InteractionUpdate.text_delta = field 1 (a {text} message with text in field 1);
	// InteractionUpdate.turn_ended = field 14.
	serverMessage := func(deltas ...string) []byte {
		var update []byte
		for _, delta := range deltas {
			// InteractionUpdate.text_delta is a message whose field 1 is the text.
			update = append(update, cursorField(1, cursorString(1, delta))...)
		}
		update = append(update, cursorField(14, nil)...)
		return cursorField(1, update)
	}

	tests := []struct {
		name   string
		frames [][]byte
		want   string
	}{
		{
			name:   "single delta",
			frames: [][]byte{serverMessage("hi")},
			want:   "hi",
		},
		{
			name:   "deltas concatenate across frames",
			frames: [][]byte{serverMessage("one "), serverMessage("two")},
			want:   "one two",
		},
		{
			name:   "repeated delta inside one update",
			frames: [][]byte{serverMessage("a", "b")},
			want:   "ab",
		},
		{
			name:   "no interaction update",
			frames: [][]byte{cursorField(2, []byte("exec"))},
			want:   "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frames := make([]cursorFrame, 0, len(tt.frames))
			for _, payload := range tt.frames {
				frames = append(frames, cursorFrame{payload: payload})
			}
			got, err := cursorTextFromFrames(frames)
			if err != nil {
				t.Fatalf("cursorTextFromFrames: %v", err)
			}
			if got != tt.want {
				t.Fatalf("cursorTextFromFrames = %q, want %q", got, tt.want)
			}
		})
	}
}

// The trailer frame carries the end-of-stream metadata as JSON, not protobuf;
// decoding it as a message would truncate or corrupt the text already read.
func TestCursorTextFromFramesSkipsTrailer(t *testing.T) {
	update := cursorField(1, append(cursorField(1, cursorString(1, "answer")), cursorField(14, nil)...))
	frames := []cursorFrame{
		{payload: update},
		{flags: cursorFlagTrailer, payload: []byte(`{"metadata":{"x":"y"}}`)},
	}
	got, err := cursorTextFromFrames(frames)
	if err != nil {
		t.Fatalf("cursorTextFromFrames: %v", err)
	}
	if got != "answer" {
		t.Fatalf("cursorTextFromFrames = %q, want %q", got, "answer")
	}
}

// Cursor sets the gzip flag on streams that are actually zlib or raw deflate;
// the decoder must decompress those, not reject them.
func TestCursorParseFramesInflateFallbacks(t *testing.T) {
	payload := []byte("deflated frame body")

	var zlibBuf bytes.Buffer
	zw := zlib.NewWriter(&zlibBuf)
	if _, err := zw.Write(payload); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}

	var flateBuf bytes.Buffer
	fw, err := flate.NewWriter(&flateBuf, flate.DefaultCompression)
	if err != nil {
		t.Fatalf("flate writer: %v", err)
	}
	if _, err := fw.Write(payload); err != nil {
		t.Fatalf("flate write: %v", err)
	}
	if err := fw.Close(); err != nil {
		t.Fatalf("flate close: %v", err)
	}

	tests := []struct {
		name    string
		payload []byte
	}{
		{name: "zlib labelled gzip", payload: zlibBuf.Bytes()},
		{name: "raw deflate labelled gzip", payload: flateBuf.Bytes()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frames, err := cursorParseFrames(cursorTestFrame(cursorFlagGzip, tt.payload))
			if err != nil {
				t.Fatalf("cursorParseFrames: %v", err)
			}
			if len(frames) != 1 || !bytes.Equal(frames[0].payload, payload) {
				t.Fatalf("frames = %+v, want one frame holding %q", frames, payload)
			}
		})
	}
}

// A thinking-only turn carries no text delta; the reasoning text is the visible
// answer, exactly as the reference decoder falls back.
func TestCursorTextFromFramesThinkingFallback(t *testing.T) {
	update := cursorField(1, append(cursorField(4, cursorString(1, "reasoned answer")), cursorField(14, nil)...))
	got, err := cursorTextFromFrames([]cursorFrame{{payload: update}})
	if err != nil {
		t.Fatalf("cursorTextFromFrames: %v", err)
	}
	if got != "reasoned answer" {
		t.Fatalf("cursorTextFromFrames = %q, want %q", got, "reasoned answer")
	}
}

// A stream error is the answer: it must surface, never collapse into an empty turn.
func TestCursorTextFromFramesSurfacesStreamError(t *testing.T) {
	const body = `{"error":{"code":"invalid_argument","message":"unknown model"}}`
	tests := []struct {
		name   string
		frames []cursorFrame
	}{
		{name: "trailer frame", frames: []cursorFrame{{flags: cursorFlagTrailer, payload: []byte(body)}}},
		{name: "json error frame with gzip flag", frames: []cursorFrame{{flags: cursorFlagGzip, payload: []byte(body)}}},
		{name: "json error frame after a text frame", frames: []cursorFrame{
			{payload: cursorField(1, append(cursorString(1, "partial"), cursorField(14, nil)...))},
			{payload: []byte(body)},
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := cursorTextFromFrames(tt.frames)
			if err == nil {
				t.Fatal("cursorTextFromFrames returned no error, want the upstream stream error")
			}
			if !strings.Contains(err.Error(), "invalid_argument") || !strings.Contains(err.Error(), "unknown model") {
				t.Fatalf("error = %q, want the code and message from the frame", err)
			}
		})
	}
}

func TestCursorFrameSummary(t *testing.T) {
	if got := cursorFrameSummary(nil); got != "no connect frames" {
		t.Fatalf("cursorFrameSummary(nil) = %q", got)
	}
	summary := cursorFrameSummary([]cursorFrame{{flags: 0, payload: []byte("abc")}})
	if !strings.Contains(summary, "1 frame(s)") || !strings.Contains(summary, "flags=0x00") || !strings.Contains(summary, `"abc"`) {
		t.Fatalf("cursorFrameSummary = %q, want count, flags and payload prefix", summary)
	}
}
