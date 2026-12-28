package config

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
)

func TestMain(m *testing.M) {
	keys := []string{
		"DISCOVERY_ENABLED", "AUTO_LINK_ENABLED", "DISCOVERY_INTERVAL", "DISCOVERY_BATCH_SIZE", "DISCOVERY_MAX_BASELINE_IDS", "DISCOVERY_OVERLAP",
		"RECONCILIATION_INTERVAL", "WORKER_CONCURRENCY", "MAX_ATTEMPTS",
		"DISCOVERY_BACKOFF_BASE", "DISCOVERY_BACKOFF_MAX", "VERIFICATION_MAX_PAGES", "VERIFICATION_TIMEOUT", "VERIFICATION_MAX_AGE",
		"CASE_PROCESSING_TIMEOUT", "VERIFICATION_MAX_HTTP_ATTEMPTS", "VERIFICATION_COOLDOWN_BASE", "VERIFICATION_COOLDOWN_MAX",
		"VERIFICATION_PAGE_PAUSE", "VERIFICATION_PREDICATE_LIMIT",
		"DISCOVERY_LEASE", "DISCOVERY_TIMEOUT",
	}
	keys = append(keys, strictProfileEnvKeys...)
	for _, key := range keys {
		if err := os.Unsetenv(key); err != nil {
			fmt.Fprintf(os.Stderr, "unset %s: %v\n", key, err)
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}

func TestLoadSiteSource(t *testing.T) {
	t.Setenv("CRM_SOURCE", "csv")
	t.Setenv("DB_TRANSPORT", "")
	for _, key := range []string{"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME", "CRM_PATH", "SITE_PATH"} {
		t.Setenv(key, "synthetic")
	}
	siteKeys := []string{"SITE_DB_HOST", "SITE_DB_PORT", "SITE_DB_USER", "SITE_DB_PASSWORD", "SITE_DB_NAME", "SITE_DB_SSLMODE"}
	for _, key := range append(siteKeys, "SITE_SOURCE") {
		t.Setenv(key, "")
	}
	cfg, err := Load()
	if err != nil || cfg.SiteSource != SiteCSV || cfg.CSV.SitePath != "synthetic" || cfg.SiteDB != (DBConfig{}) {
		t.Fatalf("default CSV settings: %v", err)
	}
	t.Setenv("SITE_PATH", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "SITE_PATH") || strings.Contains(err.Error(), "SITE_DB_") {
		t.Fatalf("CSV validation: %v", err)
	}
	t.Setenv("SITE_SOURCE", SitePostgres)
	if _, err := Load(); err == nil {
		t.Fatal("missing site DB configuration accepted")
	} else {
		for _, key := range siteKeys {
			if !strings.Contains(err.Error(), key) {
				t.Errorf("missing error for %s", key)
			}
		}
		if strings.Contains(err.Error(), "SITE_PATH") {
			t.Error("postgres should not require SITE_PATH")
		}
	}
	for _, key := range siteKeys {
		t.Setenv(key, "site-synthetic")
	}
	cfg, err = Load()
	if err != nil || cfg.SiteSource != SitePostgres || cfg.SiteDB.Host != "site-synthetic" || cfg.DB.Host != "synthetic" {
		t.Fatalf("postgres settings: %v", err)
	}
	t.Setenv("SITE_SOURCE", "unknown")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "SITE_SOURCE") {
		t.Fatalf("source validation: %v", err)
	}
}

func TestLoadCRMSource(t *testing.T) {
	for _, key := range []string{"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME", "CRM_PATH", "SITE_PATH"} {
		t.Setenv(key, "synthetic")
	}
	t.Setenv("SITE_SOURCE", "csv")
	t.Setenv("DB_TRANSPORT", "direct")
	t.Setenv("WEBHOOK_URL", "invalid")
	for _, source := range []string{"", "csv"} {
		t.Setenv("CRM_SOURCE", source)
		cfg, err := Load()
		if err != nil || cfg.CRMSource != CRMCSV || cfg.CSV.CRMPath != "synthetic" || cfg.Bitrix24WebhookURL != "" {
			t.Fatalf("CSV selection: %v", err)
		}
	}
	t.Setenv("CRM_PATH", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "CRM_PATH") {
		t.Fatal("missing CRM_PATH accepted")
	}
	t.Setenv("CRM_SOURCE", "invalid")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "CRM_SOURCE") {
		t.Fatal("invalid CRM_SOURCE accepted")
	}
	t.Setenv("CRM_SOURCE", "bitrix24")
	t.Setenv("WEBHOOK_URL", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "WEBHOOK_URL") {
		t.Fatal("missing webhook accepted")
	}
	t.Setenv("WEBHOOK_URL", "https://example.invalid/rest/1/synthetic/")
	cfg, err := Load()
	if err != nil || cfg.CRMSource != CRMBitrix24 || cfg.CSV.CRMPath != "" || cfg.Bitrix24WebhookURL == "" {
		t.Fatalf("Bitrix selection: %v", err)
	}
}

