package auth

import (
	"strings"
	"testing"
)

func TestDeviceTokenMintParseAndMatch(t *testing.T) {
	t.Run("mints a token that names its own row", func(t *testing.T) {
		id, token, err := NewDeviceToken()
		if err != nil {
			t.Fatalf("NewDeviceToken() error = %v", err)
		}
		if parsed, ok := ParseDeviceToken(token); !ok || parsed != id {
			t.Fatalf("ParseDeviceToken(%q) = %q, %v; want %q, true", token, parsed, ok, id)
		}
		if !DeviceTokenHashMatches(token, HashDeviceToken(token)) {
			t.Error("DeviceTokenHashMatches() = false for the token against its own hash")
		}
	})

	t.Run("mints a different token every time", func(t *testing.T) {
		firstID, first, err := NewDeviceToken()
		if err != nil {
			t.Fatalf("first NewDeviceToken() error = %v", err)
		}
		secondID, second, err := NewDeviceToken()
		if err != nil {
			t.Fatalf("second NewDeviceToken() error = %v", err)
		}
		if first == second || firstID == secondID {
			t.Errorf("two mints collided: %q/%q and %q/%q", firstID, first, secondID, second)
		}
	})

	tests := []struct {
		name  string
		token string
	}{
		{name: "empty", token: ""},
		{name: "no separator", token: "n9d0123456789abcdef"},
		{name: "wrong prefix", token: "9r_01234567_0123456789abcdef0123456789abcdef"},
		{name: "id too short", token: "n9d_0123_0123456789abcdef0123456789abcdef"},
		{name: "secret too short", token: "n9d_01234567_deadbeef"},
		{name: "non hex", token: "n9d_zzzzzzzz_0123456789abcdef0123456789abcdef"},
		{name: "secret not hex", token: "n9d_01234567_zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"},
		{name: "extra field", token: "n9d_01234567_0123456789abcdef0123456789abcdef_extra"},
		{name: "cli token", token: strings.Repeat("a", 16)},
	}
	for _, tt := range tests {
		t.Run("rejects "+tt.name, func(t *testing.T) {
			if id, ok := ParseDeviceToken(tt.token); ok {
				t.Errorf("ParseDeviceToken(%q) = %q, true; want false", tt.token, id)
			}
		})
	}

	t.Run("refuses an empty stored hash", func(t *testing.T) {
		_, token, err := NewDeviceToken()
		if err != nil {
			t.Fatalf("NewDeviceToken() error = %v", err)
		}
		if DeviceTokenHashMatches(token, "") {
			t.Error("DeviceTokenHashMatches() = true for an empty stored hash")
		}
		if DeviceTokenHashMatches("", HashDeviceToken(token)) {
			t.Error("DeviceTokenHashMatches() = true for an empty token")
		}
	})

	t.Run("is insensitive to a different token", func(t *testing.T) {
		_, first, err := NewDeviceToken()
		if err != nil {
			t.Fatalf("first NewDeviceToken() error = %v", err)
		}
		_, second, err := NewDeviceToken()
		if err != nil {
			t.Fatalf("second NewDeviceToken() error = %v", err)
		}
		if DeviceTokenHashMatches(second, HashDeviceToken(first)) {
			t.Error("DeviceTokenHashMatches() = true for a different token")
		}
	})
}
