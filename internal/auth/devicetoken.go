package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
)

// DeviceTokenHeader carries a paired device's read-only credential.
//
// It is deliberately NOT accepted anywhere the session cookie or the CLI token
// is: those are operator credentials that administer the gateway, while a device
// token belongs to a phone sitting on a desk showing panel data. The dashboard
// gate decides which routes a device token may reach (see
// middleware.RequireDashboardAuth); this package only mints and checks the value.
const DeviceTokenHeader = "x-9r-device-token"

// DeviceTokenCookie carries the same read-only credential for a browser
// navigation, which cannot set a header.
//
// A phone that holds only a device token has to load /dashboard/panel as a page,
// and RequireDashboardPage cannot see the header on that request. The cookie is
// written by the SPA after pairing, so it is deliberately NOT HttpOnly: the
// value is a read-only device credential, not an operator session, and the
// scripts that set and clear it are the pairing UI itself.
const DeviceTokenCookie = "nox9go_device"

const (
	// deviceTokenPrefix marks the credential kind, so an engine API key or a
	// random string is refused before any storage read.
	deviceTokenPrefix = "n9d"
	// deviceTokenIDBytes sizes the public half. It names the stored row, so it
	// holds no secret: 32 bits is enough to avoid collisions between the handful
	// of phones an operator pairs.
	deviceTokenIDBytes = 4
	// deviceTokenSecretBytes sizes the secret half. 128 bits is the same budget
	// a bearer secret in this repo already spends.
	deviceTokenSecretBytes = 16
)

// NewDeviceToken mints a device credential and returns its ID and the token.
//
// The token is shown to the operator once, on the authenticated pairing page;
// only its hash is stored, so the database never holds a usable credential.
func NewDeviceToken() (id string, token string, err error) {
	idRaw := make([]byte, deviceTokenIDBytes)
	if _, err := rand.Read(idRaw); err != nil {
		return "", "", errors.New("device token id: " + err.Error())
	}
	secretRaw := make([]byte, deviceTokenSecretBytes)
	if _, err := rand.Read(secretRaw); err != nil {
		return "", "", errors.New("device token secret: " + err.Error())
	}
	id = hex.EncodeToString(idRaw)
	return id, deviceTokenPrefix + "_" + id + "_" + hex.EncodeToString(secretRaw), nil
}

// ParseDeviceToken returns the credential ID of a well-shaped device token.
//
// A malformed value reports false, which lets the gate answer 401 without a
// storage read: an attacker cannot turn a garbage header into a lookup.
func ParseDeviceToken(token string) (string, bool) {
	parts := strings.Split(token, "_")
	if len(parts) != 3 || parts[0] != deviceTokenPrefix {
		return "", false
	}
	id, secret := parts[1], parts[2]
	if len(id) != deviceTokenIDBytes*2 || len(secret) != deviceTokenSecretBytes*2 {
		return "", false
	}
	if _, err := hex.DecodeString(id); err != nil {
		return "", false
	}
	if _, err := hex.DecodeString(secret); err != nil {
		return "", false
	}
	return id, true
}

// HashDeviceToken is the stored form of a device token.
func HashDeviceToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// DeviceTokenHashMatches compares a presented token against its stored hash in
// constant time, the same rule ValidCLIToken follows: presence alone must never
// authenticate.
func DeviceTokenHashMatches(token, storedHash string) bool {
	if token == "" || storedHash == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(HashDeviceToken(token)), []byte(storedHash)) == 1
}
