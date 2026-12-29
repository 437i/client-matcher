//go:build integrationdiagnostic

package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/adapters/outbound/crm/bitrix24"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/platform/config"
)

func TestStrictDiagnosticVerificationOptions(t *testing.T) {
	cfg := config.Config{Discovery: config.DiscoveryConfig{
		VerificationMaxPages:        7,
		VerificationTimeout:         3 * time.Second,
		VerificationPredicateLimit:  9,
		VerificationMaxHTTPAttempts: 11,
		VerificationPagePause:       0,
		VerificationCooldownBase:    30 * time.Second,
		VerificationCooldownMax:     2 * time.Minute,
	}}
	want := bitrix24.Options{
		VerificationMaxPages:        7,
		VerificationTimeout:         3 * time.Second,
		VerificationPredicateLimit:  9,
		VerificationMaxHTTPAttempts: 11,
		VerificationPagePause:       0,
		VerificationPagePauseSet:    true,
		VerificationCooldownBase:    30 * time.Second,
		VerificationCooldownMax:     2 * time.Minute,
	}
	if got := strictDiagnosticVerificationOptions(cfg); got != want {
		t.Fatalf("options = %+v, want %+v", got, want)
	}
}

type strictDiagnosticSiteReader struct {
	records []client.SiteClient
	calls   int
}

func (r *strictDiagnosticSiteReader) GetByID(context.Context, int64) (client.SiteClient, error) {
	if r.calls >= len(r.records) {
		return client.SiteClient{}, client.ErrSiteNotFound
	}
	record := r.records[r.calls]
	r.calls++
	return record, nil
}

func strictDiagnosticTestObject(now time.Time) map[string]any {
	return map[string]any{
		"site_id": "123",
		"profile": map[string]any{
			"rule_version":      1,
			"predicate_version": 1,
			"character_classes": []any{"cyrillic", "yo", "hyphen", "unicode_nfc"},
			"filter_semantics": map[string]any{
				"substring":          true,
				"or_logic":           true,
				"case_insensitive":   true,
				"unicode_normalized": true,
				"yo_equivalent":      true,
				"hyphen_literal":     true,
			},
			"entity_type_id": 135,
			"fields": map[string]any{
				"id":       "id",
				"title":    "title",
				"birthday": "ufCrm7_1656048422",
			},
			"visibility":       "owner_assumption_all",
			"verified_at":      now.Add(-time.Hour).Format(time.RFC3339),
			"valid_until":      now.Add(time.Hour).Format(time.RFC3339),
			"review_condition": "synthetic review condition",
		},
	}
}

