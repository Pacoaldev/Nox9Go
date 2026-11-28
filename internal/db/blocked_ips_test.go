package db

import (
	"testing"
)

func TestBlockIP_CanonicalizesEverySpellingOfOneAddress(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)

	if _, err := repo.BlockIP("2001:DB8:0:0:0:0:0:1", "NL", "scraper"); err != nil {
		t.Fatalf("BlockIP: %v", err)
	}

	// The short form, the expanded form and the IPv4-mapped form are one peer.
	for _, spelling := range []string{"2001:db8::1", "2001:DB8::1", "2001:0db8:0000:0000:0000:0000:0000:0001"} {
		blocked, err := repo.IsIPBlocked(spelling)
		if err != nil {
			t.Fatalf("IsIPBlocked(%q): %v", spelling, err)
		}
		if !blocked {
			t.Errorf("IsIPBlocked(%q) = false, want true for a banned address", spelling)
		}
	}

	entries, err := repo.ListBlockedIPs()
	if err != nil {
		t.Fatalf("ListBlockedIPs: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one ban, got %d: %+v", len(entries), entries)
	}
	if entries[0].IP != "2001:db8::1" {
		t.Errorf("stored ip = %q, want the canonical 2001:db8::1", entries[0].IP)
	}
	if entries[0].Country != "NL" || entries[0].Reason != "scraper" {
		t.Errorf("stored country/reason = %q/%q, want NL/scraper", entries[0].Country, entries[0].Reason)
	}
	if entries[0].BlockedAt == "" {
		t.Error("BlockedAt was not stamped")
	}
}

func TestBlockIP_RejectsWhatIsNotAnAddress(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)

	if _, err := repo.BlockIP("not-an-ip", "", ""); err == nil {
		t.Fatal("BlockIP accepted a value that is not an IP address")
	}
	entries, err := repo.ListBlockedIPs()
	if err != nil {
		t.Fatalf("ListBlockedIPs: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("a rejected ban wrote %d rows: %+v", len(entries), entries)
	}
	if blocked, _ := repo.IsIPBlocked("not-an-ip"); blocked {
		t.Error("IsIPBlocked reported an unparsable value as banned")
	}
}

func TestUnblockIP_LiftsTheBanAndIsIdempotent(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)

	if _, err := repo.BlockIP("203.0.113.7", "", ""); err != nil {
		t.Fatalf("BlockIP: %v", err)
	}
	if err := repo.UnblockIP("203.0.113.7"); err != nil {
		t.Fatalf("UnblockIP: %v", err)
	}
	if blocked, _ := repo.IsIPBlocked("203.0.113.7"); blocked {
		t.Error("the address is still banned after UnblockIP")
	}
	if err := repo.UnblockIP("203.0.113.7"); err != nil {
		t.Errorf("lifting a ban that is not there returned %v, want nil", err)
	}
}

func TestBlockedIPSet_KeysAreCanonical(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)

	if _, err := repo.BlockIP("203.0.113.7", "", ""); err != nil {
		t.Fatalf("BlockIP: %v", err)
	}
	set, err := repo.BlockedIPSet()
	if err != nil {
		t.Fatalf("BlockedIPSet: %v", err)
	}
	if _, ok := set["203.0.113.7"]; !ok {
		t.Fatalf("set %v does not carry the banned address", set)
	}
}
