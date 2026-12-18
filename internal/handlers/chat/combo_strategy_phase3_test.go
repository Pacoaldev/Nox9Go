package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"nox9go/proxy/internal/db"
	"nox9go/proxy/internal/resilience"
	"nox9go/proxy/internal/routing"
)

func newAutoScoreRepo(t *testing.T) (*db.Repo, *sql.DB) {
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
		); CREATE TABLE requestDetails (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			provider TEXT,
			model TEXT,
			data TEXT NOT NULL DEFAULT '{}'
		)`); err != nil {
		t.Fatalf("create auto-score tables: %v", err)
	}
	return db.NewRepo(database), database
}

func seedRequestDetailTotalMs(t *testing.T, database *sql.DB, provider, model string, totalMs int) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"latency": map[string]any{"ttft": 1, "total": totalMs},
	})
	if err != nil {
		t.Fatalf("marshal request detail: %v", err)
	}
	if _, err := database.Exec(
		`INSERT INTO requestDetails (provider, model, data) VALUES (?, ?, ?)`,
		provider, model, string(payload),
	); err != nil {
		t.Fatalf("seed request detail: %v", err)
	}
}

// Auto-score models use ids the pricing tables do not price, so the cost
// factor stays neutral and every test isolates the factor it names.
var autoScoreModels = []string{"oa/zz-unpriced", "groq/zz-unpriced", "oc/zz-unpriced"}

func TestApplyComboStrategy_AutoScoreNeutral(t *testing.T) {
	t.Run("all absent telemetry keeps stored order", func(t *testing.T) {
		h := NewChatHandler(nil)
		got := h.ApplyComboStrategy("auto-score", autoScoreModels, "combo", 1)
		if !slices.Equal(got, autoScoreModels) {
			t.Errorf("auto-score all-neutral = %v, want stored order %v", got, autoScoreModels)
		}
		if len(got) > 0 && &got[0] == &autoScoreModels[0] {
			t.Error("auto-score returned same backing array, want a copy")
		}
	})

	t.Run("deterministic across repeated calls", func(t *testing.T) {
		h := NewChatHandler(nil)
		first := h.ApplyComboStrategy("auto-score", autoScoreModels, "combo", 1)
		for range 10 {
			if got := h.ApplyComboStrategy("auto-score", autoScoreModels, "combo", 1); !slices.Equal(got, first) {
				t.Fatalf("auto-score not deterministic: %v then %v", first, got)
			}
		}
	})

	t.Run("failed latency read is neutral", func(t *testing.T) {
		repo, database := newAutoScoreRepo(t)
		if err := database.Close(); err != nil {
			t.Fatalf("close database: %v", err)
		}
		h := NewChatHandler(repo)
		got := h.ApplyComboStrategy("auto-score", autoScoreModels, "combo", 1)
		if !slices.Equal(got, autoScoreModels) {
			t.Errorf("auto-score on failed read = %v, want stored order %v", got, autoScoreModels)
		}
	})

	t.Run("single and empty are unchanged", func(t *testing.T) {
		h := NewChatHandler(nil)
		one := []string{"oa/zz-unpriced"}
		if got := h.ApplyComboStrategy("auto-score", one, "combo", 1); !slices.Equal(got, one) {
			t.Errorf("auto-score single = %v, want %v", got, one)
		}
		if got := h.ApplyComboStrategy("auto-score", nil, "combo", 1); len(got) != 0 {
			t.Errorf("auto-score empty = %v, want empty", got)
		}
	})
}

func TestApplyComboStrategy_AutoScoreBreaker(t *testing.T) {
	h := NewChatHandler(nil)
	breaker := h.Breakers.For("openai", resilience.BreakerOptions{})
	for range 5 {
		breaker.RecordFailure()
	}
	if breaker.State() != resilience.StateOpen {
		t.Fatalf("openai breaker state = %q, want OPEN", breaker.State())
	}
	models := []string{"openai/zz-unpriced", "groq/zz-unpriced"}
	got := h.ApplyComboStrategy("auto-score", models, "combo", 1)
	want := []string{"groq/zz-unpriced", "openai/zz-unpriced"}
	if !slices.Equal(got, want) {
		t.Errorf("auto-score with OPEN breaker = %v, want %v", got, want)
	}
}

func TestApplyComboStrategy_AutoScoreLatency(t *testing.T) {
	repo, database := newAutoScoreRepo(t)
	seedRequestDetailTotalMs(t, database, "openai", "zz-unpriced", 1000)
	seedRequestDetailTotalMs(t, database, "groq", "zz-unpriced", 100)
	h := NewChatHandler(repo)
	models := []string{"openai/zz-unpriced", "groq/zz-unpriced"}
	got := h.ApplyComboStrategy("auto-score", models, "combo", 1)
	want := []string{"groq/zz-unpriced", "openai/zz-unpriced"}
	if !slices.Equal(got, want) {
		t.Errorf("auto-score latency = %v, want faster groq first %v", got, want)
	}
}

func TestApplyComboStrategy_AutoScoreQuota(t *testing.T) {
	repo, database := newAutoScoreRepo(t)
	seedQuotaProviderConnection(t, database, "conn-codex", "codex")
	seedQuotaProviderConnection(t, database, "conn-ag", "antigravity")
	seedCodexQuotaForTest(t, "conn-codex", CodexConnectionQuota{
		Session:    CodexQuotaWindow{RemainingPercentage: 0},
		HasSession: true,
	})
	seedAntigravityQuotaForTest(t, "conn-ag", "zz-unpriced", AntigravityModelQuota{
		RemainingPercentage: 100,
	})
	h := NewChatHandler(repo)
	models := []string{"codex/zz-unpriced", "antigravity/zz-unpriced"}
	got := h.ApplyComboStrategy("auto-score", models, "combo", 1)
	want := []string{"antigravity/zz-unpriced", "codex/zz-unpriced"}
	if !slices.Equal(got, want) {
		t.Errorf("auto-score quota = %v, want remaining-quota antigravity first %v", got, want)
	}
}

func TestApplyComboStrategy_AutoScoreSticky(t *testing.T) {
	h := NewChatHandler(nil)
	moved := false
	for _, key := range []string{"conv-1", "conv-2", "conv-3", "conv-4", "conv-5", "conv-6"} {
		got := h.applyComboStrategyForRequest(
			"auto-score", autoScoreModels, "", 1, true, context.Background(), key)
		want := routing.PickByRendezvous(key, autoScoreModels)
		if len(got) == 0 || got[0] != want {
			t.Errorf("key %q: auto-score head = %v, want sticky rendezvous pick %q", key, got, want)
		}
		if !slices.Equal(got, autoScoreModels) {
			moved = true
		}
	}
	if !moved {
		t.Error("auto-score sticky never moved a member across keys; sticky factor is not applied")
	}
}

// TestApplyComboStrategy_AutoUnchanged preserves the existing `auto`
// capability-switch strategy: the new 5-factor score lives under `auto-score`
// and must not take over the `auto` id.
func TestApplyComboStrategy_AutoUnchanged(t *testing.T) {
	h := NewChatHandler(nil)
	got := h.ApplyComboStrategy("auto", autoScoreModels, "combo", 1)
	if !slices.Equal(got, autoScoreModels) {
		t.Errorf("auto strategy = %v, want stored order %v", got, autoScoreModels)
	}
}

// TestOrderComboByAutoScore_UsesNowForOnlySticky keeps the clock out of the
// score: two dispatches a moment apart with no time-based telemetry agree.
func TestOrderComboByAutoScore_StableOverTime(t *testing.T) {
	h := NewChatHandler(nil)
	first := h.ApplyComboStrategy("auto-score", autoScoreModels, "combo", 1)
	time.Sleep(2 * time.Millisecond)
	second := h.ApplyComboStrategy("auto-score", autoScoreModels, "combo", 1)
	if !slices.Equal(first, second) {
		t.Errorf("auto-score changed over time: %v then %v", first, second)
	}
}