func strictDiagnosticJSON(t *testing.T, object map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestStrictDiagnosticInputValidation(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	base := strictDiagnosticJSON(t, strictDiagnosticTestObject(now))
	if _, profile, err := decodeStrictDiagnosticInput(base, now); err != nil {
		t.Fatalf("valid input rejected: %v", err)
	} else if profile.RuleVersion != 1 || profile.FilterSemantics == nil || profile.EntityTypeID != 135 {
		t.Fatalf("profile = %+v", profile)
	}

	mutate := func(change func(map[string]any)) []byte {
		var object map[string]any
		if err := json.Unmarshal(base, &object); err != nil {
			t.Fatal(err)
		}
		change(object)
		return strictDiagnosticJSON(t, object)
	}
	setProfile := func(change func(map[string]any)) []byte {
		return mutate(func(object map[string]any) {
			change(object["profile"].(map[string]any))
		})
	}
	cases := []struct {
		name string
		data []byte
	}{
		{"site id zero", mutate(func(o map[string]any) { o["site_id"] = "0" })},
		{"site id leading zero", mutate(func(o map[string]any) { o["site_id"] = "0123" })},
		{"site id negative", mutate(func(o map[string]any) { o["site_id"] = "-1" })},
		{"site id non numeric", mutate(func(o map[string]any) { o["site_id"] = "abc" })},
		{"site id wrong type", mutate(func(o map[string]any) { o["site_id"] = 123 })},
		{"rule version", setProfile(func(p map[string]any) { p["rule_version"] = 2 })},
		{"predicate version", setProfile(func(p map[string]any) { p["predicate_version"] = 2 })},
		{"classes empty", setProfile(func(p map[string]any) { p["character_classes"] = []any{} })},
		{"class invalid", setProfile(func(p map[string]any) { p["character_classes"] = []any{"latin"} })},
		{"substring false", setProfile(func(p map[string]any) {
			p["filter_semantics"].(map[string]any)["substring"] = false
		})},
		{"or logic false", setProfile(func(p map[string]any) {
			p["filter_semantics"].(map[string]any)["or_logic"] = false
		})},
		{"entity type", setProfile(func(p map[string]any) { p["entity_type_id"] = 134 })},
		{"id field", setProfile(func(p map[string]any) { p["fields"].(map[string]any)["id"] = "ID" })},
		{"title field", setProfile(func(p map[string]any) { p["fields"].(map[string]any)["title"] = "name" })},
		{"birthday field", setProfile(func(p map[string]any) { p["fields"].(map[string]any)["birthday"] = "birthday" })},
		{"visibility", setProfile(func(p map[string]any) { p["visibility"] = "unknown" })},
		{"verified at format", setProfile(func(p map[string]any) { p["verified_at"] = "bad" })},
		{"valid until format", setProfile(func(p map[string]any) { p["valid_until"] = "bad" })},
		{"valid until not after", setProfile(func(p map[string]any) {
			p["valid_until"] = p["verified_at"]
		})},
		{"expired", setProfile(func(p map[string]any) {
			p["verified_at"] = now.Add(-2 * time.Hour).Format(time.RFC3339)
			p["valid_until"] = now.Add(-time.Minute).Format(time.RFC3339)
		})},
		{"not yet verified", setProfile(func(p map[string]any) {
			p["verified_at"] = now.Add(time.Minute).Format(time.RFC3339)
			p["valid_until"] = now.Add(time.Hour).Format(time.RFC3339)
		})},
		{"empty review condition", setProfile(func(p map[string]any) { p["review_condition"] = " " })},
		{"control in review condition", setProfile(func(p map[string]any) { p["review_condition"] = "a\nb" })},
		{"unknown key", mutate(func(o map[string]any) { o["extra"] = true })},
		{"unknown profile key", setProfile(func(p map[string]any) { p["extra"] = true })},
		{"duplicate key", []byte(strings.Replace(string(base), `"site_id":"123"`, `"site_id":"123","site_id":"123"`, 1))},
		{"extra document", append(append([]byte{}, base...), []byte(`{}`)...)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := decodeStrictDiagnosticInput(tc.data, now); err != errInput {
				t.Fatalf("error = %v, want INVALID_INPUT", err)
			}
		})
	}
}

