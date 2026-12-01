package executor

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
)

// Minimal protobuf + Connect-RPC framing for Cursor's AgentService
// (port of open-sse/executors/cursor.js buildAgentRunFrame and
// open-sse/utils/cursorProtobuf.js). Only the pieces a text turn needs are
// ported: field encoders, the run_request body, frame wrap/parse, and text
// extraction from agent.v1.AgentServerMessage.

const (
	// cursorFlagGzip marks a frame whose payload is gzip-compressed, and
	// cursorFlagTrailer marks the end-of-stream metadata frame (JSON, not
	// protobuf). Both flags can be set at once.
	cursorFlagGzip    = 0x01
	cursorFlagTrailer = 0x02

	// Connect-RPC wire types.
	cursorWireVarint  = 0
	cursorWireFixed64 = 1
	cursorWireLen     = 2
	cursorWireFixed32 = 5

	// agent.v1 field numbers used by the run request and its response.
	cursorFieldRunRequest      = 1  // AgentClientMessage.run_request
	cursorFieldInteractionUpdt = 1  // AgentServerMessage.interaction_update
	cursorFieldTextDelta       = 1  // InteractionUpdate.text_delta
	cursorFieldUserAction      = 1  // ConversationAction.user_action
	cursorFieldUserMessage     = 1  // UserMessageAction.user_message
	cursorFieldModelDetails    = 3  // RunRequest.model_details
	cursorFieldThinkingDelta   = 4  // InteractionUpdate.thinking_delta
	cursorFieldRequestedModel  = 9  // RunRequest.requested_model
	cursorFieldTurnEnded       = 14 // InteractionUpdate.turn_ended

	// The Run RPC is bidirectional: the server sends requests on the same
	// stream and waits for the client's reply before it generates. Both
	// channels below are requests the server blocks on.
	cursorFieldExecServerMsg  = 2  // AgentServerMessage.exec_server_message
	cursorFieldKVServerMsg    = 4  // AgentServerMessage.kv_server_message
	cursorFieldExecClientMsg  = 2  // AgentClientMessage.exec_client_message
	cursorFieldKVClientMsg    = 3  // AgentClientMessage.kv_client_message
	cursorFieldMessageID      = 1  // ExecServerMessage.id / ExecClientMessage.id / KvServerMessage.id / KvClientMessage.id
	cursorFieldExecID         = 15 // ExecServerMessage.exec_id / ExecClientMessage.exec_id
	cursorFieldKVGetBlob      = 2  // KvServerMessage.get_blob_args
	cursorFieldKVSetBlob      = 3  // KvServerMessage.set_blob_args
	cursorFieldKVGetBlobDone  = 2  // KvClientMessage.get_blob_result
	cursorFieldKVSetBlobDone  = 3  // KvClientMessage.set_blob_result
	cursorFieldKVBlobData     = 1  // GetBlobResult.blob_data
	cursorFieldKVRequestMeta  = 4  // opaque reply-correlation bytes, echoed back verbatim
	cursorFieldContextArgs    = 10 // ExecServerMessage.request_context_args
	cursorFieldContextResult  = 10 // ExecClientMessage.request_context_result
	cursorFieldContextSuccess = 1  // RequestContextResult.success
	cursorFieldContextBody    = 1  // RequestContextSuccess.request_context

	// cursorFrameSummaryLimit bounds how many frames are kept for a diagnostic
	// message. The whole turn is already bounded by cursorAgentResponseLimit.
	cursorFrameSummaryLimit = 4

	// cursorFrameInflateLimit bounds one compressed frame after decoding, so a
	// hostile or broken stream cannot expand without end.
	cursorFrameInflateLimit = 8 << 20
)

// cursorJSONErrorPrefix marks an upstream error body that arrived in a frame
// instead of a protobuf message.
var cursorJSONErrorPrefix = []byte(`{"error"`)

