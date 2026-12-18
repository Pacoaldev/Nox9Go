package chat

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"nox9go/proxy/internal/db"
	"nox9go/proxy/internal/routing"
)

func newStrategyMemoryRepo(t *testing.T) (*db.Repo, *sql.DB) {
	t.Helper()
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open in-memory database: %v", err)
	}
	// In-memory SQLite belongs to the connection that created it; a second
	// pooled connection would see an empty database.
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	// Create only the tables under test: EnsureCoreSchema's backfill opens a
	// second connection while iterating rows, which deadlocks a one-connection
	// :memory: database.
	if _, err := database.Exec(`CREATE TABLE usageHistory (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		timestamp TEXT NOT NULL,
		provider TEXT,
		model TEXT
	); CREATE TABLE providerNodes (
		id TEXT PRIMARY KEY,
		type TEXT,
		name TEXT,
		data TEXT NOT NULL,
		createdAt TEXT NOT NULL,
		updatedAt TEXT NOT NULL
	)`); err != nil {
		t.Fatalf("create strategy tables: %v", err)
	}
	return db.NewRepo(database), database
}

func seedUsageRowsForProvider(t *testing.T, database *sql.DB, provider string, n int, at time.Time) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := database.Exec(
			`INSERT INTO usageHistory (timestamp, provider, model) VALUES (?, ?, ?)`,
			at.UTC().Format(time.RFC3339), provider, "m",
		); err != nil {
			t.Fatalf("seed usage row: %v", err)
		}
	}
}

func TestApplyComboStrategy_LKGP(t *testing.T) {
	now := time.Now().UTC()

	t.Run("ascending by provider usage count", func(t *testing.T) {
		repo, database := newStrategyMemoryRepo(t)
		seedUsageRowsForProvider(t, database, "openai", 5, now.Add(-10*time.Minute))
		seedUsageRowsForProvider(t, database, "opencode", 1, now.Add(-10*time.Minute))
		h := NewChatHandler(repo)
		models := []string{"oa/model-a", "oc/model-b", "groq/model-c"}
		got := h.ApplyComboStrategy("lkgp", models, "combo", 1)
		want := []string{"groq/model-c", "oc/model-b", "oa/model-a"}
		if !slices.Equal(got, want) {
			t.Errorf("lkgp = %v, want %v", got, want)
		}
	})

	t.Run("equal counts preserve stored order", func(t *testing.T) {
		repo, database := newStrategyMemoryRepo(t)
		seedUsageRowsForProvider(t, database, "openai", 2, now.Add(-10*time.Minute))
		seedUsageRowsForProvider(t, database, "groq", 2, now.Add(-10*time.Minute))
		seedUsageRowsForProvider(t, database, "opencode", 2, now.Add(-10*time.Minute))
		h := NewChatHandler(repo)
		models := []string{"oa/model-a", "groq/model-b", "oc/model-c"}
		got := h.ApplyComboStrategy("lkgp", models, "combo", 1)
		if !slices.Equal(got, models) {
			t.Errorf("lkgp = %v, want stored order %v", got, models)
		}
	})

	t.Run("failed usage read keeps stored order", func(t *testing.T) {
		repo, database := newStrategyMemoryRepo(t)
		if err := database.Close(); err != nil {
			t.Fatalf("close database: %v", err)
		}
		h := NewChatHandler(repo)
		models := []string{"oa/model-a", "oc/model-b", "groq/model-c"}
		got := h.ApplyComboStrategy("lkgp", models, "combo", 1)
		if !slices.Equal(got, models) {
			t.Errorf("lkgp on failed read = %v, want stored order %v", got, models)
		}
		if len(got) > 0 && &got[0] == &models[0] {
			t.Error("lkgp returned same backing array, want a copy")
		}
	})
}

func TestApplyComboStrategy_NewStrategyDispatch(t *testing.T) {
	models := []string{"oa/model-a", "oc/model-b", "groq/model-c"}

	t.Run("cache-optimized uses rendezvous key", func(t *testing.T) {
		h := NewChatHandler(nil)
		keys := []string{"conv-1", "conv-2", "conv-3", "conv-4", "conv-5", "conv-6"}
		moved := false
		for _, key := range keys {
			got := h.applyComboStrategyForRequest("cache-optimized", models, "", 1, true, context.Background(), key)
			want := routing.CacheOptimized(models, key)
			if !slices.Equal(got, want) {
				t.Errorf("key %q: got %v, want rendezvous %v", key, got, want)
			}
			if !slices.Equal(got, models) {
				moved = true
			}
		}
		if !moved {
			t.Error("cache-optimized never reordered for any key; dispatch may have ignored the strategy")
		}
	})

	t.Run("cache-optimized without key leaves order unchanged", func(t *testing.T) {
		h := NewChatHandler(nil)
		got := h.applyComboStrategy("cache-optimized", models, "", 1, true)
		if !slices.Equal(got, models) {
			t.Errorf("cache-optimized without key = %v, want unchanged", got)
		}
	})

	t.Run("lkgp dispatches to usage ordering", func(t *testing.T) {
		repo, database := newStrategyMemoryRepo(t)
		seedUsageRowsForProvider(t, database, "openai", 3, time.Now().UTC().Add(-10*time.Minute))
		h := NewChatHandler(repo)
		got := h.ApplyComboStrategy("lkgp", models, "combo", 1)
		want := []string{"oc/model-b", "groq/model-c", "oa/model-a"}
		if !slices.Equal(got, want) {
			t.Errorf("lkgp = %v, want %v", got, want)
		}
	})

	t.Run("capacity leaves order unchanged", func(t *testing.T) {
		h := NewChatHandler(nil)
		got := h.ApplyComboStrategy("capacity", models, "", 1)
		if !slices.Equal(got, models) {
			t.Errorf("capacity = %v, want unchanged", got)
		}
	})
}
