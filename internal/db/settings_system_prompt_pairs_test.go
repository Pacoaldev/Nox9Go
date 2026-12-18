package db

import (
	"slices"
	"testing"
)

func TestSettings_SystemPromptPairs(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)

	defaults := DefaultSettings()
	if len(defaults.SystemPromptPairs) != 0 {
		t.Errorf("default SystemPromptPairs = %v, want empty", defaults.SystemPromptPairs)
	}

	if err := repo.UpdateSettingsRaw(map[string]any{
		"systemPromptEnabled": true,
		"systemPromptPrefix":  "HEAD",
		"systemPromptPairs": []any{
			map[string]any{"user": "hi", "assistant": "hello"},
			map[string]any{"user": "again", "assistant": "sure"},
		},
	}); err != nil {
		t.Fatalf("UpdateSettingsRaw failed: %v", err)
	}

	settings, err := repo.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings failed: %v", err)
	}
	want := []SystemPromptPair{
		{User: "hi", Assistant: "hello"},
		{User: "again", Assistant: "sure"},
	}
	if !slices.Equal(settings.SystemPromptPairs, want) {
		t.Errorf("SystemPromptPairs = %+v, want %+v", settings.SystemPromptPairs, want)
	}
	if !settings.SystemPromptEnabled || settings.SystemPromptPrefix != "HEAD" {
		t.Errorf("system prompt fields clobbered: %+v", settings)
	}
}

func TestSettings_SystemPromptPairsLegacyAbsent(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)

	if err := repo.UpdateSettingsRaw(map[string]any{
		"systemPromptEnabled": true,
		"systemPromptPrefix":  "HEAD",
	}); err != nil {
		t.Fatalf("UpdateSettingsRaw failed: %v", err)
	}

	settings, err := repo.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings failed: %v", err)
	}
	if len(settings.SystemPromptPairs) != 0 {
		t.Errorf("SystemPromptPairs = %+v, want empty when key absent", settings.SystemPromptPairs)
	}
}