func TestStrictDiagnosticRejectsUnsafeInputFile(t *testing.T) {
	now := time.Now().UTC()
	data := strictDiagnosticJSON(t, strictDiagnosticTestObject(now))
	path := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readStrictDiagnosticInput(path, now); err != errInput {
		t.Fatalf("unsafe permissions accepted: %v", err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readStrictDiagnosticInput(link, now); err != errInput {
		t.Fatalf("symlink accepted: %v", err)
	}
	if _, _, err := readStrictDiagnosticInput("", now); err != errInput {
		t.Fatalf("empty path accepted: %v", err)
	}
}

func TestStrictDiagnosticScenarioWithoutWrites(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	input := strictDiagnosticTestObject(now)
	data := strictDiagnosticJSON(t, input)
	decoded, profile, err := decodeStrictDiagnosticInput(data, now)
	if err != nil {
		t.Fatal(err)
	}
	siteRecord := client.SiteClient{
		FullName: "Секретов Уникальнов",
		Birthday: &client.Date{Year: 2000, Month: 1, Day: 15},
	}
	siteReader := &strictDiagnosticSiteReader{records: []client.SiteClient{siteRecord, siteRecord}}

	var logs strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	var mu sync.Mutex
	var bodies []string
	transport := fakeTransport(func(req *http.Request) (*http.Response, error) {
		var body []byte
		if req.Body != nil {
			body, _ = io.ReadAll(req.Body)
			req.Body.Close()
		}
		mu.Lock()
		bodies = append(bodies, string(body))
		mu.Unlock()
		return response(http.StatusOK, emptyPage)
	})
	sdk, _, closeTransport := newBitrixClient(bitrixLoopbackURL, transport)
	defer closeTransport()
	verifier := bitrix24.NewWithClient(sdk)

	r, code := runStrictDiagnostic(t.Context(), decoded, profile, siteReader, verifier)
	if code != 0 || r.Overall != "COMPLETE" || r.StrictDiagnostic == nil {
		t.Fatalf("report/code = %+v/%d", r, code)
	}
	if siteReader.calls != 2 {
		t.Fatalf("site reads = %d, want 2", siteReader.calls)
	}
	if len(r.StrictDiagnostic.Stages) != 2 || r.StrictDiagnostic.PlanChanged {
		t.Fatalf("diagnostic = %+v", r.StrictDiagnostic)
	}
	for i, stage := range r.StrictDiagnostic.Stages {
		wantStage := []string{"initial", "final"}[i]
		if stage.Stage != wantStage || stage.Mode != "day_and_title" || stage.Coverage != "complete" ||
			stage.PredicateVersion != ports.StrictPredicateVersion || stage.PredicatesCount != 1 ||
			stage.BranchAPages != 1 || stage.BranchBPages != 1 || stage.HTTPAttempts != 2 {
			t.Fatalf("stage[%d] = %+v", i, stage)
		}
	}
	mu.Lock()
	gotBodies := append([]string(nil), bodies...)
	mu.Unlock()
	if len(gotBodies) != 4 {
		t.Fatalf("HTTP bodies = %d, want 4", len(gotBodies))
	}
	for i := 0; i < len(gotBodies); i += 2 {
		var dayParams, titleParams map[string]any
		if err := json.Unmarshal([]byte(gotBodies[i]), &dayParams); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(gotBodies[i+1]), &titleParams); err != nil {
			t.Fatal(err)
		}
		dayFilter, ok := dayParams["filter"].(map[string]any)
		if !ok || dayFilter[">="+strictDiagnosticFieldBirthday] != "2000-01-15" || dayFilter["<"+strictDiagnosticFieldBirthday] != "2000-01-16" {
			t.Fatalf("day filter = %#v", dayParams["filter"])
		}
		if strings.Contains(gotBodies[i], "%title") {
			t.Fatal("branch A must not filter title")
		}
		titleFilter, ok := titleParams["filter"].(map[string]any)
		if !ok {
			t.Fatalf("title filter = %#v", titleParams["filter"])
		}
		or, ok := titleFilter["0"].(map[string]any)
		if !ok || or["logic"] != "OR" || or["0"].(map[string]any)["%title"] != "уникальнов" {
			t.Fatalf("title filter = %#v", titleParams["filter"])
		}
	}
	// Телеметрия адаптера содержит обе стадии и не содержит ПДн.
	events := []map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2: %s", len(events), logs.String())
	}
	for i, event := range events {
		wantStage := []string{"initial", "final"}[i]
		if event["msg"] != "bitrix24: strict verification measurement" || event["purpose"] != "diagnostic" ||
			event["stage"] != wantStage || event["mode"] != "day_and_title" || event["predicates_count"] != float64(1) {
			t.Fatalf("event[%d] = %v", i, event)
		}
	}
	payload, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{
		"Секретов", "секретов", "Уникальнов", "уникальнов", "2000-01-15", "123",
		"filter", "%title", "crm.item.list", strictDiagnosticFieldBirthday,
	} {
		if strings.Contains(logs.String(), secret) || strings.Contains(string(payload), secret) {
			t.Fatalf("diagnostics leaks %q: logs=%s payload=%s", secret, logs.String(), payload)
		}
	}
}