func TestWebhookURLValidation(t *testing.T) {
	for _, raw := range []string{"https://example.invalid/rest/1/synthetic/", "http://127.0.0.1:1234/", "http://[::1]:1234/"} {
		if err := ValidateBitrix24WebhookURL(raw); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{
		"http://localhost/", "http://192.0.2.1/", "http://127.0.0.1", "http://127.0.0.1//", "http://127.0.0.1/./",
		"http://127.0.0.1:0/", "http://127.0.0.1:65536/", "http://127.0.0.1:/", "http://127.0.0.1:bad/",
		"http://synthetic@127.0.0.1/", "http://127.0.0.1/?", "http://127.0.0.1/#", "https:///rest/1/synthetic/", "https://synthetic@example.invalid/rest/1/synthetic/",
		"https://example.invalid/rest/1/synthetic/?", "https://example.invalid/rest/1/synthetic/#",
		"https://example.invalid/rest/api/synthetic/", "https://example.invalid/rest/0/synthetic/",
		"https://example.invalid/rest/-1/synthetic/", "https://example.invalid/rest/1/%73ynthetic/",
		"https://example.invalid/rest/1/synthetic", "https://example.invalid/rest/1//",
		"https://example.invalid/rest/1/../", "https://example.invalid/rest/1/./",
		"https://example.invalid/rest/1/synthetic/extra/", "https://example.invalid/rest/1/syn thetic/",
	} {
		if err := ValidateBitrix24WebhookURL(raw); err == nil || strings.Contains(err.Error(), raw) || strings.Contains(err.Error(), "synthetic") {
			t.Fatal("expected safe validation error")
		}
	}
}

func TestLoadProduction(t *testing.T) {
	t.Setenv("DB_TRANSPORT", TransportProduction)
	t.Setenv("SITE_SOURCE", SitePostgres)
	t.Setenv("CRM_SOURCE", CRMBitrix24)
	keys := map[string]string{
		"WEBHOOK_URL": "https://example.invalid/rest/1/synthetic/",
		"SITE_HOST":   "site.example.invalid", "SITE_PORT": "1234", "SITE_NAME": "synthetic-site", "SITE_USER": "site-role", "SITE_PASSWORD": "site-marker",
		"OD_HOST": "::1", "OD_PORT": "4321", "OD_NAME": "synthetic-od", "OD_USER": "od-role", "OD_PASSWORD": "od-marker",
	}
	for key, value := range keys {
		t.Setenv(key, value)
	}
	for _, prefix := range []string{"DB_", "SITE_DB_"} {
		for _, suffix := range []string{"HOST", "PORT", "NAME", "USER", "PASSWORD", "SSLMODE"} {
			t.Setenv(prefix+suffix, "legacy-marker")
		}
	}
	cfg, err := Load()
	if err != nil || cfg.Bitrix24WebhookURL != keys["WEBHOOK_URL"] ||
		cfg.SiteDB != (DBConfig{Host: keys["SITE_HOST"], Port: keys["SITE_PORT"], Name: keys["SITE_NAME"], User: keys["SITE_USER"], Password: keys["SITE_PASSWORD"], SSLMode: "disable"}) ||
		cfg.DB != (DBConfig{Host: keys["OD_HOST"], Port: keys["OD_PORT"], Name: keys["OD_NAME"], User: keys["OD_USER"], Password: keys["OD_PASSWORD"], SSLMode: "disable"}) {
		t.Fatalf("production config mismatch: %v", err)
	}
	for key := range keys {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "")
			check := func() {
				t.Helper()
				if _, err := Load(); err == nil || err.Error() != key+" is required" {
					t.Fatalf("required variable %s: %v", key, err)
				}
			}
			check()
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
			check()
		})
	}
	for _, key := range []string{"SITE_SOURCE", "CRM_SOURCE"} {
		t.Run(key+"_incompatible", func(t *testing.T) {
			t.Setenv(key, "csv")
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("invalid selector: %v", err)
			}
		})
	}
	const (
		invalidHost = "OD_HOST must be a DNS name or IP address"
		invalidPort = "SITE_PORT must be a decimal port from 1 to 65535"
	)
	for _, tc := range []struct {
		key, value string
		wantErr    string
	}{
		{"OD_HOST", "192.0.2.1", ""},
		{"OD_HOST", "localhost", ""},
		{"OD_HOST", "2001:db8::1", ""},
		{"OD_HOST", "host-marker.example.invalid:5432", invalidHost},
		{"OD_HOST", "postgres://host-marker.example.invalid", invalidHost},
		{"OD_HOST", "host-marker.example.invalid,other.example.invalid", invalidHost},
		{"OD_HOST", " host-marker.example.invalid", invalidHost},
		{"OD_HOST", "host-marker.example.invalid ", invalidHost},
		{"OD_HOST", "[::1]", invalidHost},
		{"SITE_PORT", "1", ""},
		{"SITE_PORT", "65535", ""},
		{"SITE_PORT", " 1", invalidPort},
		{"SITE_PORT", "1 ", invalidPort},
		{"SITE_PORT", "+1", invalidPort},
		{"SITE_PORT", "-1", invalidPort},
		{"SITE_PORT", "port-marker", invalidPort},
		{"SITE_PORT", "0", invalidPort},
		{"SITE_PORT", "65536", invalidPort},
	} {
		t.Run(tc.key+"/"+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			_, err := Load()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected validation error: %v", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("validation error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func setDirectCSVEnv(t *testing.T) {
	t.Helper()
	t.Setenv("CRM_SOURCE", CRMCSV)
	t.Setenv("SITE_SOURCE", SiteCSV)
	t.Setenv("DB_TRANSPORT", TransportDirect)
	for _, key := range []string{"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME", "CRM_PATH", "SITE_PATH"} {
		t.Setenv(key, "synthetic")
	}
}

func setDirectPostgresEnv(t *testing.T) {
	t.Helper()
	t.Setenv("CRM_SOURCE", CRMCSV)
	t.Setenv("SITE_SOURCE", SitePostgres)
	t.Setenv("DB_TRANSPORT", TransportDirect)
	for _, key := range []string{"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME", "CRM_PATH"} {
		t.Setenv(key, "synthetic")
	}
	for _, key := range []string{"SITE_DB_HOST", "SITE_DB_PORT", "SITE_DB_USER", "SITE_DB_PASSWORD", "SITE_DB_NAME", "SITE_DB_SSLMODE"} {
		t.Setenv(key, "synthetic")
	}
}

func setProductionEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DB_TRANSPORT", TransportProduction)
	t.Setenv("SITE_SOURCE", SitePostgres)
	t.Setenv("CRM_SOURCE", CRMBitrix24)
	keys := map[string]string{
		"WEBHOOK_URL": "https://example.invalid/rest/1/synthetic/",
		"SITE_HOST":   "site.example.invalid", "SITE_PORT": "1234", "SITE_NAME": "synthetic-site", "SITE_USER": "site-role", "SITE_PASSWORD": "site-marker",
		"OD_HOST": "::1", "OD_PORT": "4321", "OD_NAME": "synthetic-od", "OD_USER": "od-role", "OD_PASSWORD": "od-marker",
	}
	for key, value := range keys {
		t.Setenv(key, value)
	}
}

func TestDiscoveryDefaults(t *testing.T) {
	setDirectCSVEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("default discovery config: %v", err)
	}
	want := DiscoveryConfig{
		Interval:                    5 * time.Minute,
		BatchSize:                   100,
		MaxBaselineIDs:              500000,
		Overlap:                     24 * time.Hour,
		ReconciliationInterval:      24 * time.Hour,
		WorkerConcurrency:           1,
		MaxAttempts:                 3,
		BackoffBase:                 5 * time.Minute,
		BackoffMax:                  20 * time.Minute,
		VerificationMaxPages:        20,
		VerificationTimeout:         15 * time.Second,
		VerificationMaxAge:          60 * time.Second,
		CaseProcessingTimeout:       60 * time.Second,
		VerificationMaxHTTPAttempts: 24,
		VerificationCooldownBase:    60 * time.Second,
		VerificationCooldownMax:     5 * time.Minute,
		VerificationPagePause:       500 * time.Millisecond,
		VerificationPredicateLimit:  16,
		Lease:                       2 * time.Minute,
		Timeout:                     30 * time.Second,
	}
	if cfg.Discovery != want {
		t.Fatalf("discovery defaults = %+v, want %+v", cfg.Discovery, want)
	}
	if cfg.StrictProfile != nil {
		t.Fatalf("default strict profile = %+v, want nil", cfg.StrictProfile)
	}
}

