package chat

import (
	"database/sql"
	"math"
	"slices"
	"testing"
	"time"

	"nox9go/proxy/internal/db"
)

func newQuotaStrategyRepo(t *testing.T) (*db.Repo, *sql.DB) {
	t.Helper()
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open in-memory database: %v", err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.Exec(`CREATE TABLE providerConnections (
			id TEXT PRIMARY KEY,
			provider TEXT NOT NULL,
			authType TEXT,
			name TEXT,
			email TEXT,
			priority INTEGER,
			isActive INTEGER DEFAULT 1,
			data TEXT NOT NULL DEFAULT '{}',
			lastUsedAt TEXT,
			consecutiveUseCount INTEGER DEFAULT 0,
			createdAt TEXT NOT NULL,
			updatedAt TEXT NOT NULL
		); CREATE TABLE usageHistory (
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
		t.Fatalf("create quota strategy tables: %v", err)
	}
	return db.NewRepo(database), database
}

func seedQuotaProviderConnection(t *testing.T, database *sql.DB, id, provider string) {
	t.Helper()
	if _, err := database.Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt)
		 VALUES (?, ?, 'oauth', ?, 1, '{}', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		id, provider, id,
	); err != nil {
		t.Fatalf("seed provider connection %s: %v", id, err)
	}
}

func seedCodexQuotaForTest(t *testing.T, connID string, quota CodexConnectionQuota) {
	t.Helper()
	ClearCodexQuotaCache()
	t.Cleanup(ClearCodexQuotaCache)
	codexQuotaMu.Lock()
	codexQuotaCache[connID] = quota
	codexQuotaMu.Unlock()
}

func seedAntigravityQuotaForTest(t *testing.T, connID, model string, quota AntigravityModelQuota) {
	t.Helper()
	ClearAntigravityQuotaCache()
	t.Cleanup(ClearAntigravityQuotaCache)
	agQuotaMu.Lock()
	if agQuotaCache[connID] == nil {
		agQuotaCache[connID] = make(map[string]AntigravityModelQuota)
	}
	agQuotaCache[connID][model] = quota
	agQuotaMu.Unlock()
}

func TestQuotaStateForEntry_NeutralWhenNoTelemetry(t *testing.T) {
	t.Run("provider without quota telemetry is neutral", func(t *testing.T) {
		h := NewChatHandler(nil)
		state, ok := h.quotaStateForEntry("groq/model-c")
		if ok {
			t.Fatalf("quotaStateForEntry(groq) ok = true, want false; state = %+v", state)
		}
		if state.Session != nil || state.Weekly != nil {
			t.Errorf("quotaStateForEntry(groq) invented state: %+v", state)
		}
	})

	t.Run("nil repo is neutral, never an error", func(t *testing.T) {
		h := NewChatHandler(nil)
		state, ok := h.quotaStateForEntry("codex/model-a")
		if ok || state.Session != nil || state.Weekly != nil {
			t.Errorf("quotaStateForEntry(codex) with nil repo = (%+v, %v), want neutral", state, ok)
		}
	})

	t.Run("failed connection read is neutral", func(t *testing.T) {
		repo, database := newQuotaStrategyRepo(t)
		if err := database.Close(); err != nil {
			t.Fatalf("close database: %v", err)
		}
		h := NewChatHandler(repo)
		state, ok := h.quotaStateForEntry("codex/model-a")
		if ok || state.Session != nil || state.Weekly != nil {
			t.Errorf("quotaStateForEntry(codex) on failed read = (%+v, %v), want neutral", state, ok)
		}
	})

	t.Run("provider with telemetry but no cached reading is neutral", func(t *testing.T) {
		repo, database := newQuotaStrategyRepo(t)
		ClearCodexQuotaCache()
		seedQuotaProviderConnection(t, database, "conn-codex", "codex")
		h := NewChatHandler(repo)
		state, ok := h.quotaStateForEntry("codex/model-a")
		if ok || state.Session != nil || state.Weekly != nil {
			t.Errorf("quotaStateForEntry(codex) with empty cache = (%+v, %v), want neutral", state, ok)
		}
	})
}

func TestQuotaStateForEntry_MapsCachedTelemetry(t *testing.T) {
	repo, database := newQuotaStrategyRepo(t)
	seedQuotaProviderConnection(t, database, "conn-codex", "codex")
	sessionReset := time.Date(2026, 3, 1, 17, 0, 0, 0, time.UTC)
	weeklyReset := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	seedCodexQuotaForTest(t, "conn-codex", CodexConnectionQuota{
		Session:    CodexQuotaWindow{RemainingPercentage: 80, ResetAt: sessionReset},
		Weekly:     CodexQuotaWindow{RemainingPercentage: 40, ResetAt: weeklyReset},
		HasSession: true,
		HasWeekly:  true,
	})
	h := NewChatHandler(repo)

	state, ok := h.quotaStateForEntry("codex/model-a")
	if !ok {
		t.Fatal("quotaStateForEntry(codex) ok = false, want true")
	}
	if state.Session == nil || state.Weekly == nil {
		t.Fatalf("quotaStateForEntry(codex) = %+v, want both windows", state)
	}
	if math.Abs(state.Session.Remaining-0.8) > 1e-9 {
		t.Errorf("session remaining = %v, want 0.8", state.Session.Remaining)
	}
	if !state.Session.ResetAt.Equal(sessionReset) {
		t.Errorf("session resetAt = %v, want %v", state.Session.ResetAt, sessionReset)
	}
	if math.Abs(state.Weekly.Remaining-0.4) > 1e-9 {
		t.Errorf("weekly remaining = %v, want 0.4", state.Weekly.Remaining)
	}
	if !state.Weekly.ResetAt.Equal(weeklyReset) {
		t.Errorf("weekly resetAt = %v, want %v", state.Weekly.ResetAt, weeklyReset)
	}

	if _, ok := h.quotaStateForEntry("antigravity/model-a"); ok {
		t.Error("codex telemetry leaked into antigravity entry; want neutral")
	}
}

