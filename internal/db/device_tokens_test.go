package db

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

// The db package cannot import auth (auth imports db), so this file mints and
// hashes its own values. What it exercises is the store: the credential's shape
// is pinned in internal/auth's tests.
func testToken(t *testing.T) (id, token, hash string) {
	t.Helper()
	raw := make([]byte, 4)
	if _, err := rand.Read(raw); err != nil {
		t.Fatalf("rand: %v", err)
	}
	id = hex.EncodeToString(raw)
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		t.Fatalf("rand: %v", err)
	}
	token = "n9d_" + id + "_" + hex.EncodeToString(secret)
	sum := sha256.Sum256([]byte(token))
	return id, token, hex.EncodeToString(sum[:])
}

// TestDeviceTokens covers the store the paired-device feature reads on every
// request: what a saved credential looks like on disk, how the hash is looked
// up, and that one unreadable row cannot hide the rest of the list.
func TestDeviceTokens(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)

	mint := func(t *testing.T, name string, createdAt string) (DeviceToken, string) {
		t.Helper()
		id, _, hash := testToken(t)
		record := DeviceToken{ID: id, Name: name, CreatedAt: createdAt}
		if err := repo.SaveDeviceToken(record, hash); err != nil {
			t.Fatalf("SaveDeviceToken: %v", err)
		}
		return record, hash
	}

	t.Run("saves the hash and never the token", func(t *testing.T) {
		record, hash := mint(t, "Desk phone", "2026-01-01T00:00:00Z")
		stored, err := repo.GetKVScope(DeviceTokenScope)
		if err != nil {
			t.Fatalf("GetKVScope: %v", err)
		}
		value, ok := stored[record.ID]
		if !ok {
			t.Fatalf("no stored row for %s", record.ID)
		}
		if strings.Contains(value, "n9d_") {
			t.Error("the stored value holds a usable token")
		}
		storedHash, found, err := repo.DeviceTokenHash(record.ID)
		if err != nil || !found {
			t.Fatalf("DeviceTokenHash(%s) = %q, %v, %v", record.ID, storedHash, found, err)
		}
		if storedHash != hash {
			t.Error("the stored hash is not the one the caller saved")
		}
	})

	t.Run("an unknown id is absent, not an error", func(t *testing.T) {
		hash, found, err := repo.DeviceTokenHash("deadbeef")
		if err != nil {
			t.Fatalf("DeviceTokenHash(deadbeef): %v", err)
		}
		if found || hash != "" {
			t.Errorf("DeviceTokenHash(deadbeef) = %q, %v; want empty, false", hash, found)
		}
	})

	t.Run("an unreadable row is reported, not ignored", func(t *testing.T) {
		if err := repo.SetKV(DeviceTokenScope, "brokenrow", "{not json"); err != nil {
			t.Fatalf("SetKV: %v", err)
		}
		if _, found, err := repo.DeviceTokenHash("brokenrow"); err == nil || found {
			t.Errorf("DeviceTokenHash(brokenrow) = found %v, err %v; want an error", found, err)
		}
		// The list keeps working: a row nobody can decode names no device, and
		// the rows beside it must still be revocable.
		listed, err := repo.ListDeviceTokens()
		if err != nil {
			t.Fatalf("ListDeviceTokens with a corrupt row: %v", err)
		}
		for _, item := range listed {
			if item.ID == "brokenrow" {
				t.Error("the corrupt row was listed as a device")
			}
		}
		if err := repo.DeleteDeviceToken("brokenrow"); err != nil {
			t.Fatalf("DeleteDeviceToken(brokenrow): %v", err)
		}
	})

	t.Run("lists devices by name then id", func(t *testing.T) {
		if err := repo.DeleteDeviceToken("brokenrow"); err != nil {
			t.Fatalf("cleanup brokenrow: %v", err)
		}
		first, _ := mint(t, "Kitchen", time.Now().UTC().Format(time.RFC3339))
		second, _ := mint(t, "Attic", time.Now().UTC().Format(time.RFC3339))
		third, _ := mint(t, "Attic", time.Now().UTC().Format(time.RFC3339))

		listed, err := repo.ListDeviceTokens()
		if err != nil {
			t.Fatalf("ListDeviceTokens: %v", err)
		}
		// The earlier subtests left their own devices behind, so this pins the
		// order rather than a count: names ascending, and the two identical
		// names separated by id so a reload never reshuffles the list.
		for i := 1; i < len(listed); i++ {
			previous, current := listed[i-1], listed[i]
			if previous.Name > current.Name {
				t.Errorf("device %q listed before %q", previous.Name, current.Name)
			}
			if previous.Name == current.Name && previous.ID > current.ID {
				t.Errorf("same-name devices out of id order: %s before %s", previous.ID, current.ID)
			}
		}
		positions := map[string]int{}
		for i, item := range listed {
			if item.ID == second.ID || item.ID == third.ID || item.ID == first.ID {
				positions[item.Name] = i
			}
		}
		if _, ok := positions["Attic"]; !ok {
			t.Errorf("the Attic devices are missing from %v", listed)
		}
		if _, ok := positions["Kitchen"]; !ok {
			t.Errorf("the Kitchen device is missing from %v", listed)
		}
		for _, item := range listed {
			if item.Name == "" || item.CreatedAt == "" {
				t.Errorf("listed device %s lost its fields: %+v", item.ID, item)
			}
		}
	})

	t.Run("revoking removes the row", func(t *testing.T) {
		record, _ := mint(t, "Spare", "2026-01-01T00:00:00Z")
		if err := repo.DeleteDeviceToken(record.ID); err != nil {
			t.Fatalf("DeleteDeviceToken: %v", err)
		}
		if _, found, err := repo.DeviceTokenHash(record.ID); err != nil || found {
			t.Errorf("after revoking, lookup = found %v, err %v; want absent", found, err)
		}
		// Revoking twice is not an error: the operator is already where they
		// wanted to be, and the dashboard offers the button until it reloads.
		if err := repo.DeleteDeviceToken(record.ID); err != nil {
			t.Errorf("DeleteDeviceToken twice: %v", err)
		}
	})
}
