package db

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func openUsageCountsMemoryRepo(t *testing.T) (*Repo, *sql.DB) {
	t.Helper()
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open in-memory database: %v", err)
	}
	// In-memory SQLite belongs to the connection that created it; a second
	// pooled connection would see an empty database.
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	// Create only the table under test: EnsureCoreSchema's backfill opens a
	// second connection while iterating rows, which deadlocks a one-connection
	// :memory: database.
	if _, err := database.Exec(`CREATE TABLE usageHistory (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		timestamp TEXT NOT NULL,
		provider TEXT,
		model TEXT
	)`); err != nil {
		t.Fatalf("create usageHistory: %v", err)
	}
	return NewRepo(database), database
}

func seedUsageCountRow(t *testing.T, database *sql.DB, at time.Time, provider string) {
	t.Helper()
	if _, err := database.Exec(
		`INSERT INTO usageHistory (timestamp, provider, model) VALUES (?, ?, ?)`,
		at.UTC().Format(time.RFC3339), provider, "m",
	); err != nil {
		t.Fatalf("seed usage row: %v", err)
	}
}

func TestProviderUsageCounts(t *testing.T) {
	now := time.Now().UTC()
	since := now.Add(-time.Hour).Format(time.RFC3339)

	t.Run("counts only rows since cutoff grouped by provider", func(t *testing.T) {
		repo, database := openUsageCountsMemoryRepo(t)
		seedUsageCountRow(t, database, now.Add(-10*time.Minute), "openai")
		seedUsageCountRow(t, database, now.Add(-20*time.Minute), "openai")
		seedUsageCountRow(t, database, now.Add(-30*time.Minute), "opencode")
		// Older than the window: must not count.
		seedUsageCountRow(t, database, now.Add(-2*time.Hour), "groq")

		got, err := repo.ProviderUsageCounts(context.Background(), since)
		if err != nil {
			t.Fatalf("ProviderUsageCounts: %v", err)
		}
		want := map[string]int{"openai": 2, "opencode": 1}
		if len(got) != len(want) {
			t.Fatalf("counts = %v, want %v", got, want)
		}
		for provider, count := range want {
			if got[provider] != count {
				t.Errorf("counts[%q] = %d, want %d", provider, got[provider], count)
			}
		}
	})

	t.Run("empty ledger returns empty map", func(t *testing.T) {
		repo, _ := openUsageCountsMemoryRepo(t)
		got, err := repo.ProviderUsageCounts(context.Background(), since)
		if err != nil {
			t.Fatalf("ProviderUsageCounts: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("counts = %v, want empty", got)
		}
	})

	t.Run("failed read returns error", func(t *testing.T) {
		repo, database := openUsageCountsMemoryRepo(t)
		if err := database.Close(); err != nil {
			t.Fatalf("close database: %v", err)
		}
		if _, err := repo.ProviderUsageCounts(context.Background(), since); err == nil {
			t.Fatal("ProviderUsageCounts on closed database = nil error, want error")
		}
	})

	t.Run("nil repo returns empty map", func(t *testing.T) {
		var repo *Repo
		got, err := repo.ProviderUsageCounts(context.Background(), since)
		if err != nil {
			t.Fatalf("ProviderUsageCounts: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("counts = %v, want empty", got)
		}
	})
}
