package db

import (
	"encoding/json"
	"fmt"
	"sort"
)

// DeviceTokenScope is the kv scope paired device credentials live in.
//
// kv already exists on every install, so storing them there keeps the feature
// migration-free: an upgraded binary serves the panel without a schema step,
// the same shape blocked_ips uses.
const DeviceTokenScope = "device_tokens"

// DeviceToken is one paired device as the dashboard lists it. It never carries
// the token or its hash — the operator sees the token once, when it is created.
type DeviceToken struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
}

// storedDeviceToken is the kv value: what a request presenting this credential
// is compared against. Only the hash is kept.
type storedDeviceToken struct {
	Name      string `json:"name"`
	Hash      string `json:"hash"`
	CreatedAt string `json:"createdAt"`
}

// ListDeviceTokens returns every paired device, ordered by name then id so the
// dashboard renders a stable list across reloads.
func (r *Repo) ListDeviceTokens() ([]DeviceToken, error) {
	raw, err := r.GetKVScope(DeviceTokenScope)
	if err != nil {
		return nil, err
	}
	tokens := make([]DeviceToken, 0, len(raw))
	for id, value := range raw {
		var stored storedDeviceToken
		if err := json.Unmarshal([]byte(value), &stored); err != nil {
			// One unreadable row must not hide the rest of the list; it simply
			// stops naming a device, and the row can still be revoked by id.
			continue
		}
		tokens = append(tokens, DeviceToken{ID: id, Name: stored.Name, CreatedAt: stored.CreatedAt})
	}
	sort.Slice(tokens, func(i, j int) bool {
		if tokens[i].Name != tokens[j].Name {
			return tokens[i].Name < tokens[j].Name
		}
		return tokens[i].ID < tokens[j].ID
	})
	return tokens, nil
}

// DeviceTokenHash returns the stored hash for a credential ID.
func (r *Repo) DeviceTokenHash(id string) (hash string, found bool, err error) {
	raw, err := r.GetKVScope(DeviceTokenScope)
	if err != nil {
		return "", false, err
	}
	value, ok := raw[id]
	if !ok {
		return "", false, nil
	}
	var stored storedDeviceToken
	if err := json.Unmarshal([]byte(value), &stored); err != nil {
		return "", false, fmt.Errorf("decode device token %s: %w", id, err)
	}
	return stored.Hash, stored.Hash != "", nil
}

// SaveDeviceToken stores one credential. The caller owns the hash: the plaintext
// token never reaches this layer.
func (r *Repo) SaveDeviceToken(token DeviceToken, hash string) error {
	value, err := json.Marshal(storedDeviceToken{
		Name:      token.Name,
		Hash:      hash,
		CreatedAt: token.CreatedAt,
	})
	if err != nil {
		return fmt.Errorf("encode device token %s: %w", token.ID, err)
	}
	return r.SetKV(DeviceTokenScope, token.ID, string(value))
}

// DeleteDeviceToken revokes one credential. A revoked token is refused on its
// next request because validation reads this scope every time.
func (r *Repo) DeleteDeviceToken(id string) error {
	return r.DeleteKV(DeviceTokenScope, id)
}
