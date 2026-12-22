package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	"github.com/437i/client-matcher/backend/internal/adapters/outbound"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

const assessmentPath = "/api/v1/link-assessments"
const linksPath = "/api/v1/links"
const pairJSON = "{\"crm_id\":\"1\",\"site_id\":\"1\"}"

type assessmentClock struct{ now time.Time }

func (c *assessmentClock) Now() time.Time { return c.now }

func TestLinkAssessmentHTTP(t *testing.T) {
	crm := &stubCRM{found: validCRM}
	site := &stubSite{found: validSite}
	links := &stubLink{}
	clock := &assessmentClock{now: time.Unix(2000, 0).UTC()}
	srv := newParityServerWithClock(t, crm, site, links, nil, clock)
	assess := func() handlers.AssessmentResponse {
		t.Helper()
		rec := do(t, srv, http.MethodPost, assessmentPath, pairJSON)
		var a handlers.AssessmentResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || rec.Code != 200 {
			t.Fatalf("assessment %d: %s (%v)", rec.Code, rec.Body, err)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		assertKeys(t, body, []string{
			"status", "checks", "confirmation_required", "blocked_reasons", "token", "expires_at",
			"site_client", "crm_client", "crm_name_conflicts",
		})
		if string(body["crm_name_conflicts"]) != "[]" {
			t.Fatalf("expected no conflicts: %s", body["crm_name_conflicts"])
		}
		if a.Status == "blocked" {
			for _, key := range []string{"token", "expires_at", "site_client", "crm_client"} {
				if string(body[key]) != "null" {
					t.Fatalf("blocked %s: %s", key, body[key])
				}
			}
			return a
		}
		if len(a.BlockedReasons) != 0 || a.BlockedReasons == nil || a.Token == nil || *a.Token == "" || a.ExpiresAt == nil || !a.ExpiresAt.Equal(clock.now.Add(5*time.Minute)) {
			t.Fatalf("active assessment: %+v", a)
		}
		for _, key := range []string{"site_client", "crm_client"} {
			var card map[string]json.RawMessage
			if err := json.Unmarshal(body[key], &card); err != nil {
				t.Fatal(err)
			}
			keys := []string{"id", "full_name", "birthday"}
			if key == "crm_client" {
				keys = append(keys, "bitrix_url")
			}
			assertKeys(t, card, keys)
			if string(card["id"]) != `"1"` || string(card["full_name"]) == `""` {
				t.Fatalf("invalid %s: %s", key, body[key])
			}
			if a.Status == "requires_confirmation" && string(card["birthday"]) != "null" {
				t.Fatalf("%s birthday: %s", key, card["birthday"])
			}
		}
		assertAssessmentChecks(t, body["checks"])
		return a
	}
	ready := assess()
	if ready.Status != "ready" || ready.ConfirmationRequired || ready.Token == nil || ready.ExpiresAt == nil || len(ready.Checks) != 3 || ready.BlockedReasons == nil {
		t.Fatalf("ready: %+v", ready)
	}
	site.found.ShortName = "Ваня"
	site.found.Birthday = nil
	crm.found.Birthday = nil
	a := assess()
	if a.Status != "requires_confirmation" || !a.ConfirmationRequired || a.Checks[1].Code != "alias_match" || a.Checks[2].Code != "missing" {
		t.Fatalf("assessment: %+v", a)
	}
	rec := do(t, srv, http.MethodGet, "/api/v1/site-clients/1", "")
	if !strings.Contains(rec.Body.String(), "\"birthday\":null") {
		t.Fatalf("birthday: %s", rec.Body)
	}
	create := func(token *string, confirmed bool, reason string, status int, code string) {
		t.Helper()
		body, err := json.Marshal(handlers.CreateRequest{CRMID: "1", SiteID: "1", AssessmentToken: token, Confirmed: &confirmed, Reason: reason})
		if err != nil {
			t.Fatal(err)
		}
		rec := do(t, srv, http.MethodPost, linksPath, string(body))
		if rec.Code != status || code != "" && errCode(t, rec) != code {
			t.Fatalf("want %d %s, got %d %s", status, code, rec.Code, rec.Body)
		}
	}
	create(nil, true, "Проверено", 400, "assessment_token_required")
	create(a.Token, false, "", 422, "confirmation_required")
	create(a.Token, true, strings.Repeat("я", 1001), 400, "invalid_confirmation")
	create(a.Token, true, "Проверено", 201, "")
	site.found = validSite
	crm.found = validCRM
	create(a.Token, true, "Проверено", 409, "assessment_stale")
	create(ready.Token, true, "Проверено", 400, "invalid_confirmation")
	clock.now = clock.now.Add(5 * time.Minute)
	create(ready.Token, false, "", 409, "assessment_expired")
	crm.getErr = client.ErrCRMNotFound
	bad := "invalid-token"
	create(&bad, false, "", 400, "invalid_assessment_token")
	site.getErr = client.ErrSiteNotFound
	links.crmBusy = true
	blocked := assess()
	if blocked.Status != "blocked" || blocked.Checks == nil || len(blocked.Checks) != 0 || blocked.Token != nil || blocked.ExpiresAt != nil || blocked.ConfirmationRequired || strings.Join(blocked.BlockedReasons, ",") != "crm_not_found,site_not_found" {
		t.Fatalf("blocked: %+v", blocked)
	}
	crm.getErr = nil
	site.getErr = nil
	links.siteBusy = true
	blocked = assess()
	if strings.Join(blocked.BlockedReasons, ",") != "crm_already_linked,site_already_linked" {
		t.Fatalf("occupied: %+v", blocked)
	}
	for _, path := range []string{assessmentPath, linksPath} {
		for _, size := range []int{16 * 1024, 16*1024 + 1} {
			want := 413
			if size == 16*1024 {
				want = 400
				if path == assessmentPath {
					want = 200
				}
			}
			rec := do(t, srv, http.MethodPost, path, pairJSON+strings.Repeat(" ", size-len(pairJSON)))
			if rec.Code != want {
				t.Fatalf("%s %d bytes: %d %s", path, size, rec.Code, rec.Body)
			}
		}
	}
}

func assertAssessmentChecks(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var checks []map[string]json.RawMessage
	fields := []string{"last_name", "first_name", "birthday"}
	if err := json.Unmarshal(raw, &checks); err != nil || len(checks) != len(fields) {
		t.Fatalf("assessment checks: %s (%v)", raw, err)
	}
	for i, check := range checks {
		assertKeys(t, check, []string{"field", "code"})
		if string(check["field"]) != `"`+fields[i]+`"` {
			t.Fatalf("check %d field: %s, want %s", i, check["field"], fields[i])
		}
	}
}

func TestAssessmentInvalidCRMCard(t *testing.T) {
	crm := &stubCRM{found: validCRM}
	crm.found.ID = "invalid-source-id"
	srv := newParityServer(t, crm, &stubSite{found: validSite}, &stubLink{}, nil)
	rec := do(t, srv, http.MethodPost, assessmentPath, pairJSON)
	if rec.Code != http.StatusBadGateway || errCode(t, rec) != "invalid_source_client_data" {
		t.Fatalf("assessment: %d %s", rec.Code, rec.Body)
	}
}

func TestLinkWorkflowSafeLogs(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	crm := &stubCRM{found: validCRM}
	site := &stubSite{found: validSite}
	links := &stubLink{}
	site.found.ShortName = "Ваня"
	srv := newParityServer(t, crm, site, links, nil)
	rec := do(t, srv, http.MethodPost, assessmentPath, pairJSON)
	var assessment handlers.AssessmentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &assessment); err != nil || assessment.Token == nil {
		t.Fatalf("assessment: %s", rec.Body)
	}
	const reason = "SYNTHETIC_REASON"
	links.createErr = errors.New(reason + " " + *assessment.Token + " " + crm.found.FirstName + " " + crm.found.Birthday.String())
	yes := true
	body, err := json.Marshal(handlers.CreateRequest{CRMID: "1", SiteID: "1", AssessmentToken: assessment.Token, Confirmed: &yes, Reason: reason})
	if err != nil {
		t.Fatal(err)
	}
	rec = do(t, srv, http.MethodPost, linksPath, string(body))
	if rec.Code != 500 || !strings.Contains(logs.String(), "internal_error") {
		t.Fatalf("response %d, log missing error code", rec.Code)
	}
	for _, s := range []string{reason, *assessment.Token, crm.found.FirstName, crm.found.Birthday.String()} {
		if strings.Contains(logs.String(), s) || strings.Contains(rec.Body.String(), s) {
			t.Fatal("sensitive workflow data in logs or error response")
		}
	}
}