func TestQuotaStateForEntry_AntigravityModelQuota(t *testing.T) {
	repo, database := newQuotaStrategyRepo(t)
	seedQuotaProviderConnection(t, database, "conn-ag", "antigravity")
	resetAt := time.Date(2026, 3, 1, 17, 0, 0, 0, time.UTC)
	seedAntigravityQuotaForTest(t, "conn-ag", "gemini-x", AntigravityModelQuota{
		RemainingPercentage: 55,
		ResetAt:             resetAt,
	})
	h := NewChatHandler(repo)

	state, ok := h.quotaStateForEntry("antigravity/gemini-x")
	if !ok {
		t.Fatal("quotaStateForEntry(antigravity/gemini-x) ok = false, want true")
	}
	if state.Session == nil {
		t.Fatalf("quotaStateForEntry(antigravity) = %+v, want session window", state)
	}
	if math.Abs(state.Session.Remaining-0.55) > 1e-9 {
		t.Errorf("remaining = %v, want 0.55", state.Session.Remaining)
	}
	if !state.Session.ResetAt.Equal(resetAt) {
		t.Errorf("resetAt = %v, want %v", state.Session.ResetAt, resetAt)
	}

	if state, ok := h.quotaStateForEntry("antigravity/other-model"); ok || state.Session != nil {
		t.Errorf("quotaStateForEntry(antigravity/other-model) = (%+v, %v), want neutral", state, ok)
	}
}

func TestApplyComboStrategy_QuotaWeightedDispatch(t *testing.T) {
	models := []string{"codex/model-a", "antigravity/model-b"}

	t.Run("quota-weighted picks the candidate with remaining quota", func(t *testing.T) {
		repo, database := newQuotaStrategyRepo(t)
		seedQuotaProviderConnection(t, database, "conn-codex", "codex")
		seedQuotaProviderConnection(t, database, "conn-ag", "antigravity")
		seedCodexQuotaForTest(t, "conn-codex", CodexConnectionQuota{
			Session:    CodexQuotaWindow{RemainingPercentage: 0},
			HasSession: true,
		})
		seedAntigravityQuotaForTest(t, "conn-ag", "model-b", AntigravityModelQuota{
			RemainingPercentage: 100,
		})
		h := NewChatHandler(repo)
		got := h.ApplyComboStrategy("quota-weighted", models, "combo", 1)
		want := []string{"antigravity/model-b", "codex/model-a"}
		if !slices.Equal(got, want) {
			t.Errorf("quota-weighted = %v, want %v", got, want)
		}
	})

	t.Run("quota-weighted all-neutral keeps stored order", func(t *testing.T) {
		h := NewChatHandler(nil)
		got := h.ApplyComboStrategy("quota-weighted", models, "combo", 1)
		if !slices.Equal(got, models) {
			t.Errorf("quota-weighted all-neutral = %v, want unchanged %v", got, models)
		}
	})
}

func TestApplyComboStrategy_ResetAwareDispatch(t *testing.T) {
	models := []string{"antigravity/model-b", "codex/model-a"}
	now := time.Now().UTC()

	t.Run("reset-aware orders by window pressure", func(t *testing.T) {
		repo, database := newQuotaStrategyRepo(t)
		seedQuotaProviderConnection(t, database, "conn-codex", "codex")
		seedQuotaProviderConnection(t, database, "conn-ag", "antigravity")
		// Codex reset already passed, so its pressure is zero. Antigravity
		// is half spent with no reset instant, so the default 5h session
		// window gives 2.5h of pressure.
		seedCodexQuotaForTest(t, "conn-codex", CodexConnectionQuota{
			Session:    CodexQuotaWindow{RemainingPercentage: 0, ResetAt: now.Add(-time.Hour)},
			HasSession: true,
		})
		seedAntigravityQuotaForTest(t, "conn-ag", "model-b", AntigravityModelQuota{
			RemainingPercentage: 50,
		})
		h := NewChatHandler(repo)
		got := h.ApplyComboStrategy("reset-aware", models, "combo", 1)
		want := []string{"codex/model-a", "antigravity/model-b"}
		if !slices.Equal(got, want) {
			t.Errorf("reset-aware = %v, want %v", got, want)
		}
	})

	t.Run("reset-aware all-neutral keeps stored order", func(t *testing.T) {
		h := NewChatHandler(nil)
		got := h.ApplyComboStrategy("reset-aware", models, "combo", 1)
		if !slices.Equal(got, models) {
			t.Errorf("reset-aware all-neutral = %v, want unchanged %v", got, models)
		}
	})
}
