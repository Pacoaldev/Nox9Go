package executor

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Cursor AgentService headers (port of open-sse/executors/cursor.js and the
// wire-tap-verified cursor-agent header set in OmniRoute's buildHeaders).
//
// The Run RPC is answered only to a client that identifies itself the way the
// pinned cursor-agent CLI build does: a recognised client version and type, one
// traceparent mirrored on backend-traceparent, and one request id mirrored on
// x-original-request-id.

const (
	// cursorClientVersion is the pinned cursor-agent CLI build id, prefixed the
	// way the CLI reports itself ("cli-<YYYY.MM.DD>-<hash>"). Bumping the
	// impersonated client is this one line.
	cursorClientVersion = "cli-2026.07.08-0c04a8a"

	// cursorClientType is the client class the pinned CLI announces.
	cursorClientType = "cli"

	// cursorMachineIDSalt salts the derived machine id when the connection
	// carries none.
	cursorMachineIDSalt = "machineId"
)

// cursorRandRead is the entropy source for the per-request identifiers. It is a
// package variable so a test can prove a failing source is reported instead of
// silently producing a zero-filled trace.
var cursorRandRead = rand.Read

// cursorCleanToken strips the "<label>::" prefix Cursor's auth store writes in
// front of the bearer token.
func cursorCleanToken(token string) string {
	if _, rest, ok := strings.Cut(token, "::"); ok {
		return rest
	}
	return token
}

// cursorChecksum builds the IDE's x-cursor-checksum: the Unix timestamp in
// units of 1000 s, big-endian over six bytes, run through the Jyh cipher,
// URL-safe base64 encoded without padding, and suffixed with the machine id. The
// clock is injected so the cipher is deterministic and testable. The
// cursor-agent representative in cursorHeaders does not send this header; the
// cipher stays because it is the pinned reference for the IDE lane.
func cursorChecksum(machineID string, now time.Time) string {
	stamp := uint32(now.UnixMilli() / 1_000_000)
	// Six-byte layout exactly as the JavaScript reference computes it. Its
	// shifts are masked to 32-bit operands, so "stamp >> 40" reads the third
	// byte and "stamp >> 32" the first. Ported verbatim: the server accepts
	// this layout, and a tidy big-endian version is not what the IDE sends.
	buf := [6]byte{
		byte(stamp >> 8),
		byte(stamp),
		byte(stamp >> 24),
		byte(stamp >> 16),
		byte(stamp >> 8),
		byte(stamp),
	}
	key := byte(165)
	for i := range buf {
		buf[i] = (buf[i] ^ key) + byte(i)
		key = buf[i]
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]) + machineID
}

// cursorTraceparent builds the traceparent the pinned CLI sends: version 00, a
// fresh 32-hex trace id and 16-hex span id from crypto/rand, and the flags 01.
func cursorTraceparent() (string, error) {
	var traceID [16]byte
	var spanID [8]byte
	if _, err := cursorRandRead(traceID[:]); err != nil {
		return "", fmt.Errorf("cursor traceparent: trace id: %w", err)
	}
	if _, err := cursorRandRead(spanID[:]); err != nil {
		return "", fmt.Errorf("cursor traceparent: span id: %w", err)
	}
	return "00-" + hex.EncodeToString(traceID[:]) + "-" + hex.EncodeToString(spanID[:]) + "-01", nil
}

// cursorHeaders returns the full header set for one AgentService call. The
// identifiers are fresh per call, and the trace value is generated once so both
// trace headers carry it.
func cursorHeaders(accessToken string) (map[string]string, error) {
	token := cursorCleanToken(accessToken)
	traceparent, err := cursorTraceparent()
	if err != nil {
		return nil, err
	}
	requestID := uuid.NewString()

	return map[string]string{
		"authorization":            "Bearer " + token,
		"backend-traceparent":      traceparent,
		"connect-accept-encoding":  "gzip",
		"connect-protocol-version": "1",
		"content-type":             "application/connect+proto",
		"traceparent":              traceparent,
		"user-agent":               "connect-es/1.6.1",
		"x-cursor-client-type":     cursorClientType,
		"x-cursor-client-version":  cursorClientVersion,
		"x-ghost-mode":             "true",
		"x-original-request-id":    requestID,
		"x-request-id":             requestID,
	}, nil
}

// cursorHashed64Hex returns sha256(input+salt) as lowercase hex.
func cursorHashed64Hex(input, salt string) string {
	sum := sha256.Sum256([]byte(input + salt))
	return hex.EncodeToString(sum[:])
}

// cursorClientPlatform maps the Go platform to the values the IDE reports.
func cursorClientPlatform() (string, string) {
	clientOS := "linux"
	switch runtime.GOOS {
	case "windows":
		clientOS = "windows"
	case "darwin":
		clientOS = "macos"
	}
	clientArch := "x64"
	if runtime.GOARCH == "arm64" {
		clientArch = "aarch64"
	}
	return clientOS, clientArch
}

// cursorTimezone reports the local IANA zone name, falling back to UTC when the
// platform cannot name one.
func cursorTimezone() string {
	name := time.Local.String()
	if name == "" || name == "Local" {
		return "UTC"
	}
	return name
}