func assessmentParityScenarios() []parityScenario {
	const key = "POST " + assessmentPath
	var out []parityScenario
	for _, tc := range []struct {
		status int
		err    error
		body   string
	}{
		{200, nil, pairJSON}, {404, nil, `{"crm_id":"1","site_id":"1","replace_link_id":"11111111-1111-1111-1111-111111111111"}`}, {400, nil, "{}"}, {413, nil, strings.Repeat(" ", 16*1024+1)},
		{499, context.Canceled, pairJSON}, {500, errors.New("source unavailable"), pairJSON},
		{502, client.ErrInvalidSourceData, pairJSON}, {504, context.DeadlineExceeded, pairJSON},
	} {
		out = append(out, parityScenario{name: "оценка " + http.StatusText(tc.status), specKey: key, method: http.MethodPost, path: assessmentPath, body: tc.body, want: tc.status, setup: func(c *stubCRM, _ *stubSite, _ *stubLink) { c.getErr = tc.err }})
	}
	out = append(out, parityScenario{name: "оценка: исправление запрещено", specKey: key, method: http.MethodPost, path: assessmentPath, body: `{"crm_id":"1","site_id":"1","replace_link_id":"invalid"}`, want: 403, wantCode: "correction_forbidden", correctionDisabled: true})
	return append(out, parityScenario{name: "связь: слишком большой запрос", specKey: "POST " + linksPath, method: http.MethodPost, path: linksPath, body: strings.Repeat(" ", 16*1024+1), want: 413})
}

