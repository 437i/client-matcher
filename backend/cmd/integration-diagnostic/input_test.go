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

func TestStrictInput(t *testing.T) {
	valid := `{"bitrix":{"control_item_id":"123","expected_birthday":"2000-02-29"},"admin_confirmations":{"site_pgbouncer":{"pool_mode":"transaction","max_prepared_statements":null}}}`
	if _, err := decodeInput([]byte(valid)); err != nil {
		t.Fatal("valid input rejected")
	}
	for _, value := range []string{
		`{`, `null`, `{} {}`, `{"Bitrix":{}}`, `{"bitrix":{},"\u0062itrix":{}}`,
		`{"bitrix":{"control_item_id":123}}`, `{"bitrix":{"control_item_id":"0123"}}`,
		`{"bitrix":{"expected_birthday":"2000-02-30"}}`, `{"bitrix":{"control_item_id":null}}`,
		`{"admin_confirmations":{"od_route":{"dba_confirmed":"true"}}}`,
		`{"admin_confirmations":{"bitrix_ingress_logging_risk_accepted":"true"}}`,
		`{"admin_confirmations":{"bitrix_ingress_logging_risk_accepted":1}}`,
		`{"admin_confirmations":{"bitrix_ingress_logging_risk_accepted":null}}`,
		`{"admin_confirmations":{"od_route":{"pool_mode":"other"}}}`,
		`{"admin_confirmations":{"site_pgbouncer":{"max_prepared_statements":-1}}}`,
		`{"bitrix":{"pagination_query":"` + strings.Repeat("x", 257) + `"}}`,
	} {
		if _, err := decodeInput([]byte(value)); err != errInput {
			t.Error("invalid input accepted")
		}
	}
}

func TestSiteBackendIdentityInput(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		valid        bool
	}{
		{"omitted", `"control_site_id":"123"`, true},
		{"pair", `"expected_backend_database":"podari","expected_backend_user":"podari"`, true},
		{"database only", `"expected_backend_database":"podari"`, false},
		{"user only", `"expected_backend_user":"podari"`, false},
		{"empty pair", `"expected_backend_database":"","expected_backend_user":""`, false},
		{"whitespace", `"expected_backend_database":"podari","expected_backend_user":"  "`, false},
		{"leading space", `"expected_backend_database":" podari","expected_backend_user":"podari"`, false},
		{"trailing space", `"expected_backend_database":"podari","expected_backend_user":"podari "`, false},
		{"control character", `"expected_backend_database":"podari\n","expected_backend_user":"podari"`, false},
		{"63 bytes", `"expected_backend_database":"podari","expected_backend_user":"` + strings.Repeat("я", 31) + `x"`, true},
		{"64 bytes", `"expected_backend_database":"` + strings.Repeat("я", 32) + `","expected_backend_user":"podari"`, false},
		{"null", `"expected_backend_database":null,"expected_backend_user":null`, false},
		{"wrong type", `"expected_backend_database":"podari","expected_backend_user":123`, false},
		{"duplicate", `"expected_backend_database":"podari","expected_backend_user":"podari","expected_backend_user":"podari"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeInput([]byte(`{"site":{` + tc.fields + `}}`))
			if tc.valid && err != nil || !tc.valid && err != errInput {
				t.Fatalf("decode error = %v, valid = %t", err, tc.valid)
			}
		})
	}
}

func TestPrivateFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input")
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readInput(path); err != nil {
		t.Fatal("private file rejected")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, dir} {
		if _, err := readInput(p); err != errInput {
			t.Error("unsafe file accepted")
		}
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := readInput(path); err != errInput {
		t.Error("shared file accepted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat(" ", maxInput+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readInput(path); err != errInput {
		t.Error("oversized file accepted")
	}
}

func TestSafeArgumentAndConfigurationErrors(t *testing.T) {
	const marker = "private-marker-https://example.invalid/token"
	t.Setenv("WEBHOOK_URL", marker)
	t.Setenv("CRM_SOURCE", "bitrix24")
	for _, args := range [][]string{{"--unknown", marker}, {"--only", marker}, {"--only", "bitrix"}} {
		report, code := execute(context.Background(), args)
		raw, _ := json.Marshal(report)
		if code != 2 || strings.Contains(string(raw), marker) {
			t.Fatal("unsafe failure report")
		}
	}
}