func TestDiscoveryOverrides(t *testing.T) {
	setDirectPostgresEnv(t)
	t.Setenv("DISCOVERY_ENABLED", "true")
	t.Setenv("DISCOVERY_INTERVAL", "15s")
	t.Setenv("DISCOVERY_BATCH_SIZE", "1000")
	t.Setenv("DISCOVERY_MAX_BASELINE_IDS", "250000")
	t.Setenv("DISCOVERY_OVERLAP", "48h")
	t.Setenv("RECONCILIATION_INTERVAL", "12h")
	t.Setenv("WORKER_CONCURRENCY", "8")
	t.Setenv("MAX_ATTEMPTS", "10")
	t.Setenv("DISCOVERY_BACKOFF_BASE", "1m")
	t.Setenv("DISCOVERY_BACKOFF_MAX", "10m")
	t.Setenv("VERIFICATION_MAX_PAGES", "100")
	t.Setenv("VERIFICATION_TIMEOUT", "25s")
	t.Setenv("VERIFICATION_MAX_AGE", "45s")
	t.Setenv("CASE_PROCESSING_TIMEOUT", "90s")
	t.Setenv("VERIFICATION_MAX_HTTP_ATTEMPTS", "50")
	t.Setenv("VERIFICATION_COOLDOWN_BASE", "30s")
	t.Setenv("VERIFICATION_COOLDOWN_MAX", "2m")
	t.Setenv("VERIFICATION_PAGE_PAUSE", "250ms")
	t.Setenv("VERIFICATION_PREDICATE_LIMIT", "32")
	t.Setenv("DISCOVERY_LEASE", "5m")
	t.Setenv("DISCOVERY_TIMEOUT", "45s")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("custom discovery config: %v", err)
	}
	want := DiscoveryConfig{
		Enabled:                     true,
		Interval:                    15 * time.Second,
		BatchSize:                   1000,
		MaxBaselineIDs:              250000,
		Overlap:                     48 * time.Hour,
		ReconciliationInterval:      12 * time.Hour,
		WorkerConcurrency:           8,
		MaxAttempts:                 10,
		BackoffBase:                 time.Minute,
		BackoffMax:                  10 * time.Minute,
		VerificationMaxPages:        100,
		VerificationTimeout:         25 * time.Second,
		VerificationMaxAge:          45 * time.Second,
		CaseProcessingTimeout:       90 * time.Second,
		VerificationMaxHTTPAttempts: 50,
		VerificationCooldownBase:    30 * time.Second,
		VerificationCooldownMax:     2 * time.Minute,
		VerificationPagePause:       250 * time.Millisecond,
		VerificationPredicateLimit:  32,
		Lease:                       5 * time.Minute,
		Timeout:                     45 * time.Second,
	}
	if cfg.Discovery != want {
		t.Fatalf("discovery overrides = %+v, want %+v", cfg.Discovery, want)
	}
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"1", 1},
		{"10000000", 10000000},
	} {
		t.Run("max_baseline_ids="+tc.raw, func(t *testing.T) {
			t.Setenv("DISCOVERY_MAX_BASELINE_IDS", tc.raw)
			cfg, err := Load()
			if err != nil || cfg.Discovery.MaxBaselineIDs != tc.want {
				t.Fatalf("max baseline ids = %d, err = %v, want %d", cfg.Discovery.MaxBaselineIDs, err, tc.want)
			}
		})
	}
}

func TestDiscoveryInvalidValues(t *testing.T) {
	cases := []struct {
		key, value string
	}{
		{"DISCOVERY_ENABLED", "maybe"},
		{"DISCOVERY_ENABLED", "TRUE"},
		{"DISCOVERY_ENABLED", ""},
		{"DISCOVERY_ENABLED", "1"},
		{"DISCOVERY_ENABLED", "maybe-marker"},
		{"DISCOVERY_INTERVAL", "bad-marker"},
		{"DISCOVERY_INTERVAL", "0"},
		{"DISCOVERY_INTERVAL", "0s"},
		{"DISCOVERY_INTERVAL", "-5m"},
		{"DISCOVERY_BATCH_SIZE", "bad-marker"},
		{"DISCOVERY_BATCH_SIZE", "0"},
		{"DISCOVERY_BATCH_SIZE", "-1"},
		{"DISCOVERY_BATCH_SIZE", "1001"},
		{"DISCOVERY_MAX_BASELINE_IDS", "bad-marker"},
		{"DISCOVERY_MAX_BASELINE_IDS", "0"},
		{"DISCOVERY_MAX_BASELINE_IDS", "-1"},
		{"DISCOVERY_MAX_BASELINE_IDS", "10000001"},
		{"DISCOVERY_OVERLAP", "bad-marker"},
		{"DISCOVERY_OVERLAP", "0"},
		{"DISCOVERY_OVERLAP", "-24h"},
		{"RECONCILIATION_INTERVAL", "bad-marker"},
		{"RECONCILIATION_INTERVAL", "0"},
		{"RECONCILIATION_INTERVAL", "-24h"},
		{"WORKER_CONCURRENCY", "bad-marker"},
		{"WORKER_CONCURRENCY", "0"},
		{"WORKER_CONCURRENCY", "-1"},
		{"WORKER_CONCURRENCY", "9"},
		{"MAX_ATTEMPTS", "bad-marker"},
		{"MAX_ATTEMPTS", "0"},
		{"MAX_ATTEMPTS", "-1"},
		{"MAX_ATTEMPTS", "11"},
		{"DISCOVERY_BACKOFF_BASE", "bad-marker"},
		{"DISCOVERY_BACKOFF_BASE", "0"},
		{"DISCOVERY_BACKOFF_BASE", "-5m"},
		{"DISCOVERY_BACKOFF_MAX", "bad-marker"},
		{"DISCOVERY_BACKOFF_MAX", "0"},
		{"DISCOVERY_BACKOFF_MAX", "-20m"},
		{"VERIFICATION_MAX_PAGES", "bad-marker"},
		{"VERIFICATION_MAX_PAGES", "0"},
		{"VERIFICATION_MAX_PAGES", "-1"},
		{"VERIFICATION_MAX_PAGES", "101"},
		{"VERIFICATION_TIMEOUT", "bad-marker"},
		{"VERIFICATION_TIMEOUT", "0"},
		{"VERIFICATION_TIMEOUT", "-15s"},
		{"VERIFICATION_MAX_AGE", "bad-marker"},
		{"VERIFICATION_MAX_AGE", "0"},
		{"VERIFICATION_MAX_AGE", "-60s"},
		{"CASE_PROCESSING_TIMEOUT", "bad-marker"},
		{"CASE_PROCESSING_TIMEOUT", "0"},
		{"CASE_PROCESSING_TIMEOUT", "-60s"},
		{"VERIFICATION_MAX_HTTP_ATTEMPTS", "bad-marker"},
		{"VERIFICATION_MAX_HTTP_ATTEMPTS", "0"},
		{"VERIFICATION_MAX_HTTP_ATTEMPTS", "-1"},
		{"VERIFICATION_MAX_HTTP_ATTEMPTS", "1001"},
		{"VERIFICATION_COOLDOWN_BASE", "bad-marker"},
		{"VERIFICATION_COOLDOWN_BASE", "0"},
		{"VERIFICATION_COOLDOWN_BASE", "-60s"},
		{"VERIFICATION_COOLDOWN_MAX", "bad-marker"},
		{"VERIFICATION_COOLDOWN_MAX", "0"},
		{"VERIFICATION_COOLDOWN_MAX", "-5m"},
		{"VERIFICATION_PAGE_PAUSE", "bad-marker"},
		{"VERIFICATION_PAGE_PAUSE", "-500ms"},
		{"VERIFICATION_PREDICATE_LIMIT", "bad-marker"},
		{"VERIFICATION_PREDICATE_LIMIT", "0"},
		{"VERIFICATION_PREDICATE_LIMIT", "-1"},
		{"VERIFICATION_PREDICATE_LIMIT", "129"},
		{"DISCOVERY_LEASE", "bad-marker"},
		{"DISCOVERY_LEASE", "0"},
		{"DISCOVERY_LEASE", "-2m"},
		{"DISCOVERY_TIMEOUT", "bad-marker"},
		{"DISCOVERY_TIMEOUT", "0"},
		{"DISCOVERY_TIMEOUT", "-30s"},
	}
	for _, tc := range cases {
		t.Run(tc.key+"/"+tc.value, func(t *testing.T) {
			setDirectCSVEnv(t)
			t.Setenv(tc.key, tc.value)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("invalid %s accepted: %v", tc.key, err)
			}
			if strings.Contains(err.Error(), "marker") {
				t.Fatalf("error leaks value: %v", err)
			}
		})
	}
}