func requireAssessmentToken(t *testing.T, srv http.Handler, pair string) *string {
	t.Helper()
	rec := do(t, srv, http.MethodPost, assessmentPath, pair)
	var assessment handlers.AssessmentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &assessment); err != nil || rec.Code != http.StatusOK || assessment.Token == nil || *assessment.Token == "" {
		t.Fatalf("assessment did not issue a token: HTTP %d status=%s err=%v", rec.Code, assessment.Status, err)
	}
	return assessment.Token
}

// A source error prevents assessment from issuing a token and precedes comparison of fingerprints.
func tokenForFailedSourceRead(t *testing.T, clock ports.Clock, crmID string, siteID int64) *string {
	t.Helper()
	now := clock.Now().UTC()
	codec := outbound.NewHMACToken([32]byte{1}, clock)
	token, err := codec.Issue(t.Context(), ports.TokenClaims{
		CRMID: crmID, SiteID: siteID, IssuedAt: now, ExpiresAt: now.Add(ports.TokenTTL),
		TokenVersion: ports.TokenVersion, RuleVersion: matcher.RuleVersion,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &token
}

func withAssessmentToken(t *testing.T, pair string, token *string) string {
	t.Helper()
	var request handlers.CreateRequest
	if err := json.Unmarshal([]byte(pair), &request); err != nil {
		t.Fatal(err)
	}
	request.AssessmentToken = token
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestCreateLinkRejectsMissingTokenBeforeService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	srv := gin.New()
	srv.Use(gin.RecoveryWithWriter(nil))
	srv.POST(linksPath, handlers.NewLinkHandler(nil, true).CreateLink)
	for _, tc := range []struct{ name, fields, code string }{
		{"omitted", "", "assessment_token_required"},
		{"null", `,"assessment_token":null`, "assessment_token_required"},
		{"empty", `,"assessment_token":""`, "assessment_token_required"},
		{"whitespace", `,"assessment_token":" \u2003 "`, "assessment_token_required"},
		{"number", `,"assessment_token":42`, "invalid_body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, srv, http.MethodPost, linksPath, strings.TrimSuffix(pairJSON, "}")+tc.fields+"}")
			if rec.Code != http.StatusBadRequest || errCode(t, rec) != tc.code {
				t.Fatalf("got %d %s, want 400 %s", rec.Code, rec.Body, tc.code)
			}
		})
	}
}

