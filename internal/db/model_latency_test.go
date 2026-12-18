package db

import (
	"database/sql"
	"testing"
)

func openModelLatencyMemoryRepo(t *testing.T) (*Repo, *sql.DB) {
	t.Helper()
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open in-memory database: %v", err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.Exec(`CREATE TABLE requestDetails (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		provider TEXT,
		model TEXT,
		data TEXT NOT NULL DEFAULT '{}'
	)`); err != nil {
		t.Fatalf("create requestDetails: %v", err)
	}
	return NewRepo(database), database
}

func seedRequestDetailLatency(t *testing.T, database *sql.DB, provider, model string, totalMs int) {
	t.Helper()
	payload := `{"latency":{"ttft":1,"total":` + latencyItoa(totalMs) + `}}`
	if _, err := database.Exec(
		`INSERT INTO requestDetails (provider, model, data) VALUES (?, ?, ?)`,
		provider, model, payload,
	); err != nil {
		t.Fatalf("seed request detail: %v", err)
	}
}

func latencyItoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

func TestGetModelLatency(t *testing.T) {
	t.Run("mean total latency per provider and model", func(t *testing.T) {
		repo, database := openModelLatencyMemoryRepo(t)
		seedRequestDetailLatency(t, database, "openai", "gpt-a", 100)
		seedRequestDetailLatency(t, database, "openai", "gpt-a", 300)
		seedRequestDetailLatency(t, database, "groq", "llama-b", 50)

		got, err := repo.GetModelLatency()
		if err != nil {
			t.Fatalf("GetModelLatency: %v", err)
		}
		type key struct{ provider, model string }
		means := map[key]int64{}
		samples := map[key]int64{}
		for _, agg := range got {
			means[key{agg.Provider, agg.Model}] = agg.TotalMs
			samples[key{agg.Provider, agg.Model}] = agg.Samples
		}
		if means[key{"openai", "gpt-a"}] != 200 {
			t.Errorf("openai/gpt-a mean = %d, want 200", means[key{"openai", "gpt-a"}])
		}
		if samples[key{"openai", "gpt-a"}] != 2 {
			t.Errorf("openai/gpt-a samples = %d, want 2", samples[key{"openai", "gpt-a"}])
		}
		if means[key{"groq", "llama-b"}] != 50 {
			t.Errorf("groq/llama-b mean = %d, want 50", means[key{"groq", "llama-b"}])
		}
	})

	t.Run("rows without a positive total are not observations", func(t *testing.T) {
		repo, database := openModelLatencyMemoryRepo(t)
		seedRequestDetailLatency(t, database, "openai", "gpt-a", 0)
		seedRequestDetailLatency(t, database, "openai", "gpt-a", 400)

		got, err := repo.GetModelLatency()
		if err != nil {
			t.Fatalf("GetModelLatency: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("GetModelLatency = %+v, want one row", got)
		}
		if got[0].TotalMs != 400 || got[0].Samples != 1 {
			t.Errorf("GetModelLatency = %+v, want mean 400 over 1 sample", got[0])
		}
	})

	t.Run("empty ring returns no rows", func(t *testing.T) {
		repo, _ := openModelLatencyMemoryRepo(t)
		got, err := repo.GetModelLatency()
		if err != nil {
			t.Fatalf("GetModelLatency: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("GetModelLatency = %+v, want empty", got)
		}
	})

	t.Run("failed read returns error", func(t *testing.T) {
		repo, database := openModelLatencyMemoryRepo(t)
		if err := database.Close(); err != nil {
			t.Fatalf("close database: %v", err)
		}
		if _, err := repo.GetModelLatency(); err == nil {
			t.Fatal("GetModelLatency on closed database = nil error, want error")
		}
	})

	t.Run("nil repo returns no rows", func(t *testing.T) {
		var repo *Repo
		got, err := repo.GetModelLatency()
		if err != nil {
			t.Fatalf("GetModelLatency: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("GetModelLatency = %+v, want empty", got)
		}
	})
}