func TestDiscoveryInvalidValueHasNoInvariantError(t *testing.T) {
	for _, tc := range []struct {
		key, value, wantErr, invariant string
	}{
		{"DISCOVERY_OVERLAP", "bad-marker", "DISCOVERY_OVERLAP must be a positive duration", "DISCOVERY_OVERLAP must be at least DISCOVERY_INTERVAL"},
		{"DISCOVERY_LEASE", "bad-marker", "DISCOVERY_LEASE must be a positive duration", "DISCOVERY_LEASE must exceed DISCOVERY_TIMEOUT"},
		{"DISCOVERY_LEASE", "bad-marker", "DISCOVERY_LEASE must be a positive duration", "DISCOVERY_LEASE must exceed CASE_PROCESSING_TIMEOUT"},
		{"CASE_PROCESSING_TIMEOUT", "bad-marker", "CASE_PROCESSING_TIMEOUT must be a positive duration", "CASE_PROCESSING_TIMEOUT must be at least"},
		{"VERIFICATION_MAX_AGE", "bad-marker", "VERIFICATION_MAX_AGE must be a positive duration", "VERIFICATION_MAX_AGE must not exceed 60s"},
		{"VERIFICATION_COOLDOWN_BASE", "bad-marker", "VERIFICATION_COOLDOWN_BASE must be a positive duration", "VERIFICATION_COOLDOWN_BASE must not exceed"},
		{"VERIFICATION_COOLDOWN_MAX", "bad-marker", "VERIFICATION_COOLDOWN_MAX must be a positive duration", "VERIFICATION_COOLDOWN_BASE must not exceed"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			setDirectCSVEnv(t)
			t.Setenv(tc.key, tc.value)
			_, err := Load()
			if err == nil || err.Error() != tc.wantErr || strings.Contains(err.Error(), tc.invariant) {
				t.Fatalf("invalid %s error = %v, want %q without invariant", tc.key, err, tc.wantErr)
			}
		})
	}
}

func TestDiscoveryInvariantsApplyWhenDisabled(t *testing.T) {
	setDirectCSVEnv(t)
	t.Setenv("DISCOVERY_ENABLED", "false")
	t.Setenv("DISCOVERY_INTERVAL", "5m")
	t.Setenv("DISCOVERY_OVERLAP", "4m")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DISCOVERY_OVERLAP must be at least DISCOVERY_INTERVAL") {
		t.Fatalf("disabled discovery invariant error = %v", err)
	}
}

func TestDiscoveryBackoffOrder(t *testing.T) {
	setDirectCSVEnv(t)
	t.Setenv("DISCOVERY_BACKOFF_BASE", "20m")
	t.Setenv("DISCOVERY_BACKOFF_MAX", "5m")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "DISCOVERY_BACKOFF_BASE") || !strings.Contains(err.Error(), "DISCOVERY_BACKOFF_MAX") {
		t.Fatalf("backoff order validation: %v", err)
	}
	t.Setenv("DISCOVERY_BACKOFF_BASE", "5m")
	t.Setenv("DISCOVERY_BACKOFF_MAX", "5m")
	if _, err := Load(); err != nil {
		t.Fatalf("equal backoff bounds rejected: %v", err)
	}
}

