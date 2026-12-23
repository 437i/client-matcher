package config

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	for _, key := range []string{
		"DISCOVERY_ENABLED", "AUTO_LINK_ENABLED", "DISCOVERY_INTERVAL", "DISCOVERY_BATCH_SIZE", "DISCOVERY_MAX_BASELINE_IDS", "DISCOVERY_OVERLAP",
		"RECONCILIATION_INTERVAL", "WORKER_CONCURRENCY", "MAX_ATTEMPTS",
		"DISCOVERY_BACKOFF_BASE", "DISCOVERY_BACKOFF_MAX", "VERIFICATION_MAX_PAGES", "VERIFICATION_TIMEOUT", "VERIFICATION_MAX_AGE",
		"DISCOVERY_LEASE", "DISCOVERY_TIMEOUT",
	} {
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
		Interval:               5 * time.Minute,
		BatchSize:              100,
		MaxBaselineIDs:         500000,
		Overlap:                24 * time.Hour,
		ReconciliationInterval: 24 * time.Hour,
		WorkerConcurrency:      1,
		MaxAttempts:            3,
		BackoffBase:            5 * time.Minute,
		BackoffMax:             20 * time.Minute,
		VerificationMaxPages:   20,
		VerificationTimeout:    15 * time.Second,
		VerificationMaxAge:     60 * time.Second,
		Lease:                  2 * time.Minute,
		Timeout:                30 * time.Second,
	}
	if cfg.Discovery != want {
		t.Fatalf("discovery defaults = %+v, want %+v", cfg.Discovery, want)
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
	t.Setenv("VERIFICATION_MAX_AGE", "2m")
	t.Setenv("DISCOVERY_LEASE", "5m")
	t.Setenv("DISCOVERY_TIMEOUT", "45s")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("custom discovery config: %v", err)
	}
	want := DiscoveryConfig{
		Enabled:                true,
		Interval:               15 * time.Second,
		BatchSize:              1000,
		MaxBaselineIDs:         250000,
		Overlap:                48 * time.Hour,
		ReconciliationInterval: 12 * time.Hour,
		WorkerConcurrency:      8,
		MaxAttempts:            10,
		BackoffBase:            time.Minute,
		BackoffMax:             10 * time.Minute,
		VerificationMaxPages:   100,
		VerificationTimeout:    25 * time.Second,
		VerificationMaxAge:     2 * time.Minute,
		Lease:                  5 * time.Minute,
		Timeout:                45 * time.Second,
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
		t.Setenv("DISCOVERY_LEASE", "30s")
		t.Setenv("DISCOVERY_TIMEOUT", "30s")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DISCOVERY_LEASE must exceed DISCOVERY_TIMEOUT") {
			t.Fatalf("equal lease and timeout accepted: %v", err)
		}
		t.Setenv("DISCOVERY_LEASE", "31s")
		if _, err := Load(); err != nil {
			t.Fatalf("lease exceeding timeout rejected: %v", err)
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
		VerificationMaxPages: 20, VerificationTimeout: 15 * time.Second, VerificationMaxAge: 60 * time.Second, Lease: 2 * time.Minute, Timeout: 30 * time.Second,
	}) {
		t.Fatalf("production discovery defaults = %+v", cfg.Discovery)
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
