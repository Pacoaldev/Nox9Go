package executor

import (
	"errors"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCursorChecksum(t *testing.T) {
	tests := []struct {
		name      string
		ms        int64
		machineID string
		want      string
	}{
		{name: "epoch zero", ms: 0, machineID: "machine-1", want: "paaoq6-0machine-1"},
		{name: "one second in", ms: 1_000_000, machineID: "machine-1", want: "paWnqq60machine-1"},
		{name: "sub-second tail truncated", ms: 1_700_000_999_999, machineID: "machine-1", want: "Vfb45Bi9machine-1"},
		{name: "empty machine id", ms: 1_900_000_000_000, want: "WLm7qlvA"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cursorChecksum(tt.machineID, time.UnixMilli(tt.ms))
			if got != tt.want {
				t.Fatalf("cursorChecksum(%q, %d ms) = %q, want %q", tt.machineID, tt.ms, got, tt.want)
			}
		})
	}
}

// The cipher takes its clock from the caller: two different injected instants
// must produce two different checksums for the same machine id.
func TestCursorChecksumUsesInjectedClock(t *testing.T) {
	first := cursorChecksum("machine-1", time.UnixMilli(1_000_000))
	second := cursorChecksum("machine-1", time.UnixMilli(2_000_000))
	if first == second {
		t.Fatalf("cursorChecksum ignored the injected clock: both calls returned %q", first)
	}
}

// Without a stored machine id the cipher derives one from the token plus the
// "machineId" salt.
func TestCursorDerivedMachineIDChecksum(t *testing.T) {
	derived := cursorHashed64Hex("tok-abc", cursorMachineIDSalt)
	got := cursorChecksum(derived, time.UnixMilli(1_700_000_000_000))
	want := "Vfb45Bi93dfa52f816a913eea16482234acbcd374109d00825ba1772aff3afcad972198c"
	if got != want {
		t.Fatalf("derived-machine-id checksum = %q, want %q", got, want)
	}
}

// cursorTraceparentShape is the W3C traceparent the cursor-agent CLI sends:
// version 00, 32 lowercase hex trace id, 16 lowercase hex span id, flag 01.
var cursorTraceparentShape = regexp.MustCompile(`^00-[0-9a-f]{32}-[0-9a-f]{16}-01$`)

func TestCursorHeaders(t *testing.T) {
	headers, err := cursorHeaders("tok-abc")
	if err != nil {
		t.Fatalf("cursorHeaders() error = %v, want nil", err)
	}

	wantKeys := []string{
		"authorization",
		"backend-traceparent",
		"connect-accept-encoding",
		"connect-protocol-version",
		"content-type",
		"traceparent",
		"user-agent",
		"x-cursor-client-type",
		"x-cursor-client-version",
		"x-ghost-mode",
		"x-original-request-id",
		"x-request-id",
	}
	gotKeys := make([]string, 0, len(headers))
	for key := range headers {
		gotKeys = append(gotKeys, key)
	}
	sort.Strings(gotKeys)
	sort.Strings(wantKeys)
	if len(gotKeys) != len(wantKeys) {
		t.Fatalf("header count = %d, want %d (%v)", len(gotKeys), len(wantKeys), gotKeys)
	}
	for i := range wantKeys {
		if gotKeys[i] != wantKeys[i] {
			t.Fatalf("header set = %v, want %v", gotKeys, wantKeys)
		}
	}

	// The cursored IDE headers are not part of the cursor-agent set; sending one
	// again would advertise a client the pinned build is not.
	for _, key := range []string{
		"x-amzn-trace-id",
		"x-client-key",
		"x-cursor-checksum",
		"x-cursor-client-commit",
		"x-cursor-client-os",
		"x-cursor-client-arch",
		"x-cursor-client-device-type",
		"x-cursor-config-version",
		"x-cursor-timezone",
		"x-session-id",
	} {
		if value, ok := headers[key]; ok {
			t.Errorf("%s = %q, want the header absent", key, value)
		}
	}

	fixed := map[string]string{
		"authorization":            "Bearer tok-abc",
		"connect-accept-encoding":  "gzip",
		"connect-protocol-version": "1",
		"content-type":             "application/connect+proto",
		"user-agent":               "connect-es/1.6.1",
		"x-cursor-client-type":     "cli",
		"x-cursor-client-version":  "cli-2026.07.08-0c04a8a",
		"x-ghost-mode":             "true",
	}
	for key, want := range fixed {
		if got := headers[key]; got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}

	traceparent := headers["traceparent"]
	if !cursorTraceparentShape.MatchString(traceparent) {
		t.Errorf("traceparent = %q, want the W3C shape 00-<32 hex>-<16 hex>-01", traceparent)
	}
	if got := headers["backend-traceparent"]; got != traceparent {
		t.Errorf("backend-traceparent = %q, want the traceparent value %q", got, traceparent)
	}

	requestID := headers["x-request-id"]
	if _, err := uuid.Parse(requestID); err != nil {
		t.Errorf("x-request-id = %q, want a uuid: %v", requestID, err)
	}
	if got := headers["x-original-request-id"]; got != requestID {
		t.Errorf("x-original-request-id = %q, want the x-request-id value %q", got, requestID)
	}
}

// One request, one value: the identifiers are generated per call, never shared
// between two requests.
func TestCursorHeadersFreshIdentifiers(t *testing.T) {
	first, err := cursorHeaders("tok-abc")
	if err != nil {
		t.Fatalf("first cursorHeaders() error = %v, want nil", err)
	}
	second, err := cursorHeaders("tok-abc")
	if err != nil {
		t.Fatalf("second cursorHeaders() error = %v, want nil", err)
	}

	if first["traceparent"] == second["traceparent"] {
		t.Errorf("traceparent reused between requests: %q", first["traceparent"])
	}
	if first["x-request-id"] == second["x-request-id"] {
		t.Errorf("x-request-id reused between requests: %q", first["x-request-id"])
	}
}

// A failing entropy source must surface as an error, never as a zero-filled
// trace id that the upstream would reject silently.
func TestCursorHeadersRandomSourceError(t *testing.T) {
	original := cursorRandRead
	t.Cleanup(func() { cursorRandRead = original })
	cursorRandRead = func([]byte) (int, error) { return 0, errors.New("entropy unavailable") }

	headers, err := cursorHeaders("tok-abc")
	if err == nil {
		t.Fatalf("cursorHeaders() error = nil, want the random source failure (headers %v)", headers)
	}
	if headers != nil {
		t.Errorf("cursorHeaders() = %v, want no headers on failure", headers)
	}
	if !strings.Contains(err.Error(), "entropy unavailable") {
		t.Errorf("cursorHeaders() error = %v, want it to carry the random source cause", err)
	}
}

// A token stored as "<label>::<token>" authenticates with the bare token, so
// every token-derived header follows the stripped value.
func TestCursorHeadersStripsTokenPrefix(t *testing.T) {
	plain, err := cursorHeaders("tok-abc")
	if err != nil {
		t.Fatalf("cursorHeaders(plain) error = %v, want nil", err)
	}
	prefixed, err := cursorHeaders("workos::tok-abc")
	if err != nil {
		t.Fatalf("cursorHeaders(prefixed) error = %v, want nil", err)
	}

	if got := prefixed["authorization"]; got != plain["authorization"] {
		t.Errorf("authorization = %q with a prefix, want %q", got, plain["authorization"])
	}
}