func TestDiscoveryParameterInvariants(t *testing.T) {
	t.Run("lease must exceed timeout", func(t *testing.T) {
		setDirectCSVEnv(t)
		t.Setenv("DISCOVERY_TIMEOUT", "90s")
		t.Setenv("DISCOVERY_LEASE", "90s")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DISCOVERY_LEASE must exceed DISCOVERY_TIMEOUT") {
			t.Fatalf("equal lease and timeout accepted: %v", err)
		}
		t.Setenv("DISCOVERY_LEASE", "91s")
		if _, err := Load(); err != nil {
			t.Fatalf("lease exceeding timeout rejected: %v", err)
		}
	})
	t.Run("lease must exceed case processing timeout", func(t *testing.T) {
		setDirectCSVEnv(t)
		t.Setenv("DISCOVERY_TIMEOUT", "30s")
		t.Setenv("CASE_PROCESSING_TIMEOUT", "60s")
		t.Setenv("DISCOVERY_LEASE", "60s")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DISCOVERY_LEASE must exceed CASE_PROCESSING_TIMEOUT") {
			t.Fatalf("equal lease and case timeout accepted: %v", err)
		}
		t.Setenv("DISCOVERY_LEASE", "61s")
		if _, err := Load(); err != nil {
			t.Fatalf("lease exceeding case timeout rejected: %v", err)
		}
	})
	t.Run("case processing timeout must cover verification timeout", func(t *testing.T) {
		setDirectCSVEnv(t)
		t.Setenv("VERIFICATION_TIMEOUT", "25s")
		if _, err := Load(); err == nil ||
			!strings.Contains(err.Error(), "CASE_PROCESSING_TIMEOUT") || !strings.Contains(err.Error(), "VERIFICATION_TIMEOUT") {
			t.Fatalf("default case timeout below 2*verification+30s accepted: %v", err)
		}
		t.Setenv("CASE_PROCESSING_TIMEOUT", "79s")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "CASE_PROCESSING_TIMEOUT") {
			t.Fatalf("case timeout just below boundary accepted: %v", err)
		}
		t.Setenv("CASE_PROCESSING_TIMEOUT", "80s")
		if _, err := Load(); err != nil {
			t.Fatalf("case timeout at boundary rejected: %v", err)
		}
	})
	t.Run("case processing timeout overflow and boundaries", func(t *testing.T) {
		setDirectCSVEnv(t)
		t.Setenv("VERIFICATION_TIMEOUT", "1281024h")
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "CASE_PROCESSING_TIMEOUT") ||
			!strings.Contains(err.Error(), "VERIFICATION_TIMEOUT") || strings.Contains(err.Error(), "1281024h") {
			t.Fatalf("overflow verification timeout accepted or leaked value: %v", err)
		}
		t.Setenv("VERIFICATION_TIMEOUT", "15s")
		t.Setenv("CASE_PROCESSING_TIMEOUT", "30s")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "CASE_PROCESSING_TIMEOUT") {
			t.Fatalf("case timeout 30s with positive verification accepted: %v", err)
		}
		t.Setenv("CASE_PROCESSING_TIMEOUT", "60s")
		if _, err := Load(); err != nil {
			t.Fatalf("boundary 60s/15s rejected: %v", err)
		}
		t.Setenv("VERIFICATION_TIMEOUT", "25s")
		t.Setenv("CASE_PROCESSING_TIMEOUT", "80s")
		if _, err := Load(); err != nil {
			t.Fatalf("boundary 80s/25s rejected: %v", err)
		}
	})
	t.Run("verification max age upper bound", func(t *testing.T) {
		setDirectCSVEnv(t)
		t.Setenv("VERIFICATION_MAX_AGE", "60s")
		if _, err := Load(); err != nil {
			t.Fatalf("max age 60s rejected: %v", err)
		}
		t.Setenv("VERIFICATION_MAX_AGE", "61s")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "VERIFICATION_MAX_AGE must not exceed 60s") {
			t.Fatalf("max age above 60s accepted: %v", err)
		}
	})
	t.Run("cooldown base must not exceed max", func(t *testing.T) {
		setDirectCSVEnv(t)
		t.Setenv("VERIFICATION_COOLDOWN_BASE", "6m")
		t.Setenv("VERIFICATION_COOLDOWN_MAX", "5m")
		if _, err := Load(); err == nil ||
			!strings.Contains(err.Error(), "VERIFICATION_COOLDOWN_BASE must not exceed VERIFICATION_COOLDOWN_MAX") {
			t.Fatalf("cooldown base above max accepted: %v", err)
		}
		t.Setenv("VERIFICATION_COOLDOWN_BASE", "5m")
		t.Setenv("VERIFICATION_COOLDOWN_MAX", "5m")
		if _, err := Load(); err != nil {
			t.Fatalf("equal cooldown bounds rejected: %v", err)
		}
	})
	t.Run("predicate limit boundaries", func(t *testing.T) {
		setDirectCSVEnv(t)
		for _, raw := range []string{"1", "128"} {
			t.Setenv("VERIFICATION_PREDICATE_LIMIT", raw)
			if _, err := Load(); err != nil {
				t.Fatalf("predicate limit %s rejected: %v", raw, err)
			}
		}
		t.Setenv("VERIFICATION_PREDICATE_LIMIT", "129")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "VERIFICATION_PREDICATE_LIMIT") {
			t.Fatalf("predicate limit above technical bound accepted: %v", err)
		}
	})
	t.Run("page pause zero allowed", func(t *testing.T) {
		setDirectCSVEnv(t)
		t.Setenv("VERIFICATION_PAGE_PAUSE", "0")
		cfg, err := Load()
		if err != nil || cfg.Discovery.VerificationPagePause != 0 {
			t.Fatalf("zero page pause rejected: %v", err)
		}
	})
	t.Run("overlap must cover interval", func(t *testing.T) {
		setDirectCSVEnv(t)
		t.Setenv("DISCOVERY_INTERVAL", "5m")
		t.Setenv("DISCOVERY_OVERLAP", "4m")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DISCOVERY_OVERLAP must be at least DISCOVERY_INTERVAL") {
			t.Fatalf("overlap below interval accepted: %v", err)
		}
		t.Setenv("DISCOVERY_OVERLAP", "5m")
		if _, err := Load(); err != nil {
			t.Fatalf("overlap equal to interval rejected: %v", err)
		}
	})
	t.Run("reconciliation must cover interval", func(t *testing.T) {
		setDirectCSVEnv(t)
		t.Setenv("DISCOVERY_INTERVAL", "5m")
		t.Setenv("RECONCILIATION_INTERVAL", "4m")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "RECONCILIATION_INTERVAL must be at least DISCOVERY_INTERVAL") {
			t.Fatalf("reconciliation below interval accepted: %v", err)
		}
		t.Setenv("RECONCILIATION_INTERVAL", "5m")
		if _, err := Load(); err != nil {
			t.Fatalf("reconciliation equal to interval rejected: %v", err)
		}
	})
}

func TestAutoLinkEnabled(t *testing.T) {
	t.Run("default false", func(t *testing.T) {
		setDirectCSVEnv(t)
		cfg, err := Load()
		if err != nil || cfg.Discovery.AutoLinkEnabled {
			t.Fatalf("default auto link flag: enabled=%t err=%v", cfg.Discovery.AutoLinkEnabled, err)
		}
		setDirectPostgresEnv(t)
		t.Setenv("DISCOVERY_ENABLED", "true")
		cfg, err = Load()
		if err != nil || cfg.Discovery.AutoLinkEnabled || !cfg.Discovery.Enabled {
			t.Fatalf("auto link default with discovery enabled: cfg=%+v err=%v", cfg.Discovery, err)
		}
	})
	t.Run("true and false", func(t *testing.T) {
		setDirectPostgresEnv(t)
		t.Setenv("DISCOVERY_ENABLED", "true")
		t.Setenv("AUTO_LINK_ENABLED", "true")
		cfg, err := Load()
		if err != nil || !cfg.Discovery.AutoLinkEnabled || !cfg.Discovery.Enabled {
			t.Fatalf("auto link true: cfg=%+v err=%v", cfg.Discovery, err)
		}
		t.Setenv("AUTO_LINK_ENABLED", "false")
		cfg, err = Load()
		if err != nil || cfg.Discovery.AutoLinkEnabled || !cfg.Discovery.Enabled {
			t.Fatalf("auto link false: cfg=%+v err=%v", cfg.Discovery, err)
		}
	})
	for _, raw := range []string{"maybe", "TRUE", "1", "", " true "} {
		t.Run("invalid/"+raw, func(t *testing.T) {
			setDirectPostgresEnv(t)
			t.Setenv("DISCOVERY_ENABLED", "true")
			t.Setenv("AUTO_LINK_ENABLED", raw)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), "AUTO_LINK_ENABLED must be true or false") {
				t.Fatalf("invalid AUTO_LINK_ENABLED accepted: %v", err)
			}
		})
	}
	for _, tc := range []struct {
		name string
		set  func(*testing.T)
	}{
		{"unset discovery", func(t *testing.T) { setDirectPostgresEnv(t) }},
		{"disabled discovery", func(t *testing.T) {
			setDirectPostgresEnv(t)
			t.Setenv("DISCOVERY_ENABLED", "false")
		}},
		{"csv site", func(t *testing.T) { setDirectCSVEnv(t) }},
	} {
		t.Run("requires discovery/"+tc.name, func(t *testing.T) {
			tc.set(t)
			t.Setenv("AUTO_LINK_ENABLED", "true")
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), "AUTO_LINK_ENABLED") || !strings.Contains(err.Error(), "DISCOVERY_ENABLED") {
				t.Fatalf("auto link without discovery: %v", err)
			}
		})
	}
}

