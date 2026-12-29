//go:build integrationdiagnostic

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"PORT", "CORRECTION_ENABLED", "CRM_SOURCE", "SITE_SOURCE", "DB_TRANSPORT",
		"CRM_PATH", "SITE_PATH", "WEBHOOK_URL",
		"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME", "DB_SSLMODE",
		"SITE_DB_HOST", "SITE_DB_PORT", "SITE_DB_USER", "SITE_DB_PASSWORD", "SITE_DB_NAME", "SITE_DB_SSLMODE",
		"SITE_HOST", "SITE_PORT", "SITE_NAME", "SITE_USER", "SITE_PASSWORD",
		"OD_HOST", "OD_PORT", "OD_NAME", "OD_USER", "OD_PASSWORD",
		"DISCOVERY_ENABLED", "AUTO_LINK_ENABLED",
		"DISCOVERY_INTERVAL", "DISCOVERY_BATCH_SIZE", "DISCOVERY_MAX_BASELINE_IDS",
		"DISCOVERY_OVERLAP", "RECONCILIATION_INTERVAL", "WORKER_CONCURRENCY", "MAX_ATTEMPTS",
		"DISCOVERY_BACKOFF_BASE", "DISCOVERY_BACKOFF_MAX",
		"VERIFICATION_MAX_PAGES", "VERIFICATION_TIMEOUT", "VERIFICATION_MAX_AGE",
		"CASE_PROCESSING_TIMEOUT", "VERIFICATION_MAX_HTTP_ATTEMPTS",
		"VERIFICATION_COOLDOWN_BASE", "VERIFICATION_COOLDOWN_MAX",
		"VERIFICATION_PAGE_PAUSE", "VERIFICATION_PREDICATE_LIMIT",
		"DISCOVERY_LEASE", "DISCOVERY_TIMEOUT",
		"VERIFICATION_PROFILE_RULE_VERSION", "VERIFICATION_PROFILE_PREDICATE_VERSION",
		"VERIFICATION_PROFILE_CHARACTER_CLASSES", "VERIFICATION_PROFILE_FILTER_SUBSTRING",
		"VERIFICATION_PROFILE_FILTER_OR_LOGIC", "VERIFICATION_PROFILE_FILTER_CASE_INSENSITIVE",
		"VERIFICATION_PROFILE_FILTER_UNICODE_NORMALIZED", "VERIFICATION_PROFILE_FILTER_YO_EQUIVALENT",
		"VERIFICATION_PROFILE_FILTER_HYPHEN_LITERAL", "VERIFICATION_PROFILE_ENTITY_TYPE_ID",
		"VERIFICATION_PROFILE_FIELD_ID", "VERIFICATION_PROFILE_FIELD_TITLE",
		"VERIFICATION_PROFILE_FIELD_BIRTHDAY", "VERIFICATION_PROFILE_VISIBILITY",
		"VERIFICATION_PROFILE_VERIFIED_AT", "VERIFICATION_PROFILE_VALID_UNTIL",
		"VERIFICATION_PROFILE_REVIEW_CONDITION",
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func setValidProductionConfigEnv(t *testing.T) {
	t.Helper()
	for key, value := range map[string]string{
		"CRM_SOURCE":    "bitrix24",
		"SITE_SOURCE":   "postgres",
		"DB_TRANSPORT":  "production-direct",
		"WEBHOOK_URL":   bitrixLoopbackURL,
		"SITE_HOST":     "127.0.0.1",
		"SITE_PORT":     "6432",
		"SITE_NAME":     "synthetic",
		"SITE_USER":     "synthetic",
		"SITE_PASSWORD": "synthetic",
		"OD_HOST":       "127.0.0.1",
		"OD_PORT":       "15433",
		"OD_NAME":       "synthetic",
		"OD_USER":       "synthetic",
		"OD_PASSWORD":   "synthetic",
	} {
		t.Setenv(key, value)
	}
}

func TestConfigErrorReportedWithoutValues(t *testing.T) {
	clearConfigEnv(t)
	setValidProductionConfigEnv(t)
	t.Setenv("VERIFICATION_TIMEOUT", "18s")
	t.Setenv("CASE_PROCESSING_TIMEOUT", "60s")

	r, code := execute(context.Background(), []string{"--only", "bitrix"})
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if code != 2 || r.Overall != "BLOCKED" || r.Error != "INVALID_CONFIGURATION" {
		t.Fatalf("report = %+v, code = %d", r, code)
	}
	if r.Parameter != "" {
		t.Fatalf("parameter = %q, want empty", r.Parameter)
	}
	const want = "CASE_PROCESSING_TIMEOUT must be at least 2x VERIFICATION_TIMEOUT + 30s"
	if r.ConfigError != want {
		t.Fatalf("config_error = %q, want %q", r.ConfigError, want)
	}
	if payload["config_error"] != want {
		t.Fatalf("JSON config_error = %v", payload["config_error"])
	}
	if strings.Contains(string(raw), "18s") || strings.Contains(string(raw), "60s") {
		t.Fatalf("report exposes configuration values: %s", raw)
	}
}

func TestConfigErrorOmittedForValidConfiguration(t *testing.T) {
	clearConfigEnv(t)
	setValidProductionConfigEnv(t)

	r, code := execute(context.Background(), []string{"--only", "bitrix", "--input", filepath.Join(t.TempDir(), "missing.json")})
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if code != 2 || r.Overall != "BLOCKED" || r.Error != "INVALID_INPUT" {
		t.Fatalf("report = %+v, code = %d", r, code)
	}
	if _, ok := payload["config_error"]; ok {
		t.Fatalf("config_error present for valid configuration: %s", raw)
	}
}
