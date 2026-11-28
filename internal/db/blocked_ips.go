package db

import (
	json "encoding/json/v2"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"
)

// BlockedIPsScope is the kv scope holding the operator's denylist: one key per
// banned client address, canonicalized so two spellings of one address (an IPv6
// short form and its expanded form, or an IPv4-mapped IPv6 address) cannot
// coexist as two rows that disagree.
const BlockedIPsScope = "blocked_ips"

// BlockedIP is one banned client address.
type BlockedIP struct {
	IP        string `json:"ip"`
	Country   string `json:"country,omitempty"`
	Reason    string `json:"reason,omitempty"`
	BlockedAt string `json:"blockedAt"`
}

// CanonicalIP returns the canonical text form of one client address.
//
// The ban is stored under this spelling and every lookup goes through it, so a
// request from "2001:DB8:0:0:0:0:0:1", "2001:db8::1" or "::ffff:203.0.113.7"
// matches the row that banned the same peer.
func CanonicalIP(raw string) (string, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("blocked ip: %q is not an IP address: %w", raw, err)
	}
	return addr.Unmap().String(), nil
}

// ListBlockedIPs returns every banned address, ordered by address so the
// dashboard list does not shuffle between reads.
func (r *Repo) ListBlockedIPs() ([]BlockedIP, error) {
	entries, err := r.GetKVScope(BlockedIPsScope)
	if err != nil {
		return nil, err
	}
	out := make([]BlockedIP, 0, len(entries))
	for key, value := range entries {
		entry := BlockedIP{IP: key}
		// The key is the address the ban applies to; a value that cannot be read
		// leaves the address banned, which is the safe side of that failure.
		if value != "" {
			_ = json.Unmarshal([]byte(value), &entry)
			entry.IP = key
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out, nil
}

// BlockIP bans one address and returns the row it wrote. Blocking an address
// that is already banned replaces its country and reason; it is the same
// operator action repeated, not a second row.
func (r *Repo) BlockIP(ip, country, reason string) (BlockedIP, error) {
	canonical, err := CanonicalIP(ip)
	if err != nil {
		return BlockedIP{}, err
	}
	entry := BlockedIP{
		IP:        canonical,
		Country:   strings.TrimSpace(country),
		Reason:    strings.TrimSpace(reason),
		BlockedAt: time.Now().UTC().Format(time.RFC3339),
	}
	payload, err := json.Marshal(entry)
	if err != nil {
		return BlockedIP{}, fmt.Errorf("block ip %s: %w", canonical, err)
	}
	if err := r.SetKV(BlockedIPsScope, canonical, string(payload)); err != nil {
		return BlockedIP{}, err
	}
	return entry, nil
}

// UnblockIP lifts the ban on one address. Lifting a ban that was not there is
// not an error: the operator's intent holds either way.
func (r *Repo) UnblockIP(ip string) error {
	canonical, err := CanonicalIP(ip)
	if err != nil {
		return err
	}
	return r.DeleteKV(BlockedIPsScope, canonical)
}

// BlockedIPSet returns the denylist as a lookup set. Enforcement runs on every
// request, so it reads the set once and checks membership rather than asking the
// store per address.
func (r *Repo) BlockedIPSet() (map[string]struct{}, error) {
	entries, err := r.GetKVScope(BlockedIPsScope)
	if err != nil {
		return nil, err
	}
	set := make(map[string]struct{}, len(entries))
	for key := range entries {
		set[key] = struct{}{}
	}
	return set, nil
}

// IsIPBlocked reports whether one address is banned. It answers false for an
// address it cannot parse: an unparsable peer is not a stored ban, and refusing
// every malformed value would turn a bad header into an outage.
func (r *Repo) IsIPBlocked(ip string) (bool, error) {
	canonical, err := CanonicalIP(ip)
	if err != nil {
		return false, err
	}
	set, err := r.BlockedIPSet()
	if err != nil {
		return false, err
	}
	_, blocked := set[canonical]
	return blocked, nil
}