func TestDiscoveryEnabledRequiresSitePostgres(t *testing.T) {
	setDirectCSVEnv(t)
	t.Setenv("DISCOVERY_ENABLED", "true")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DISCOVERY_ENABLED") || !strings.Contains(err.Error(), "SITE_SOURCE") {
		t.Fatalf("enabled discovery with CSV site: %v", err)
	}

	setDirectPostgresEnv(t)
	t.Setenv("DISCOVERY_ENABLED", "true")
	cfg, err := Load()
	if err != nil || !cfg.Discovery.Enabled {
		t.Fatalf("enabled discovery with direct postgres: %v", err)
	}
}

func TestDiscoveryProductionDirect(t *testing.T) {
	setProductionEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("production config without discovery: %v", err)
	}
	if cfg.Discovery.Enabled || cfg.Discovery != (DiscoveryConfig{
		Interval: 5 * time.Minute, BatchSize: 100, MaxBaselineIDs: 500000, Overlap: 24 * time.Hour,
		ReconciliationInterval: 24 * time.Hour, WorkerConcurrency: 1, MaxAttempts: 3,
		BackoffBase: 5 * time.Minute, BackoffMax: 20 * time.Minute,
		VerificationMaxPages: 20, VerificationTimeout: 15 * time.Second, VerificationMaxAge: 60 * time.Second,
		CaseProcessingTimeout: 60 * time.Second, VerificationMaxHTTPAttempts: 24,
		VerificationCooldownBase: 60 * time.Second, VerificationCooldownMax: 5 * time.Minute,
		VerificationPagePause: 500 * time.Millisecond, VerificationPredicateLimit: 16,
		Lease: 2 * time.Minute, Timeout: 30 * time.Second,
	}) || cfg.StrictProfile != nil {
		t.Fatalf("production discovery defaults = %+v profile=%+v", cfg.Discovery, cfg.StrictProfile)
	}
	t.Setenv("DISCOVERY_ENABLED", "true")
	cfg, err = Load()
	if err != nil || !cfg.Discovery.Enabled {
		t.Fatalf("enabled discovery with production-direct: %v", err)
	}
	t.Setenv("DISCOVERY_ENABLED", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DISCOVERY_ENABLED") {
		t.Fatalf("invalid discovery flag in production: %v", err)
	}
}

func TestCorrectionEnabled(t *testing.T) {
	t.Setenv("CRM_SOURCE", "csv")
	t.Setenv("SITE_SOURCE", "csv")
	t.Setenv("DB_TRANSPORT", "direct")
	for _, key := range []string{"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME", "CRM_PATH", "SITE_PATH"} {
		t.Setenv(key, "synthetic")
	}
	t.Setenv("CORRECTION_ENABLED", "false")
	if err := os.Unsetenv("CORRECTION_ENABLED"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil || cfg.CorrectionEnabled {
		t.Fatalf("default flag: %v", err)
	}
	for _, value := range []string{"true", "false", "TRUE", "1", "", " true "} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("CORRECTION_ENABLED", value)
			cfg, err := Load()
			if value == "true" || value == "false" {
				if err != nil || cfg.CorrectionEnabled != (value == "true") {
					t.Fatalf("flag = %v, err = %v", cfg.CorrectionEnabled, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "CORRECTION_ENABLED") {
				t.Fatalf("invalid flag accepted: %v", err)
			}
		})
	}
}

func strictProfileBaseEnv() map[string]string {
	return map[string]string{
		"VERIFICATION_PROFILE_RULE_VERSION":              "1",
		"VERIFICATION_PROFILE_PREDICATE_VERSION":         "1",
		"VERIFICATION_PROFILE_CHARACTER_CLASSES":         "cyrillic,yo,hyphen,unicode_nfc",
		"VERIFICATION_PROFILE_FILTER_SUBSTRING":          "true",
		"VERIFICATION_PROFILE_FILTER_OR_LOGIC":           "true",
		"VERIFICATION_PROFILE_FILTER_CASE_INSENSITIVE":   "true",
		"VERIFICATION_PROFILE_FILTER_UNICODE_NORMALIZED": "true",
		"VERIFICATION_PROFILE_FILTER_YO_EQUIVALENT":      "false",
		"VERIFICATION_PROFILE_FILTER_HYPHEN_LITERAL":     "false",
		"VERIFICATION_PROFILE_ENTITY_TYPE_ID":            "135",
		"VERIFICATION_PROFILE_FIELD_ID":                  "id",
		"VERIFICATION_PROFILE_FIELD_TITLE":               "title",
		"VERIFICATION_PROFILE_FIELD_BIRTHDAY":            "ufCrm7_1656048422",
		"VERIFICATION_PROFILE_VISIBILITY":                "owner_assumption_all",
		"VERIFICATION_PROFILE_VERIFIED_AT":               "2020-01-01T00:00:00Z",
		"VERIFICATION_PROFILE_VALID_UNTIL":               "2020-06-01T00:00:00Z",
		"VERIFICATION_PROFILE_REVIEW_CONDITION":          "Пересмотреть при изменении платформы, сущности, прав или алгоритма.",
	}
}

func setStrictProfileEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for key, value := range env {
		t.Setenv(key, value)
	}
}

func TestStrictProfileAbsentByDefault(t *testing.T) {
	setDirectCSVEnv(t)
	cfg, err := Load()
	if err != nil || cfg.StrictProfile != nil {
		t.Fatalf("default strict profile: profile=%+v err=%v", cfg.StrictProfile, err)
	}
	if cfg.Discovery.Enabled || cfg.Discovery.AutoLinkEnabled {
		t.Fatalf("default flags changed: %+v", cfg.Discovery)
	}
	setStrictProfileEnv(t, strictProfileBaseEnv())
	for _, key := range strictProfileEnvKeys {
		t.Setenv(key, "")
	}
	cfg, err = Load()
	if err != nil || cfg.StrictProfile != nil {
		t.Fatalf("explicit empty strict profile group: profile=%+v err=%v", cfg.StrictProfile, err)
	}
}