func TestCreateLinkWithAssessmentTokenHTTP(t *testing.T) {
	for _, tc := range []struct {
		name         string
		manual       bool
		fields, code string
		status       int
		reason       string
		pair         string
		prepare      func(*testing.T, *stubSite, *assessmentClock, *string)
	}{
		{name: "ready", status: 201},
		{name: "foreign pair", status: 400, code: "invalid_assessment_token", pair: `{"crm_id":"1","site_id":"2"}`},
		{name: "bad signature", status: 400, code: "invalid_assessment_token", prepare: func(_ *testing.T, _ *stubSite, _ *assessmentClock, token *string) { *token += "AAA" }},
		{name: "expired", status: 409, code: "assessment_expired", prepare: func(_ *testing.T, _ *stubSite, clock *assessmentClock, _ *string) {
			clock.now = clock.now.Add(ports.TokenTTL)
		}},
		{name: "stale fingerprint", status: 409, code: "assessment_stale", prepare: func(_ *testing.T, site *stubSite, _ *assessmentClock, _ *string) {
			site.found.FullName = " Иван Иванов "
		}},
		{name: "stale rule version", status: 409, code: "assessment_stale", prepare: func(t *testing.T, site *stubSite, clock *assessmentClock, token *string) {
			codec := outbound.NewHMACToken([32]byte{1}, clock)
			claims, err := codec.Verify(t.Context(), *token, "1", 1)
			if err != nil {
				t.Fatal(err)
			}
			claims.RuleVersion = 5
			*token, err = codec.Issue(t.Context(), claims)
			if err != nil {
				t.Fatal(err)
			}
			site.getErr = client.ErrSiteNotFound
		}},
		{name: "no confirmed", manual: true, status: 422, code: "confirmation_required"},
		{name: "reason omitted", manual: true, fields: `,"confirmed":true`, status: 201},
		{name: "reason null", manual: true, fields: `,"confirmed":true,"reason":null`, status: 201},
		{name: "reason empty", manual: true, fields: `,"confirmed":true,"reason":""`, status: 201},
		{name: "reason whitespace", manual: true, fields: `,"confirmed":true,"reason":" \u2003 "`, status: 201},
		{name: "reason not a string", manual: true, fields: `,"confirmed":true,"reason":42`, status: 400, code: "invalid_body"},
		{name: "reason too long", manual: true, fields: `,"confirmed":true,"reason":" ` + strings.Repeat("я", 1001) + ` "`, status: 400, code: "invalid_confirmation"},
		{name: "reason provided", manual: true, reason: "Проверено", fields: `,"confirmed":true,"reason":"  Проверено  "`, status: 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			crm := &stubCRM{found: validCRM}
			site := &stubSite{found: validSite}
			if tc.manual {
				site.found.ShortName = "Ваня"
			}
			links := &stubLink{}
			clock := &assessmentClock{now: time.Unix(2000, 0).UTC()}
			srv := newParityServerWithClock(t, crm, site, links, nil, clock)
			token := requireAssessmentToken(t, srv, pairJSON)
			if tc.prepare != nil {
				tc.prepare(t, site, clock, token)
			}
			pair := tc.pair
			if pair == "" {
				pair = pairJSON
			}
			body := strings.TrimSuffix(withAssessmentToken(t, pair, token), "}") + tc.fields + "}"
			rec := do(t, srv, http.MethodPost, linksPath, body)
			if rec.Code != tc.status || tc.code != "" && errCode(t, rec) != tc.code {
				t.Fatalf("got %d %s, want %d %s", rec.Code, rec.Body, tc.status, tc.code)
			}
			if tc.status != http.StatusCreated {
				if len(links.decisions) != 0 {
					t.Fatalf("rejected save reached repository: %+v", links.decisions)
				}
				return
			}
			if len(links.decisions) != 1 {
				t.Fatalf("writes: %d", len(links.decisions))
			}
			decision := links.decisions[0]
			if decision.CRMID != "1" || decision.SiteID != 1 || decision.RuleVersion != 6 {
				t.Fatalf("decision: %+v", decision)
			}
			audit := decision.Confirmation
			if tc.manual {
				if audit == nil || audit.Reason != tc.reason || !audit.At.Equal(clock.now) || !slices.Equal(audit.Codes, []string{"name:alias_match"}) {
					t.Fatalf("audit: %+v", audit)
				}
			} else if audit != nil {
				t.Fatalf("unexpected ready audit: %+v", audit)
			}
		})
	}
}

