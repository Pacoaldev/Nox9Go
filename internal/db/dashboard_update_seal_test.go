package db

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nox9go/proxy/internal/vault"
)

// TestUpdateProviderConnectionSealsCredentials pins the dashboard edit path
// against a plaintext credential at rest. The edit modal writes through
// UpdateProviderConnection, and a session cookie pasted there grants account
// access: it must land in the sealed columns the way the create path already
// does, not sit readable in the data payload.
func TestUpdateProviderConnectionSealsCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.sqlite")
	database, cleanup := setupTestDBAt(t, path)
	defer cleanup()

	v, err := vault.New([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatalf("build vault: %v", err)
	}
	repo := NewRepo(database)
	repo.SetVault(v)

	const connID = "conn-edit-seal"
	const newKey = "sk-ant-rotated-plaintext"
	const cookie = "user_edit_path_session_token"
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := repo.RawDB().Exec(
		`INSERT INTO providerConnections
		 (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		 VALUES (?, 'cursor', 'apikey', 'edit path', 1, 1, ?, ?, ?)`,
		connID, `{"baseUrl":"https://api.cursor.com"}`, now, now,
	); err != nil {
		t.Fatalf("insert connection: %v", err)
	}

	edited := `{"baseUrl":"https://api.cursor.com","apiKey":"` + newKey +
		`","providerSpecificData":{"usageCookie":"` + cookie + `"}}`
	if err := repo.UpdateProviderConnection(connID, "edit path", nil, true, edited); err != nil {
		t.Fatalf("UpdateProviderConnection() = %v", err)
	}

	// Read the raw column: GetProviderConnectionByID hydrates secrets back into
	// the payload, so it cannot show what is actually at rest.
	var stored string
	if err := repo.RawDB().QueryRow(
		`SELECT data FROM providerConnections WHERE id = ?`, connID,
	).Scan(&stored); err != nil {
		t.Fatalf("read stored data: %v", err)
	}
	for name, secret := range map[string]string{"apiKey": newKey, "usageCookie": cookie} {
		if strings.Contains(stored, secret) {
			t.Errorf("%s is still plaintext after the update path wrote it: %s", name, stored)
		}
	}

	// Sealing must not lose the credential: the row still answers with it.
	conn, err := repo.GetProviderConnectionByID(connID)
	if err != nil || conn == nil {
		t.Fatalf("GetProviderConnectionByID() = %v, %v", conn, err)
	}
	if !strings.Contains(conn.Data, newKey) {
		t.Errorf("apiKey is gone after sealing: %s", conn.Data)
	}
	if !strings.Contains(conn.Data, cookie) {
		t.Errorf("usageCookie is gone after sealing: %s", conn.Data)
	}
}

// TestUpdateProviderConnectionWithoutDataKeepsFields pins the guard the seal
// added: a rename, a toggle or a priority change sends no data payload, and must
// still write every other field.
func TestUpdateProviderConnectionWithoutDataKeepsFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.sqlite")
	database, cleanup := setupTestDBAt(t, path)
	defer cleanup()
	repo := NewRepo(database)
	repo.SetVault(sealedVault(t))

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := repo.RawDB().Exec(
		`INSERT INTO providerConnections
		 (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		 VALUES ('c-nodata', 'cursor', 'apikey', 'old name', 3, 0, '{"note":"keep"}', ?, ?)`,
		now, now,
	); err != nil {
		t.Fatalf("insert connection: %v", err)
	}
	priority := 7
	if err := repo.UpdateProviderConnection("c-nodata", "renamed", &priority, true, ""); err != nil {
		t.Fatalf("UpdateProviderConnection() = %v", err)
	}
	var name string
	var prio, active int
	if err := repo.RawDB().QueryRow(
		`SELECT name, priority, isActive FROM providerConnections WHERE id = 'c-nodata'`,
	).Scan(&name, &prio, &active); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if name != "renamed" || prio != 7 || active != 1 {
		t.Errorf("name/priority/isActive = %q/%d/%d, want renamed/7/1", name, prio, active)
	}
}

// TestUpdateProviderConnectionWithoutVaultStoresVerbatim pins that an install
// that never initialized a vault is unchanged: no sealing, no error, the payload
// stored exactly as given.
func TestUpdateProviderConnectionWithoutVaultStoresVerbatim(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.sqlite")
	database, cleanup := setupTestDBAt(t, path)
	defer cleanup()
	repo := NewRepo(database)

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := repo.RawDB().Exec(
		`INSERT INTO providerConnections
		 (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		 VALUES ('c-novault', 'cursor', 'apikey', 'no vault', 1, 1, '{}', ?, ?)`,
		now, now,
	); err != nil {
		t.Fatalf("insert connection: %v", err)
	}
	payload := `{"apiKey":"sk-no-vault-plain"}`
	if err := repo.UpdateProviderConnection("c-novault", "no vault", nil, true, payload); err != nil {
		t.Fatalf("UpdateProviderConnection() = %v", err)
	}
	var stored string
	if err := repo.RawDB().QueryRow(
		`SELECT data FROM providerConnections WHERE id = 'c-novault'`,
	).Scan(&stored); err != nil {
		t.Fatalf("read stored data: %v", err)
	}
	if stored != payload {
		t.Errorf("stored = %s, want the payload verbatim on a vault-less install", stored)
	}
}