func TestStrictProfileValid(t *testing.T) {
	setDirectCSVEnv(t)
	env := strictProfileBaseEnv()
	env["VERIFICATION_PROFILE_CHARACTER_CLASSES"] = " cyrillic , yo , hyphen , unicode_nfc "
	env["VERIFICATION_PROFILE_VISIBILITY"] = "verified_all"
	env["VERIFICATION_PROFILE_FILTER_CASE_INSENSITIVE"] = "false"
	env["VERIFICATION_PROFILE_FILTER_UNICODE_NORMALIZED"] = "false"
	env["VERIFICATION_PROFILE_FILTER_YO_EQUIVALENT"] = "true"
	env["VERIFICATION_PROFILE_FILTER_HYPHEN_LITERAL"] = "true"
	env["VERIFICATION_PROFILE_REVIEW_CONDITION"] = "review-marker condition without control characters"
	setStrictProfileEnv(t, env)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("valid strict profile rejected: %v", err)
	}
	profile := cfg.StrictProfile
	if profile == nil {
		t.Fatal("strict profile not built")
	}
	wantClasses := []ports.StrictCharacterClass{
		ports.StrictCharacterClassCyrillic, ports.StrictCharacterClassYo,
		ports.StrictCharacterClassHyphen, ports.StrictCharacterClassUnicodeNFC,
	}
	if profile.RuleVersion != 1 || profile.PredicateVersion != ports.StrictPredicateVersion ||
		!reflect.DeepEqual(profile.CharacterClasses, wantClasses) || profile.EntityTypeID != 135 ||
		profile.Visibility != ports.StrictVisibilityVerifiedAll ||
		!profile.VerifiedAt.Equal(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)) ||
		!profile.ValidUntil.Equal(time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC)) ||
		profile.ReviewCondition != env["VERIFICATION_PROFILE_REVIEW_CONDITION"] {
		t.Fatalf("strict profile mismatch: %+v", profile)
	}
	if profile.Fields != (ports.StrictVerificationFields{ID: "id", Title: "title", Birthday: "ufCrm7_1656048422"}) {
		t.Fatalf("strict profile fields = %+v", profile.Fields)
	}
	if profile.FilterSemantics == nil || !profile.FilterSemantics.Substring || !profile.FilterSemantics.OrLogic ||
		profile.FilterSemantics.CaseInsensitive || profile.FilterSemantics.UnicodeNormalized ||
		!profile.FilterSemantics.YoEquivalent || !profile.FilterSemantics.HyphenLiteral {
		t.Fatalf("strict profile semantics = %+v", profile.FilterSemantics)
	}
	if cfg.Discovery.Enabled || cfg.Discovery.AutoLinkEnabled {
		t.Fatalf("profile must not enable discovery or auto link: %+v", cfg.Discovery)
	}
	env["VERIFICATION_PROFILE_CHARACTER_CLASSES"] = "unicode_nfc,cyrillic"
	setStrictProfileEnv(t, env)
	cfg, err = Load()
	if err != nil || cfg.StrictProfile == nil ||
		!reflect.DeepEqual(cfg.StrictProfile.CharacterClasses, []ports.StrictCharacterClass{
			ports.StrictCharacterClassUnicodeNFC, ports.StrictCharacterClassCyrillic,
		}) {
		t.Fatalf("character class order not preserved: profile=%+v err=%v", cfg.StrictProfile, err)
	}
}

func TestStrictProfileRequiresAllVariables(t *testing.T) {
	env := strictProfileBaseEnv()
	env["VERIFICATION_PROFILE_REVIEW_CONDITION"] = "review-marker condition"
	for _, key := range strictProfileEnvKeys {
		t.Run(key, func(t *testing.T) {
			setDirectCSVEnv(t)
			setStrictProfileEnv(t, env)
			t.Setenv(key, "")
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), key+" is required") {
				t.Fatalf("missing %s: %v", key, err)
			}
			if strings.Contains(err.Error(), "review-marker") {
				t.Fatalf("error leaks marker: %v", err)
			}
		})
	}
}

func TestStrictProfileValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		wantErr string
		leaks   []string
	}{
		{
			name:    "rule version non-integer",
			env:     map[string]string{"VERIFICATION_PROFILE_RULE_VERSION": "rule-version-marker"},
			wantErr: "VERIFICATION_PROFILE_RULE_VERSION must be an integer",
			leaks:   []string{"rule-version-marker"},
		},
		{
			name:    "rule version unsupported",
			env:     map[string]string{"VERIFICATION_PROFILE_RULE_VERSION": "2"},
			wantErr: "VERIFICATION_PROFILE_RULE_VERSION is not supported",
		},
		{
			name:    "predicate version non-integer",
			env:     map[string]string{"VERIFICATION_PROFILE_PREDICATE_VERSION": "predicate-version-marker"},
			wantErr: "VERIFICATION_PROFILE_PREDICATE_VERSION must be an integer",
			leaks:   []string{"predicate-version-marker"},
		},
		{
			name:    "predicate version unsupported",
			env:     map[string]string{"VERIFICATION_PROFILE_PREDICATE_VERSION": "2"},
			wantErr: "VERIFICATION_PROFILE_PREDICATE_VERSION is not supported",
		},
		{
			name:    "character classes empty element",
			env:     map[string]string{"VERIFICATION_PROFILE_CHARACTER_CLASSES": "cyrillic,,yo"},
			wantErr: "VERIFICATION_PROFILE_CHARACTER_CLASSES must list unique valid character classes",
		},
		{
			name:    "character classes trailing comma",
			env:     map[string]string{"VERIFICATION_PROFILE_CHARACTER_CLASSES": "cyrillic,"},
			wantErr: "VERIFICATION_PROFILE_CHARACTER_CLASSES must list unique valid character classes",
		},
		{
			name:    "character classes unknown",
			env:     map[string]string{"VERIFICATION_PROFILE_CHARACTER_CLASSES": "cyrillic,class-marker"},
			wantErr: "VERIFICATION_PROFILE_CHARACTER_CLASSES must list unique valid character classes",
			leaks:   []string{"class-marker"},
		},
		{
			name:    "character classes duplicate",
			env:     map[string]string{"VERIFICATION_PROFILE_CHARACTER_CLASSES": "cyrillic, cyrillic"},
			wantErr: "VERIFICATION_PROFILE_CHARACTER_CLASSES must list unique valid character classes",
		},
		{
			name:    "substring false",
			env:     map[string]string{"VERIFICATION_PROFILE_FILTER_SUBSTRING": "false"},
			wantErr: "VERIFICATION_PROFILE_FILTER_SUBSTRING must be true",
		},
		{
			name:    "substring invalid",
			env:     map[string]string{"VERIFICATION_PROFILE_FILTER_SUBSTRING": "substring-marker"},
			wantErr: "VERIFICATION_PROFILE_FILTER_SUBSTRING must be true or false",
			leaks:   []string{"substring-marker"},
		},
		{
			name:    "or logic false",
			env:     map[string]string{"VERIFICATION_PROFILE_FILTER_OR_LOGIC": "false"},
			wantErr: "VERIFICATION_PROFILE_FILTER_OR_LOGIC must be true",
		},
		{
			name:    "case insensitive invalid",
			env:     map[string]string{"VERIFICATION_PROFILE_FILTER_CASE_INSENSITIVE": "case-marker"},
			wantErr: "VERIFICATION_PROFILE_FILTER_CASE_INSENSITIVE must be true or false",
			leaks:   []string{"case-marker"},
		},
		{
			name:    "unicode normalized invalid",
			env:     map[string]string{"VERIFICATION_PROFILE_FILTER_UNICODE_NORMALIZED": "unicode-marker"},
			wantErr: "VERIFICATION_PROFILE_FILTER_UNICODE_NORMALIZED must be true or false",
			leaks:   []string{"unicode-marker"},
		},
		{
			name:    "yo equivalent invalid",
			env:     map[string]string{"VERIFICATION_PROFILE_FILTER_YO_EQUIVALENT": "yo-marker"},
			wantErr: "VERIFICATION_PROFILE_FILTER_YO_EQUIVALENT must be true or false",
			leaks:   []string{"yo-marker"},
		},
		{
			name:    "hyphen literal invalid",
			env:     map[string]string{"VERIFICATION_PROFILE_FILTER_HYPHEN_LITERAL": "hyphen-marker"},
			wantErr: "VERIFICATION_PROFILE_FILTER_HYPHEN_LITERAL must be true or false",
			leaks:   []string{"hyphen-marker"},
		},
		{
			name:    "entity type id non-integer",
			env:     map[string]string{"VERIFICATION_PROFILE_ENTITY_TYPE_ID": "entity-marker"},
			wantErr: "VERIFICATION_PROFILE_ENTITY_TYPE_ID must be an integer",
			leaks:   []string{"entity-marker"},
		},
		{
			name:    "entity type id unsupported",
			env:     map[string]string{"VERIFICATION_PROFILE_ENTITY_TYPE_ID": "136"},
			wantErr: "VERIFICATION_PROFILE_ENTITY_TYPE_ID is not supported",
		},
		{
			name:    "field id unsupported",
			env:     map[string]string{"VERIFICATION_PROFILE_FIELD_ID": "field-id-marker"},
			wantErr: "VERIFICATION_PROFILE_FIELD_ID is not supported",
			leaks:   []string{"field-id-marker"},
		},
		{
			name:    "field title unsupported",
			env:     map[string]string{"VERIFICATION_PROFILE_FIELD_TITLE": "field-title-marker"},
			wantErr: "VERIFICATION_PROFILE_FIELD_TITLE is not supported",
			leaks:   []string{"field-title-marker"},
		},
		{
			name:    "field birthday unsupported",
			env:     map[string]string{"VERIFICATION_PROFILE_FIELD_BIRTHDAY": "field-birthday-marker"},
			wantErr: "VERIFICATION_PROFILE_FIELD_BIRTHDAY is not supported",
			leaks:   []string{"field-birthday-marker"},
		},
		{
			name:    "visibility unsupported",
			env:     map[string]string{"VERIFICATION_PROFILE_VISIBILITY": "visibility-marker"},
			wantErr: "VERIFICATION_PROFILE_VISIBILITY is not supported",
			leaks:   []string{"visibility-marker"},
		},
		{
			name:    "verified at invalid",
			env:     map[string]string{"VERIFICATION_PROFILE_VERIFIED_AT": "verified-date-marker"},
			wantErr: "VERIFICATION_PROFILE_VERIFIED_AT must be RFC3339",
			leaks:   []string{"verified-date-marker"},
		},
		{
			name:    "valid until invalid",
			env:     map[string]string{"VERIFICATION_PROFILE_VALID_UNTIL": "valid-until-marker"},
			wantErr: "VERIFICATION_PROFILE_VALID_UNTIL must be RFC3339",
			leaks:   []string{"valid-until-marker"},
		},
		{
			name: "valid until equal to verified at",
			env: map[string]string{
				"VERIFICATION_PROFILE_VERIFIED_AT": "2026-03-01T10:00:00Z",
				"VERIFICATION_PROFILE_VALID_UNTIL": "2026-03-01T10:00:00Z",
			},
			wantErr: "VERIFICATION_PROFILE_VALID_UNTIL must be after VERIFICATION_PROFILE_VERIFIED_AT",
			leaks:   []string{"2026-03-01"},
		},
		{
			name: "valid until before verified at",
			env: map[string]string{
				"VERIFICATION_PROFILE_VERIFIED_AT": "2026-03-01T10:00:00Z",
				"VERIFICATION_PROFILE_VALID_UNTIL": "2026-02-01T10:00:00Z",
			},
			wantErr: "VERIFICATION_PROFILE_VALID_UNTIL must be after VERIFICATION_PROFILE_VERIFIED_AT",
			leaks:   []string{"2026-03-01", "2026-02-01"},
		},
		{
			name:    "review condition whitespace",
			env:     map[string]string{"VERIFICATION_PROFILE_REVIEW_CONDITION": "   "},
			wantErr: "VERIFICATION_PROFILE_REVIEW_CONDITION must be a non-empty string up to 1024 bytes without control characters",
		},
		{
			name:    "review condition control character",
			env:     map[string]string{"VERIFICATION_PROFILE_REVIEW_CONDITION": "review-marker\ncondition"},
			wantErr: "VERIFICATION_PROFILE_REVIEW_CONDITION must be a non-empty string up to 1024 bytes without control characters",
			leaks:   []string{"review-marker"},
		},
		{
			name:    "review condition too long",
			env:     map[string]string{"VERIFICATION_PROFILE_REVIEW_CONDITION": "review-marker" + strings.Repeat("a", 1024)},
			wantErr: "VERIFICATION_PROFILE_REVIEW_CONDITION must be a non-empty string up to 1024 bytes without control characters",
			leaks:   []string{"review-marker", "aaaa"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setDirectCSVEnv(t)
			env := strictProfileBaseEnv()
			for key, value := range tc.env {
				env[key] = value
			}
			setStrictProfileEnv(t, env)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			for _, leak := range tc.leaks {
				if strings.Contains(err.Error(), leak) {
					t.Fatalf("error leaks %q: %v", leak, err)
				}
			}
		})
	}
}

func TestStrictProfileReviewConditionBoundary(t *testing.T) {
	setDirectCSVEnv(t)
	env := strictProfileBaseEnv()
	env["VERIFICATION_PROFILE_REVIEW_CONDITION"] = strings.Repeat("a", 1024)
	setStrictProfileEnv(t, env)
	cfg, err := Load()
	if err != nil || cfg.StrictProfile == nil || len(cfg.StrictProfile.ReviewCondition) != 1024 {
		t.Fatalf("1024-byte review condition rejected: err=%v profile=%+v", err, cfg.StrictProfile)
	}
}
