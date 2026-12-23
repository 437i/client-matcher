package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	web "github.com/437i/client-matcher/backend/internal/adapters/inbound/http"
	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	outbound "github.com/437i/client-matcher/backend/internal/adapters/outbound"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type correctionRepo struct {
	stubLink
	calls          int
	id             uuid.UUID
	actor, comment string
	write          ports.LinkWrite
	err            error
}

func (r *correctionRepo) RevokeLink(_ context.Context, id uuid.UUID, actor, comment string) error {
	r.calls++
	r.id = id
	r.actor = actor
	r.comment = comment
	return r.err
}
func (r *correctionRepo) ReplaceLink(_ context.Context, id uuid.UUID, write ports.LinkWrite, comment string) (link.ClientLink, error) {
	r.calls++
	r.id = id
	r.write = write
	r.comment = comment
	return link.ClientLink{ID: uuid.New(), CRMID: write.Decision.CRMID, SiteID: write.Decision.SiteID}, r.err
}
func correctionServer(t *testing.T, crm ports.CRMReader, site ports.SiteReader, repo ports.MatchingLinkRepo, enabled bool) *gin.Engine {
	t.Helper()
	clock := ports.SystemClock{}
	svc := services.NewClientLinkService(crm, site, repo, outbound.NewHMACToken([32]byte{1}, clock), clock)
	srv, err := web.NewRouter(handlers.NewClientHandler(services.NewClientSearchService(crm, site)), handlers.NewLinkHandler(svc, enabled), handlers.NewAssessmentHandler(svc, enabled), defaultCaseHandler(t), handlers.NewHealthHandler(func(context.Context) error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	return srv
}
func TestCorrectionForbidden(t *testing.T) {
	// Nil sources and repository make any service access fail immediately.
	srv := correctionServer(t, nil, nil, nil, false)
	for _, tc := range []struct{ path, body string }{
		{"/api/v1/links/invalid/revoke", "{"},
		{"/api/v1/links/invalid/replace", strings.Repeat("x", 17000)},
		{assessmentPath, "{\"replace_link_id\":\"invalid\"}"},
		{assessmentPath, "{\"replace_link_id\":123,\"crm_id\":false}"},
	} {
		rec := do(t, srv, http.MethodPost, tc.path, tc.body)
		if rec.Code != 403 || errCode(t, rec) != "correction_forbidden" {
			t.Fatalf("%s: %d %s", tc.path, rec.Code, rec.Body)
		}
		assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
	}
	srv = correctionServer(t, &stubCRM{found: validCRM}, &stubSite{found: validSite}, &stubLink{}, false)
	if rec := do(t, srv, http.MethodPost, assessmentPath, pairJSON); rec.Code != 200 {
		t.Fatalf("ordinary assessment: %d", rec.Code)
	}
}
func TestRevokeLinkHTTP(t *testing.T) {
	id := uuid.New()
	for _, tc := range []struct {
		name, body, comment, code string
		err                       error
		status                    int
	}{
		{"trim", "{\"comment\":\"  текст  \"}", "текст", "", nil, 204},
		{"empty", "", "", "", nil, 204}, {"spaces", "   ", "", "", nil, 204}, {"null", "null", "", "", nil, 204},
		{"invalid", "{", "", "invalid_body", nil, 400},
		{"large", strings.Repeat(" ", 16385), "", "request_too_large", nil, 413},
		{"not found", "{}", "", "link_not_found", link.ErrNotFound, 404},
		{"1000 runes", "{\"comment\":\"" + strings.Repeat("я", 1000) + "\"}", strings.Repeat("я", 1000), "", nil, 204},
		{"1001 runes", "{\"comment\":\"" + strings.Repeat("я", 1001) + "\"}", "", "invalid_comment", nil, 400},
		{"NUL", "{\"comment\":\"\\u0000\"}", "", "invalid_comment", nil, 400},
		{"canceled", "{}", "", "request_canceled", context.Canceled, 499},
		{"timeout", "{}", "", "timeout", context.DeadlineExceeded, 504},
		{"internal", "{}", "", "internal_error", errors.New("synthetic SQL secret"), 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &correctionRepo{err: tc.err}
			srv := correctionServer(t, nil, nil, repo, true)
			rec := do(t, srv, http.MethodPost, "/api/v1/links/"+id.String()+"/revoke", tc.body)
			if rec.Code != tc.status {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			if tc.status == 204 {
				if rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") != "no-store" || repo.calls != 1 || repo.id != id || repo.actor != "" || repo.comment != tc.comment {
					t.Fatal("invalid revoke result")
				}
			} else {
				var resp handlers.ErrorResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
					t.Fatalf("decode error response %q: %v", rec.Body.String(), err)
				}
				if resp.Code != tc.code || (tc.code == "invalid_body" && resp.Message != "Проверьте запрос") {
					t.Fatal("wrong error response")
				}
			}
		})
	}
	srv := correctionServer(t, nil, nil, nil, true)
	for _, action := range []string{"revoke", "replace"} {
		rec := do(t, srv, http.MethodPost, "/api/v1/links/invalid/"+action, "{}")
		if rec.Code != 400 || errCode(t, rec) != "invalid_id" || !strings.Contains(rec.Body.String(), "Некорректный ID связи") {
			t.Fatal("invalid UUID response")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/links/"+id.String()+"/revoke", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 499 {
		t.Fatalf("canceled request: %d", rec.Code)
	}
}
func TestReplaceLinkHTTP(t *testing.T) {
	id := uuid.New()
	path := "/api/v1/links/" + id.String() + "/replace"
	for _, tc := range []struct {
		name, code string
		err        error
		status     int
	}{
		{"success", "", nil, 201}, {"not found", "link_not_found", link.ErrNotFound, 404},
		{"crm busy", "crm_already_linked", link.ErrCRMAlreadyLinked, 409}, {"site busy", "site_already_linked", link.ErrSiteAlreadyLinked, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &correctionRepo{err: tc.err}
			srv := correctionServer(t, &stubCRM{found: validCRM}, &stubSite{found: validSite}, repo, true)
			token := requireAssessmentToken(t, srv, pairJSON)
			body, _ := json.Marshal(map[string]any{"crm_id": " 1 ", "site_id": " 1 ", "assessment_token": " " + *token + " ", "comment": " текст ", "decision_origin": "automatic", "actor_ref": "fake", "automatic_lease": map[string]any{"owner": "fake"}})
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body)))
			req.Header.Set("X-Actor", "fake")
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			if repo.calls != 1 || repo.id != id || repo.comment != "текст" || repo.write.Decision.CRMID != "1" || repo.write.Decision.SiteID != 1 || repo.write.AutomaticLease != nil || repo.write.ActorRef != "" {
				t.Fatal("wrong manual write")
			}
			if tc.status == 201 {
				if rec.Header().Get("Cache-Control") != "no-store" {
					t.Fatal("missing no-store")
				}
				assertJSONMatchesSchema(t, responseSchema(t, loadOpenAPIDoc(t), "/api/v1/links/{id}/replace", http.MethodPost, 201, "application/json"), rec.Body.Bytes())
			} else if errCode(t, rec) != tc.code {
				t.Fatal("wrong error code")
			}
		})
	}
	srv := correctionServer(t, nil, nil, nil, true)
	for _, tc := range []struct {
		body, code string
		status     int
	}{
		{"{}", "invalid_body", 400}, {pairJSON, "invalid_body", 400}, {"{", "invalid_body", 400},
		{"{\"crm_id\":\"1\",\"site_id\":\"1\",\"assessment_token\":\"  \"}", "assessment_token_required", 400},
		{strings.Repeat(" ", 16385), "request_too_large", 413},
	} {
		rec := do(t, srv, http.MethodPost, path, tc.body)
		if rec.Code != tc.status || errCode(t, rec) != tc.code {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
}

func TestCorrectionOpenAPI(t *testing.T) {
	doc := loadOpenAPIDoc(t)
	for _, tc := range []struct {
		action   string
		status   int
		required bool
		errors   []int
	}{
		{"revoke", 204, false, []int{400, 403, 404, 413, 499, 500, 504}},
		{"replace", 201, true, []int{400, 403, 404, 409, 413, 422, 499, 500, 502, 503, 504}},
	} {
		path := "/api/v1/links/{id}/" + tc.action
		op := doc.Paths.Find(path).Post
		if op.RequestBody.Value.Required != tc.required {
			t.Fatal("request body required mismatch")
		}
		if tc.status == 204 && len(op.Responses.Status(204).Value.Content) != 0 {
			t.Fatal("204 body")
		}
		if tc.status == 201 && schemaRefOf(op.Responses.Status(201).Value) != "#/components/schemas/handlers.LinkResponse" {
			t.Fatal("201 schema")
		}
		for _, status := range tc.errors {
			responseSchema(t, doc, path, http.MethodPost, status, "application/json")
		}
	}
}

func TestReplaceValidationAndSafeErrors(t *testing.T) {
	path := "/api/v1/links/" + uuid.NewString() + "/replace"
	for _, tc := range []struct {
		name, code, reason, comment string
		mismatch, stale, confirmed  bool
		status                      int
	}{
		{name: "stale", code: "assessment_stale", stale: true, status: 409},
		{name: "confirmation required", code: "confirmation_required", mismatch: true, status: 422},
		{name: "invalid confirmation", code: "invalid_confirmation", confirmed: true, status: 400},
		{name: "invalid reason", code: "invalid_confirmation", mismatch: true, confirmed: true, reason: strings.Repeat("я", 1001), status: 400},
		{name: "invalid comment", code: "invalid_comment", comment: strings.Repeat("я", 1001), status: 400},
		{name: "confirmed", mismatch: true, confirmed: true, reason: " причина ", comment: " исправление ", status: 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			crm := &stubCRM{found: validCRM}
			site := &stubSite{found: validSite}
			repo := &correctionRepo{}
			if tc.mismatch {
				site.found.ShortName = "Ваня"
			}
			srv := correctionServer(t, crm, site, repo, true)
			token := requireAssessmentToken(t, srv, pairJSON)
			if tc.stale {
				site.found.FullName = "Пётр Иванов"
			}
			body, _ := json.Marshal(map[string]any{"crm_id": "1", "site_id": "1", "assessment_token": token, "confirmed": tc.confirmed, "reason": tc.reason, "comment": tc.comment})
			rec := do(t, srv, http.MethodPost, path, string(body))
			if rec.Code != tc.status {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			if tc.status == 201 {
				if repo.calls != 1 || repo.write.Decision.Confirmation == nil || repo.write.Decision.Confirmation.Reason != "причина" || repo.comment != "исправление" {
					t.Fatal("confirmation lost")
				}
			} else if repo.calls != 0 || errCode(t, rec) != tc.code {
				t.Fatal("invalid replacement reached repository")
			}
		})
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	repo := &correctionRepo{}
	srv := correctionServer(t, &stubCRM{found: validCRM}, &stubSite{found: validSite}, repo, true)
	token := requireAssessmentToken(t, srv, pairJSON)
	markers := []string{*token, "https://synthetic.invalid/rest/1/secret/", "SELECT synthetic_private", "SYNTHETIC_PERSON"}
	repo.err = errors.New(strings.Join(markers, " "))
	rec := do(t, srv, http.MethodPost, path, withAssessmentToken(t, pairJSON, token))
	if rec.Code != 500 || !strings.Contains(logs.String(), "internal_error") {
		t.Fatal("missing safe error")
	}
	for _, marker := range markers {
		if strings.Contains(logs.String(), marker) || strings.Contains(rec.Body.String(), marker) {
			t.Fatal("sensitive marker leaked")
		}
	}
}