func cursorVarint(v uint64) []byte {
	var out []byte
	for v >= 0x80 {
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
	return append(out, byte(v))
}

func cursorTag(fieldNum, wireType int) []byte {
	return cursorVarint(uint64(fieldNum<<3 | wireType))
}

// cursorField encodes a length-delimited field: tag, length, payload.
func cursorField(fieldNum int, payload []byte) []byte {
	out := cursorTag(fieldNum, cursorWireLen)
	out = append(out, cursorVarint(uint64(len(payload)))...)
	return append(out, payload...)
}

func cursorString(fieldNum int, value string) []byte {
	return cursorField(fieldNum, []byte(value))
}

func cursorVarintField(fieldNum int, value uint64) []byte {
	return append(cursorTag(fieldNum, cursorWireVarint), cursorVarint(value)...)
}

// cursorRunRequest builds the framed agent.v1.AgentClientMessage that starts a
// fresh one-turn agent session: an empty conversation state, one user message
// carrying the prompt, model details, and the requested model.
func cursorRunRequest(model, prompt string) []byte {
	userMessage := bytes.Join([][]byte{
		cursorString(1, prompt),           // text
		cursorString(2, uuid.NewString()), // message id
		cursorField(3, nil),               // selected_context
		cursorVarintField(4, 1),           // mode
	}, nil)
	conversationAction := cursorField(cursorFieldUserAction, cursorField(cursorFieldUserMessage, userMessage))
	modelDetails := bytes.Join([][]byte{
		cursorString(1, model),
		cursorString(3, model),
		cursorString(4, model),
	}, nil)
	requestedModel := bytes.Join([][]byte{
		cursorString(1, model),
		cursorVarintField(7, 1),
	}, nil)

	runRequest := bytes.Join([][]byte{
		cursorField(1, nil), // empty ConversationStateStructure: fresh session
		cursorField(2, conversationAction),
		cursorField(cursorFieldModelDetails, modelDetails),
		cursorField(cursorFieldRequestedModel, requestedModel),
	}, nil)

	return cursorWrapFrame(cursorField(cursorFieldRunRequest, runRequest))
}

// cursorWrapFrame wraps a protobuf payload in an uncompressed Connect frame:
// flag byte 0x00 plus a big-endian uint32 payload length.
func cursorWrapFrame(payload []byte) []byte {
	frame := make([]byte, 5+len(payload))
	binary.BigEndian.PutUint32(frame[1:5], uint32(len(payload)))
	copy(frame[5:], payload)
	return frame
}

// cursorFrame is one decoded Connect frame. Payload is decompressed; Flags
// still says whether it arrived compressed or as a trailer.
type cursorFrame struct {
	flags   byte
	payload []byte
}

// cursorParseFrames splits a Connect body into frames, decompressing gzip
// frames. A frame that claims gzip but does not carry a gzip stream is an
// error, never a crash.
func cursorParseFrames(body []byte) ([]cursorFrame, error) {
	var frames []cursorFrame
	for offset := 0; offset < len(body); {
		start := offset
		if len(body)-offset < 5 {
			return nil, fmt.Errorf("cursor: truncated connect frame header at byte %d", start)
		}
		flags := body[offset]
		length := binary.BigEndian.Uint32(body[offset+1:])
		offset += 5
		if uint64(length) > uint64(len(body)-offset) {
			return nil, fmt.Errorf("cursor: connect frame at byte %d claims %d bytes, %d available",
				start, length, len(body)-offset)
		}
		payload := body[offset : offset+int(length)]
		offset += int(length)

		if flags&cursorFlagGzip != 0 {
			inflated, err := cursorInflateFrame(payload, flags)
			if err != nil {
				return nil, fmt.Errorf("cursor: connect frame at byte %d claims gzip: %w", start, err)
			}
			payload = inflated
		}
		frames = append(frames, cursorFrame{flags: flags, payload: payload})
	}
	return frames, nil
}

// cursorFrameReader decodes Connect frames from a live response body, so a
// streamed turn can be relayed while it arrives instead of after it ends. It
// reads one frame at a time and never buffers the whole stream.
type cursorFrameReader struct {
	reader *bufio.Reader
}

func newCursorFrameReader(body io.Reader) *cursorFrameReader {
	return &cursorFrameReader{reader: bufio.NewReader(body)}
}

// next returns the next decoded frame. A clean end of stream is io.EOF.
func (fr *cursorFrameReader) next() (cursorFrame, error) {
	header := make([]byte, 5)
	if _, err := io.ReadFull(fr.reader, header); err != nil {
		if errors.Is(err, io.EOF) {
			return cursorFrame{}, io.EOF
		}
		return cursorFrame{}, fmt.Errorf("cursor: truncated connect frame header: %w", err)
	}
	flags := header[0]
	length := binary.BigEndian.Uint32(header[1:])
	if length > cursorFrameInflateLimit {
		return cursorFrame{}, fmt.Errorf("cursor: connect frame claims %d bytes, over the %d limit",
			length, cursorFrameInflateLimit)
	}
	payload := make([]byte, length)
	if n, err := io.ReadFull(fr.reader, payload); err != nil {
		// A body that stops inside a frame is a broken stream, never a clean
		// end: io.ReadFull reports a zero-byte read as io.EOF, which the
		// caller would otherwise mistake for the stream closing normally.
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return cursorFrame{}, fmt.Errorf("cursor: truncated connect frame body after %d of %d bytes: %w", n, length, err)
	}
	if flags&cursorFlagGzip != 0 {
		inflated, err := cursorInflateFrame(payload, flags)
		if err != nil {
			return cursorFrame{}, fmt.Errorf("cursor: connect frame claims gzip: %w", err)
		}
		payload = inflated
	}
	return cursorFrame{flags: flags, payload: payload}, nil
}

// cursorInflateFrame decompresses a frame's payload. Cursor sets the gzip flag
// on streams that are sometimes plain gzip, sometimes zlib, and sometimes raw
// deflate, so the reference decoder tries all three in order; a payload that is
// none of them is an error, never a panic. An uncompressed JSON error body
// carries the flag too, and is passed through so its message survives.
func cursorInflateFrame(payload []byte, flags byte) ([]byte, error) {
	if bytes.HasPrefix(payload, cursorJSONErrorPrefix) {
		return payload, nil
	}

	var firstErr error
	for _, open := range []func(io.Reader) (io.ReadCloser, error){
		func(r io.Reader) (io.ReadCloser, error) { return gzip.NewReader(r) },
		zlib.NewReader,
		func(r io.Reader) (io.ReadCloser, error) { return flate.NewReader(r), nil },
	} {
		reader, err := open(bytes.NewReader(payload))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		inflated, err := cursorReadBounded(reader)
		_ = reader.Close()
		if err == nil {
			return inflated, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return nil, firstErr
}

// cursorReadBounded reads a decompressed stream up to cursorFrameInflateLimit.
func cursorReadBounded(reader io.Reader) ([]byte, error) {
	inflated, err := io.ReadAll(io.LimitReader(reader, cursorFrameInflateLimit+1))
	if err != nil {
		return nil, err
	}
	if len(inflated) > cursorFrameInflateLimit {
		return nil, fmt.Errorf("frame inflates past %d bytes", cursorFrameInflateLimit)
	}
	return inflated, nil
}

// cursorFieldValue is one decoded protobuf field. Length-delimited payloads
// keep their bytes; varints keep their value.
type cursorFieldValue struct {
	num    int
	varint uint64
	value  []byte
}

// cursorDecodeMessage walks a protobuf message. Truncated or malformed input
// ends the walk and returns what was decoded, matching the tolerant upstream
// decoder; text already read is never discarded.
func cursorDecodeMessage(data []byte) []cursorFieldValue {
	var fields []cursorFieldValue
	for offset := 0; offset < len(data); {
		tag, read := cursorReadVarint(data[offset:])
		if read == 0 {
			return fields
		}
		offset += read

		switch tag & 0x07 {
		case cursorWireVarint:
			value, read := cursorReadVarint(data[offset:])
			if read == 0 {
				return fields
			}
			offset += read
			fields = append(fields, cursorFieldValue{num: int(tag >> 3), varint: value})
		case cursorWireLen:
			length, read := cursorReadVarint(data[offset:])
			if read == 0 {
				return fields
			}
			offset += read
			if length > uint64(len(data)-offset) {
				return fields
			}
			fields = append(fields, cursorFieldValue{
				num:   int(tag >> 3),
				value: data[offset : offset+int(length)],
			})
			offset += int(length)
		case cursorWireFixed64:
			offset += 8
		case cursorWireFixed32:
			offset += 4
		default:
			return fields
		}
		if offset > len(data) {
			return fields
		}
	}
	return fields
}

// cursorReadVarint decodes one varint and reports how many bytes it used. A
// zero read means the buffer ended inside the varint.
func cursorReadVarint(data []byte) (uint64, int) {
	var value uint64
	for i := 0; i < len(data) && i < 10; i++ {
		value |= uint64(data[i]&0x7f) << (7 * i)
		if data[i]&0x80 == 0 {
			return value, i + 1
		}
	}
	return 0, 0
}

// cursorTextFromFrames returns the assistant text carried by the interaction
// updates. A Connect error — in a trailer or in a JSON error frame — is
// returned as an error instead of an empty turn, because the upstream reason is
// the useful answer. When no text delta arrives the accumulated reasoning is
// the visible answer, which is what the reference decoder falls back to.
func cursorTextFromFrames(frames []cursorFrame) (string, error) {
	var text, thinking bytes.Buffer
	for _, frame := range frames {
		if err := cursorStreamError(frame.payload); err != nil {
			return "", err
		}
		if frame.flags&cursorFlagTrailer != 0 {
			continue
		}
		delta, reasoning := cursorFrameDeltas(frame.payload)
		text.WriteString(delta)
		thinking.WriteString(reasoning)
	}
	if answer := text.String(); strings.TrimSpace(answer) != "" {
		return answer, nil
	}
	return strings.TrimSpace(thinking.String()), nil
}

// cursorFrameDeltas returns the answer text and the reasoning text one frame
// carries. Both are read from the interaction updates, so a streamed turn and a
// buffered one decode the same fields.
func cursorFrameDeltas(payload []byte) (string, string) {
	var text, thinking bytes.Buffer
	for _, field := range cursorDecodeMessage(payload) {
		if field.num != cursorFieldInteractionUpdt {
			continue
		}
		for _, update := range cursorDecodeMessage(field.value) {
			switch update.num {
			case cursorFieldTextDelta:
				cursorAppendDelta(update.value, &text)
			case cursorFieldThinkingDelta:
				cursorAppendDelta(update.value, &thinking)
			}
		}
	}
	return text.String(), thinking.String()
}

// cursorAppendDelta appends the text field of a {text} message.
func cursorAppendDelta(payload []byte, out *bytes.Buffer) {
	for _, field := range cursorDecodeMessage(payload) {
		if field.num == cursorFieldTextDelta {
			out.Write(field.value)
		}
	}
}

// cursorStreamError reports the error a Connect trailer or a JSON error frame
// carries: {"error":{"code":...,"message":...}}. Anything else is not an
// error frame.
func cursorStreamError(payload []byte) error {
	if !bytes.HasPrefix(payload, []byte("{")) {
		return nil
	}
	var body struct {
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &body); err != nil || body.Error == nil {
		return nil
	}
	code := strings.TrimSpace(body.Error.Code)
	message := strings.TrimSpace(body.Error.Message)
	if code == "" && message == "" {
		return nil
	}
	return fmt.Errorf("agent stream error: %s: %s", code, message)
}

// cursorServerReply returns the framed client message that answers one server
// frame, or nil when the frame asks nothing. Cursor's Run RPC is bidirectional:
// the exec context handshake and the KV blob channel are requests the server
// blocks on, and a client that only reads waits for an answer that never comes.
func cursorServerReply(payload []byte) []byte {
	if len(payload) == 0 || payload[0] == '{' {
		// A JSON body is the Connect error envelope, not a protobuf message.
		return nil
	}
	var reply []byte
	for _, field := range cursorDecodeMessage(payload) {
		switch field.num {
		case cursorFieldKVServerMsg:
			reply = append(reply, cursorKVReply(field.value)...)
		case cursorFieldExecServerMsg:
			reply = append(reply, cursorExecReply(field.value)...)
		}
	}
	return reply
}

// cursorKVReply answers a KvServerMessage. The gateway keeps no blob store — it
// opens a fresh conversation with an empty state — so a requested blob answers
// empty, which is what the reference client sends when it has none, and a saved
// blob is acknowledged. The opaque request metadata is echoed back so Cursor can
// match reply to request.
func cursorKVReply(payload []byte) []byte {
	var (
		messageID uint64
		metadata  []byte
		getBlob   bool
		setBlob   bool
	)
	for _, field := range cursorDecodeMessage(payload) {
		switch field.num {
		case cursorFieldMessageID:
			messageID = field.varint
		case cursorFieldKVGetBlob:
			getBlob = true
		case cursorFieldKVSetBlob:
			setBlob = true
		case cursorFieldKVRequestMeta:
			metadata = field.value
		}
	}
	if !getBlob && !setBlob {
		return nil
	}
	parts := [][]byte{cursorVarintField(cursorFieldMessageID, messageID)}
	if getBlob {
		parts = append(parts, cursorField(cursorFieldKVGetBlobDone, cursorField(cursorFieldKVBlobData, nil)))
	} else {
		parts = append(parts, cursorField(cursorFieldKVSetBlobDone, nil))
	}
	if len(metadata) > 0 {
		parts = append(parts, cursorField(cursorFieldKVRequestMeta, metadata))
	}
	return cursorWrapFrame(cursorField(cursorFieldKVClientMsg, bytes.Join(parts, nil)))
}

// cursorExecReply answers the context handshake that follows the run request.
// The gateway declares no client tools, so the context it returns is empty; the
// id and exec_id are echoed so the server can match the reply to its request.
func cursorExecReply(payload []byte) []byte {
	var (
		messageID    uint64
		execID       string
		wantsContext bool
	)
	for _, field := range cursorDecodeMessage(payload) {
		switch field.num {
		case cursorFieldMessageID:
			messageID = field.varint
		case cursorFieldExecID:
			execID = string(field.value)
		case cursorFieldContextArgs:
			wantsContext = true
		}
	}
	if !wantsContext {
		return nil
	}
	success := cursorField(cursorFieldContextSuccess, cursorField(cursorFieldContextBody, nil))
	client := bytes.Join([][]byte{
		cursorVarintField(cursorFieldMessageID, messageID),
		cursorString(cursorFieldExecID, execID),
		cursorField(cursorFieldContextResult, success),
	}, nil)
	return cursorWrapFrame(cursorField(cursorFieldExecClientMsg, client))
}

// cursorFrameTurnEnded reports whether a frame carries the server's end-of-turn
// signal. The Run stream is bidirectional and stays open after the turn, so this
// is the marker to stop reading at; waiting for EOF waits for the total budget.
func cursorFrameTurnEnded(payload []byte) bool {
	for _, field := range cursorDecodeMessage(payload) {
		if field.num != cursorFieldInteractionUpdt {
			continue
		}
		for _, update := range cursorDecodeMessage(field.value) {
			if update.num == cursorFieldTurnEnded {
				return true
			}
		}
	}
	return false
}

// cursorFrameSummary describes decoded frames for an error message, so a
// protocol change shows up as evidence instead of a bare empty turn.
func cursorFrameSummary(frames []cursorFrame) string {
	if len(frames) == 0 {
		return "no connect frames"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%d frame(s):", len(frames))
	for i, frame := range frames {
		if i == 3 {
			out.WriteString(" ...")
			break
		}
		prefix := frame.payload
		if len(prefix) > 48 {
			prefix = prefix[:48]
		}
		fmt.Fprintf(&out, " [%d] flags=0x%02x len=%d %q", i, frame.flags, len(frame.payload), prefix)
	}
	return out.String()
}
