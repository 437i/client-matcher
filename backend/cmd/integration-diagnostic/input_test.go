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
		`{"admin_confirmations":{"od_route":{"pool_mode":"other"}}}`,
		`{"admin_confirmations":{"site_pgbouncer":{"max_prepared_statements":-1}}}`,
		`{"bitrix":{"pagination_query":"` + strings.Repeat("x", 257) + `"}}`,
	} {
		if _, err := decodeInput([]byte(value)); err != errInput {
			t.Error("invalid input accepted")
		}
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