func TestCreateLinkWithUnstructuredSiteName(t *testing.T) {
	crm := &stubCRM{found: validCRM}
	site := &stubSite{found: unstructuredAssessmentSite()}
	links := &stubLink{}
	srv := newParityServer(t, crm, site, links, nil)
	token := requireAssessmentToken(t, srv, pairJSON)
	body := withAssessmentToken(t, pairJSON, token)
	rejected := do(t, srv, http.MethodPost, linksPath, body)
	if rejected.Code != http.StatusUnprocessableEntity || errCode(t, rejected) != "confirmation_required" || len(links.decisions) != 0 {
		t.Fatalf("unconfirmed save = %d %s, decisions = %v", rejected.Code, rejected.Body, links.decisions)
	}
	confirmed := do(t, srv, http.MethodPost, linksPath, strings.TrimSuffix(body, "}")+`,"confirmed":true}`)
	if confirmed.Code != http.StatusCreated || len(links.decisions) != 1 {
		t.Fatalf("confirmed save = %d %s, decisions = %v", confirmed.Code, confirmed.Body, links.decisions)
	}
	decision := links.decisions[0]
	if decision.RuleVersion != 6 || decision.Confirmation == nil || !slices.Equal(decision.Confirmation.Codes, []string{"name:unstructured_site_name"}) {
		t.Fatalf("decision = %+v, confirmation = %+v", decision, decision.Confirmation)
	}
}

func TestAssessmentReplacementHTTP(t *testing.T) {
	id := uuid.New()
	for _, tc := range []struct {
		name, field, code string
		status            int
		token             bool
	}{
		{"invalid UUID", ",\"replace_link_id\":\"not-a-uuid\"", "invalid_id", 400, false},
		{"empty UUID", ",\"replace_link_id\":\"\"", "invalid_id", 400, false},
		{"unknown UUID", ",\"replace_link_id\":\"" + uuid.NewString() + "\"", "link_not_found", 404, false},
		{"known UUID", ",\"replace_link_id\":\" " + id.String() + " \"", "", 200, true},
		{"omitted", "", "", 200, false},
		{"null", ",\"replace_link_id\":null", "", 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			links := &stubLink{siteBusy: true, links: []link.ClientLink{{ID: id, CRMID: "old", SiteID: 1}}}
			srv := newParityServer(t, &stubCRM{found: validCRM}, &stubSite{found: validSite}, links, nil)
			rec := do(t, srv, http.MethodPost, assessmentPath, strings.TrimSuffix(pairJSON, "}")+tc.field+"}")
			if rec.Code != tc.status {
				t.Fatalf("HTTP %d, want %d", rec.Code, tc.status)
			}
			if tc.code != "" {
				if errCode(t, rec) != tc.code {
					t.Fatal("wrong error code")
				}
				return
			}
			var result handlers.AssessmentResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || (result.Token != nil) != tc.token {
				t.Fatal("unexpected token")
			}
			if !tc.token && (result.Status != "blocked" || !slices.Equal(result.BlockedReasons, []string{"site_already_linked"})) {
				t.Fatal("legacy occupancy changed")
			}
			assertJSONMatchesSchema(t, responseSchema(t, loadOpenAPIDoc(t), assessmentPath, http.MethodPost, 200, "application/json"), rec.Body.Bytes())
		})
	}
}

func TestAssessmentInvalidReplacementBeforeService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	srv := gin.New()
	srv.POST(assessmentPath, handlers.NewAssessmentHandler(nil, true).Assess)
	for _, body := range []string{
		`{"crm_id":"1","site_id":"1","replace_link_id":"not-a-uuid"}`,
		`{"crm_id":"1","site_id":"1","replace_link_id":"  "}`,
		`{"crm_id":" ","site_id":"bad","replace_link_id":"not-a-uuid"}`,
		`{"crm_id":"","site_id":"","replace_link_id":"not-a-uuid"}`,
	} {
		rec := do(t, srv, http.MethodPost, assessmentPath, body)
		if rec.Code != 400 || errCode(t, rec) != "invalid_id" {
			t.Fatal("invalid IDs must be rejected before calling the service")
		}
	}
}
