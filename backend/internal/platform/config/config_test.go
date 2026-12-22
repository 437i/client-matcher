package config

import (
	"os"

	"strings"
	"testing"
)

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
