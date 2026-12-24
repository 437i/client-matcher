package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/gin-gonic/gin"

	web "github.com/437i/client-matcher/backend/internal/adapters/inbound/http"
	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	tokenOutbound "github.com/437i/client-matcher/backend/internal/adapters/outbound"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/openapi"
	"github.com/google/uuid"
)

func assertJSONMatchesSchema(t *testing.T, schema *openapi3.Schema, body []byte) {
	t.Helper()
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatalf("decode response JSON: %v", err)
	}
	if err := schema.VisitJSON(value); err != nil {
		t.Fatalf("response does not match schema: %v", err)
	}
}

func responseSchema(t *testing.T, doc *openapi3.T, path, method string, status int, media string) *openapi3.Schema {
	t.Helper()
	item := doc.Paths.Find(path)
	if item == nil {
		t.Fatalf("path %s missing from spec", path)
	}
	var op *openapi3.Operation
	switch method {
	case http.MethodGet:
		op = item.Get
	case http.MethodPost:
		op = item.Post
	}
	if op == nil {
		t.Fatalf("%s %s missing from spec", method, path)
	}
	response := op.Responses.Status(status)
	if response == nil || response.Value == nil {
		t.Fatalf("%s %s %d missing from spec", method, path, status)
	}
	content := response.Value.Content[media]
	if content == nil || content.Schema == nil || content.Schema.Value == nil {
		t.Fatalf("%s %s %d %s schema missing", method, path, status, media)
	}
	return content.Schema.Value
}

// Тесты сверяют спецификацию OpenAPI с поведением обработчиков.
//
// Статусы выведены из общего мэппинга ошибок handlers/response.go: отменённый
// или превышенный по времени запрос даёт 499 и 504, доменные ошибки — свои
// коды, всё остальное — 500. Если обработчик начнёт отдавать новый статус,
// спецификация перестанет совпадать с поведением и тест упадёт.

// errorSchemaRef — схема общего формата ошибки API.
const errorSchemaRef = "#/components/schemas/handlers.ErrorResponse"

// stubCRM, stubSite и stubLink — источники данных, которые отдают заданную
// ошибку или заданную запись.
type stubCRM struct {
	searchErr error
	getErr    error
	found     client.CRMClient
	getCalls  int
}

func (s *stubCRM) Search(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error) {
	if s.searchErr != nil {
		return nil, s.searchErr
	}
	return []client.CRMClient{s.found}, nil
}

func (s *stubCRM) GetByID(context.Context, string) (client.CRMClient, error) {
	s.getCalls++
	if s.getErr != nil {
		return client.CRMClient{}, s.getErr
	}
	return s.found, nil
}

type stubSite struct {
	getErr error
	found  client.SiteClient
}

func (s *stubSite) GetByID(context.Context, int64) (client.SiteClient, error) {
	if s.getErr != nil {
		return client.SiteClient{}, s.getErr
	}
	return s.found, nil
}

type stubLink struct {
	crmBusy, siteBusy bool
	createErr         error
	listErr           error
	links             []link.ClientLink
	decisions         []link.Decision
	writes            []ports.LinkWrite
}

func (*stubLink) Create(context.Context, link.Decision) (link.ClientLink, error) {
	panic("unexpected legacy create")
}

func (s *stubLink) SaveLink(_ context.Context, write ports.LinkWrite) (link.ClientLink, error) {
	if s.createErr != nil {
		return link.ClientLink{}, s.createErr
	}
	s.writes = append(s.writes, write)
	s.decisions = append(s.decisions, write.Decision)
	return link.ClientLink{}, nil
}

func (*stubLink) WasPairRevoked(context.Context, int64, string) (bool, error) {
	return false, nil
}

func (s *stubLink) List(context.Context) ([]link.ClientLink, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.links, nil
}

var (
	validCRM = client.CRMClient{SourceFullName: "Иванов Иван", FirstName: "Иван",
		ID:       "1",
		LastName: "Иванов",
		Birthday: &client.Date{Year: 1990, Month: 1, Day: 1},
	}
	validSite = client.SiteClient{ShortName: "Иван",
		ID:       1,
		LastName: "Иванов",
		Birthday: &client.Date{Year: 1990, Month: 1, Day: 1},
	}
)

// parityScenario — один проверяемый вызов: источники настроены так, чтобы
// обработчик вернул ожидаемый статус.
type parityScenario struct {
	name               string
	specKey            string
	method             string
	path               string
	body               string
	setup              func(crm *stubCRM, site *stubSite, links *stubLink)
	withToken          bool
	afterAssessment    func(crm *stubCRM, site *stubSite, links *stubLink)
	health             error
	correctionDisabled bool
	want               int
	wantCode           string
}

func parityScenarios() []parityScenario {
	return []parityScenario{
		{
			name: "поиск: успех", specKey: "GET /api/v1/crm-clients",
			method: http.MethodGet, path: "/api/v1/crm-clients?q=иван", want: http.StatusOK,
		},
		{
			name: "поиск: пустой запрос", specKey: "GET /api/v1/crm-clients",
			method: http.MethodGet, path: "/api/v1/crm-clients?q=%20", want: http.StatusBadRequest,
		},
		{
			name: "поиск: запрос отменён", specKey: "GET /api/v1/crm-clients",
			method: http.MethodGet, path: "/api/v1/crm-clients?q=иван", want: 499,
			setup: func(crm *stubCRM, _ *stubSite, _ *stubLink) {
				crm.searchErr = context.Canceled
			},
		},
		{
			name: "поиск: время ожидания истекло", specKey: "GET /api/v1/crm-clients",
			method: http.MethodGet, path: "/api/v1/crm-clients?q=иван", want: 504,
			setup: func(crm *stubCRM, _ *stubSite, _ *stubLink) {
				crm.searchErr = context.DeadlineExceeded
			},
		},
		{
			name: "поиск: источник недоступен", specKey: "GET /api/v1/crm-clients",
			method: http.MethodGet, path: "/api/v1/crm-clients?q=иван", want: http.StatusInternalServerError,
			setup: func(crm *stubCRM, _ *stubSite, _ *stubLink) {
				crm.searchErr = errors.New("crm недоступен")
			},
		},
		{
			name: "поиск: сбой поиска CRM", specKey: "GET /api/v1/crm-clients",
			method: http.MethodGet, path: "/api/v1/crm-clients?q=иван", want: http.StatusBadGateway,
			wantCode: "crm_search_failed",
			setup: func(crm *stubCRM, _ *stubSite, _ *stubLink) {
				crm.searchErr = ports.ErrCRMSearchFailed
			},
		},
		{
			name: "поиск: CRM недоступна", specKey: "GET /api/v1/crm-clients",
			method: http.MethodGet, path: "/api/v1/crm-clients?q=иван", want: http.StatusServiceUnavailable,
			wantCode: "crm_source_unavailable",
			setup: func(crm *stubCRM, _ *stubSite, _ *stubLink) {
				crm.searchErr = ports.ErrCRMSourceUnavailable
			},
		},

		{
			name: "клиент сайта: успех", specKey: "GET /api/v1/site-clients/{id}",
			method: http.MethodGet, path: "/api/v1/site-clients/1", want: http.StatusOK,
		},
		{
			name: "клиент сайта: пустой id", specKey: "GET /api/v1/site-clients/{id}",
			method: http.MethodGet, path: "/api/v1/site-clients/%20", want: http.StatusBadRequest,
		},
		{
			name: "клиент сайта: не найден", specKey: "GET /api/v1/site-clients/{id}",
			method: http.MethodGet, path: "/api/v1/site-clients/1", want: http.StatusNotFound,
			setup: func(_ *stubCRM, site *stubSite, _ *stubLink) {
				site.getErr = client.ErrSiteNotFound
			},
		},
		{
			name: "клиент сайта: запрос отменён", specKey: "GET /api/v1/site-clients/{id}",
			method: http.MethodGet, path: "/api/v1/site-clients/1", want: 499,
			setup: func(_ *stubCRM, site *stubSite, _ *stubLink) {
				site.getErr = context.Canceled
			},
		},
		{
			name: "клиент сайта: время ожидания истекло", specKey: "GET /api/v1/site-clients/{id}",
			method: http.MethodGet, path: "/api/v1/site-clients/1", want: 504,
			setup: func(_ *stubCRM, site *stubSite, _ *stubLink) {
				site.getErr = context.DeadlineExceeded
			},
		},
		{
			name: "клиент сайта: источник недоступен", specKey: "GET /api/v1/site-clients/{id}",
			method: http.MethodGet, path: "/api/v1/site-clients/1", want: http.StatusInternalServerError,
			setup: func(_ *stubCRM, site *stubSite, _ *stubLink) {
				site.getErr = errors.New("сайт недоступен")
			},
		},

		{
			name: "клиент сайта: некорректные данные", specKey: "GET /api/v1/site-clients/{id}",
			method: http.MethodGet, path: "/api/v1/site-clients/1", want: http.StatusBadGateway,
			setup: func(_ *stubCRM, site *stubSite, _ *stubLink) { site.getErr = client.ErrInvalidSourceData },
		},
		{
			name: "клиент сайта: SITE недоступен", specKey: "GET /api/v1/site-clients/{id}",
			method: http.MethodGet, path: "/api/v1/site-clients/1", want: http.StatusServiceUnavailable,
			wantCode: "site_source_unavailable",
			setup: func(_ *stubCRM, site *stubSite, _ *stubLink) {
				site.getErr = ports.ErrSiteSourceUnavailable
			},
		},

		{
			name: "оценка: CRM недоступна", specKey: "POST " + assessmentPath,
			method: http.MethodPost, path: assessmentPath, body: pairJSON, want: http.StatusServiceUnavailable,
			setup: func(crm *stubCRM, _ *stubSite, _ *stubLink) {
				crm.getErr = ports.ErrCRMSourceUnavailable
			},
		},
		{
			name: "оценка: SITE недоступен", specKey: "POST " + assessmentPath,
			method: http.MethodPost, path: assessmentPath, body: pairJSON, want: http.StatusServiceUnavailable,
			setup: func(_ *stubCRM, site *stubSite, _ *stubLink) {
				site.getErr = ports.ErrSiteSourceUnavailable
			},
		},

		{
			name: "связь: успех", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: pairJSON, withToken: true,
			want: http.StatusCreated,
		},
		{
			name: "связь: некорректное тело", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: `{`, want: http.StatusBadRequest,
		},
		{
			name: "связь: пустой id", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: `{"crm_id":" ","site_id":"1"}`,
			want: http.StatusBadRequest,
		},
		{
			name: "связь: клиента CRM нет", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: pairJSON, withToken: true,
			want: http.StatusNotFound,
			afterAssessment: func(crm *stubCRM, _ *stubSite, _ *stubLink) {
				crm.getErr = client.ErrCRMNotFound
			},
		},
		{
			name: "связь: клиента сайта нет", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: pairJSON, withToken: true,
			want: http.StatusNotFound,
			afterAssessment: func(_ *stubCRM, site *stubSite, _ *stubLink) {
				site.getErr = client.ErrSiteNotFound
			},
		},
		{
			name: "связь: фамилии не совпадают", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: pairJSON, withToken: true,
			want: http.StatusUnprocessableEntity,
			setup: func(_ *stubCRM, site *stubSite, _ *stubLink) {
				site.found = client.SiteClient{
					ID: 1, LastName: "Петров",
					Birthday: &client.Date{Year: 1990, Month: 1, Day: 1},
				}
			},
		},
		{
			name: "связь: пустая фамилия", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: pairJSON, withToken: true,
			want: 422,
			setup: func(_ *stubCRM, site *stubSite, _ *stubLink) {
				site.found = client.SiteClient{ID: 1, Birthday: &client.Date{Year: 1990, Month: 1, Day: 1}}
			},
		},
		{
			name: "связь: некорректная дата рождения", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: pairJSON, withToken: true,
			want: http.StatusBadGateway,
			afterAssessment: func(crm *stubCRM, _ *stubSite, _ *stubLink) {
				crm.found.Birthday = &client.Date{}
			},
		},
		{
			name: "связь: CRM недоступна", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: pairJSON, withToken: true,
			want: http.StatusServiceUnavailable, wantCode: "crm_source_unavailable",
			afterAssessment: func(crm *stubCRM, _ *stubSite, _ *stubLink) {
				crm.getErr = ports.ErrCRMSourceUnavailable
			},
		},
		{
			name: "связь: уже связана", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: pairJSON, withToken: true,
			want: http.StatusConflict,
			afterAssessment: func(_ *stubCRM, _ *stubSite, links *stubLink) {
				links.createErr = link.ErrCRMAlreadyLinked
			},
		},
		{
			name: "связь: запрос отменён", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: pairJSON, withToken: true,
			want: 499,
			afterAssessment: func(crm *stubCRM, _ *stubSite, _ *stubLink) {
				crm.getErr = context.Canceled
			},
		},
		{
			name: "связь: время ожидания истекло", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: pairJSON, withToken: true,
			want: 504,
			afterAssessment: func(crm *stubCRM, _ *stubSite, _ *stubLink) {
				crm.getErr = context.DeadlineExceeded
			},
		},
		{
			name: "связь: база недоступна", specKey: "POST /api/v1/links",
			method: http.MethodPost, path: "/api/v1/links", body: pairJSON, withToken: true,
			want: http.StatusInternalServerError,
			afterAssessment: func(_ *stubCRM, _ *stubSite, links *stubLink) {
				links.createErr = errors.New("база недоступна")
			},
		},

		{
			name: "список связей: успех", specKey: "GET /api/v1/links",
			method: http.MethodGet, path: "/api/v1/links", want: http.StatusOK,
		},
		{
			name: "список связей: запрос отменён", specKey: "GET /api/v1/links",
			method: http.MethodGet, path: "/api/v1/links", want: 499,
			setup: func(_ *stubCRM, _ *stubSite, links *stubLink) {
				links.listErr = context.Canceled
			},
		},
		{
			name: "список связей: время ожидания истекло", specKey: "GET /api/v1/links",
			method: http.MethodGet, path: "/api/v1/links", want: 504,
			setup: func(_ *stubCRM, _ *stubSite, links *stubLink) {
				links.listErr = context.DeadlineExceeded
			},
		},
		{
			name: "список связей: некорректные данные CRM", specKey: "GET /api/v1/links",
			method: http.MethodGet, path: "/api/v1/links", want: http.StatusBadGateway,
			wantCode: "invalid_source_client_data",
			setup: func(crm *stubCRM, _ *stubSite, links *stubLink) {
				links.links = []link.ClientLink{{CRMID: validCRM.ID, SiteID: validSite.ID}}
				crm.getErr = client.ErrInvalidSourceData
			},
		},
		{
			name: "список связей: CRM недоступна", specKey: "GET /api/v1/links",
			method: http.MethodGet, path: "/api/v1/links", want: http.StatusServiceUnavailable,
			wantCode: "crm_source_unavailable",
			setup: func(crm *stubCRM, _ *stubSite, links *stubLink) {
				links.links = []link.ClientLink{{CRMID: validCRM.ID, SiteID: validSite.ID}}
				crm.getErr = ports.ErrCRMSourceUnavailable
			},
		},
		{
			name: "список связей: база недоступна", specKey: "GET /api/v1/links",
			method: http.MethodGet, path: "/api/v1/links", want: http.StatusInternalServerError,
			setup: func(_ *stubCRM, _ *stubSite, links *stubLink) {
				links.listErr = errors.New("база недоступна")
			},
		},

		{
			name: "выгрузка CSV: успех", specKey: "GET /api/v1/links/export.csv",
			method: http.MethodGet, path: "/api/v1/links/export.csv", want: http.StatusOK,
			setup: func(_ *stubCRM, _ *stubSite, links *stubLink) {
				links.links = []link.ClientLink{{CRMID: validCRM.ID, SiteID: validSite.ID}}
			},
		},
		{
			name: "выгрузка CSV: некорректные данные", specKey: "GET /api/v1/links/export.csv",
			method: http.MethodGet, path: "/api/v1/links/export.csv", want: http.StatusBadGateway,
			setup: func(crm *stubCRM, _ *stubSite, links *stubLink) {
				links.links = []link.ClientLink{{CRMID: validCRM.ID, SiteID: validSite.ID}}
				crm.getErr = client.ErrInvalidSourceData
			},
		},
		{
			name: "выгрузка CSV: источник недоступен", specKey: "GET /api/v1/links/export.csv",
			method: http.MethodGet, path: "/api/v1/links/export.csv", want: http.StatusServiceUnavailable,
			setup: func(_ *stubCRM, site *stubSite, links *stubLink) {
				links.links = []link.ClientLink{{CRMID: validCRM.ID, SiteID: validSite.ID}}
				site.getErr = ports.ErrSiteSourceUnavailable
			},
		},
		{
			name: "выгрузка CSV: запрос отменён", specKey: "GET /api/v1/links/export.csv",
			method: http.MethodGet, path: "/api/v1/links/export.csv", want: 499,
			setup: func(_ *stubCRM, _ *stubSite, links *stubLink) {
				links.listErr = context.Canceled
			},
		},
		{
			name: "выгрузка CSV: время ожидания истекло", specKey: "GET /api/v1/links/export.csv",
			method: http.MethodGet, path: "/api/v1/links/export.csv", want: 504,
			setup: func(_ *stubCRM, _ *stubSite, links *stubLink) {
				links.listErr = context.DeadlineExceeded
			},
		},
		{
			name: "выгрузка CSV: база недоступна", specKey: "GET /api/v1/links/export.csv",
			method: http.MethodGet, path: "/api/v1/links/export.csv", want: http.StatusInternalServerError,
			setup: func(_ *stubCRM, _ *stubSite, links *stubLink) {
				links.listErr = errors.New("база недоступна")
			},
		},

		{
			name: "healthz: база доступна", specKey: "GET /healthz",
			method: http.MethodGet, path: "/healthz", want: http.StatusOK,
		},
		{
			name: "healthz: база недоступна", specKey: "GET /healthz",
			method: http.MethodGet, path: "/healthz", want: http.StatusServiceUnavailable,
			health: errors.New("база недоступна"),
		},
	}
}

func searchParityScenarios() []parityScenario {
	const candidatesPath = "/api/v1/site-clients/1/candidates"
	const candidatesKey = "GET /api/v1/site-clients/{id}/candidates"
	const manualKey = "POST /api/v1/crm-clients/search"
	const byID = `{"mode":"id","id":"1"}`
	const byName = `{"mode":"name","query":"Иван"}`
	scenarios := []parityScenario{
		{name: "кандидаты SITE: успех", specKey: candidatesKey, method: http.MethodGet, path: candidatesPath, want: http.StatusOK},
		{name: "кандидаты SITE: некорректный ID", specKey: candidatesKey, method: http.MethodGet, path: "/api/v1/site-clients/abc/candidates", want: http.StatusBadRequest},
		{name: "ручной поиск: по ID", specKey: manualKey, method: http.MethodPost, path: manualSearchPath, body: byID, want: http.StatusOK},
		{name: "ручной поиск: по имени", specKey: manualKey, method: http.MethodPost, path: manualSearchPath, body: byName, want: http.StatusOK},
		{name: "ручной поиск: исчерпан бюджет страниц", specKey: manualKey, method: http.MethodPost, path: manualSearchPath, body: byName, want: http.StatusOK,
			setup: func(crm *stubCRM, _ *stubSite, _ *stubLink) { crm.searchErr = ports.ErrCRMSearchIncomplete }},
		{name: "ручной поиск: ошибка поиска", specKey: manualKey, method: http.MethodPost, path: manualSearchPath, body: byName, want: http.StatusBadGateway, wantCode: "crm_search_failed",
			setup: func(crm *stubCRM, _ *stubSite, _ *stubLink) { crm.searchErr = ports.ErrCRMSearchFailed }},
		{name: "ручной поиск: некорректное тело", specKey: manualKey, method: http.MethodPost, path: manualSearchPath, body: "{", want: http.StatusBadRequest},
		{name: "ручной поиск: превышен лимит тела", specKey: manualKey, method: http.MethodPost, path: manualSearchPath, body: strings.Repeat(" ", 16*1024+1), want: http.StatusRequestEntityTooLarge},
	}
	for _, failure := range []struct {
		status int
		site   error
		crm    error
	}{
		{http.StatusNotFound, client.ErrSiteNotFound, client.ErrCRMNotFound},
		{499, context.Canceled, context.Canceled},
		{http.StatusInternalServerError, errors.New("ошибка SITE"), errors.New("ошибка CRM")},
		{http.StatusBadGateway, client.ErrInvalidSourceData, ports.ErrCRMSourceInvalidResponse},
		{http.StatusServiceUnavailable, ports.ErrSiteSourceUnavailable, ports.ErrCRMSourceUnavailable},
		{http.StatusGatewayTimeout, context.DeadlineExceeded, context.DeadlineExceeded},
	} {
		scenarios = append(scenarios,
			parityScenario{
				name: "кандидаты SITE: " + strconv.Itoa(failure.status), specKey: candidatesKey,
				method: http.MethodGet, path: candidatesPath, want: failure.status,
				setup: func(_ *stubCRM, site *stubSite, _ *stubLink) { site.getErr = failure.site },
			},
			parityScenario{
				name: "ручной поиск: " + strconv.Itoa(failure.status), specKey: manualKey,
				method: http.MethodPost, path: manualSearchPath, body: byID, want: failure.status,
				setup: func(crm *stubCRM, _ *stubSite, _ *stubLink) { crm.getErr = failure.crm },
			},
		)
	}
	return scenarios
}

func TestSpecDocumentsHandlerStatuses(t *testing.T) {
	doc := loadOpenAPIDoc(t)
	scenarios := append(parityScenarios(), assessmentParityScenarios()...)
	scenarios = append(scenarios, searchParityScenarios()...)

	observed := map[string]map[string]bool{}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			crm := &stubCRM{found: validCRM}
			site := &stubSite{found: validSite}
			links := &stubLink{}
			if sc.setup != nil {
				sc.setup(crm, site, links)
			}

			srv := newParityServer(t, crm, site, links, sc.health)
			if sc.correctionDisabled {
				srv = correctionServer(t, crm, site, links, false)
			}
			body := sc.body
			if sc.withToken {
				body = withAssessmentToken(t, body, requireAssessmentToken(t, srv, body))
			}
			if sc.afterAssessment != nil {
				sc.afterAssessment(crm, site, links)
			}
			rec := do(t, srv, sc.method, sc.path, body)
			if rec.Code != sc.want {
				t.Errorf("статус %d, ожидался %d (тело %s)", rec.Code, sc.want, rec.Body.String())
			}
			if sc.want >= 400 && sc.wantCode != "" {
				if code := errCode(t, rec); code != sc.wantCode {
					t.Errorf("%s: HTTP %d code = %q, want %q", sc.specKey, rec.Code, code, sc.wantCode)
				}
			}
			if sc.want >= 400 && rec.Code == sc.want {
				_, path, _ := strings.Cut(sc.specKey, " ")
				assertJSONMatchesSchema(t, responseSchema(t, doc, path, sc.method, rec.Code, "application/json"), rec.Body.Bytes())
				if strings.HasPrefix(path, "/api/v1/") && path != "/api/v1/links/export.csv" {
					assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
				}
			}
			if sc.path == "/api/v1/links/export.csv" && sc.want >= 400 {
				if rec.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
					rec.Header().Get("Content-Disposition") != "" || rec.Header().Get("Cache-Control") != "" {
					t.Errorf("заголовки ошибки выгрузки: %v", rec.Header())
				}
				assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
			}

			if observed[sc.specKey] == nil {
				observed[sc.specKey] = map[string]bool{}
			}
			observed[sc.specKey][strconv.Itoa(sc.want)] = true
		})
	}

	documented := documentedStatuses(t)
	for specKey, statuses := range observed {
		docStatuses, ok := documented[specKey]
		if !ok {
			t.Errorf("в спецификации нет операции %s", specKey)
			continue
		}
		if !sameStatuses(statuses, docStatuses) {
			t.Errorf("операция %s: обработчик возвращает %v, спецификация описывает %v",
				specKey, sortedKeys(statuses), sortedKeys(docStatuses))
		}
	}
}

func TestSpecContentTypesMatchHandlers(t *testing.T) {
	doc := loadOpenAPIDoc(t)

	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			for status, resp := range op.Responses.Map() {
				want := "application/json"
				if path == "/api/v1/links/export.csv" && status == "200" {
					want = "text/csv"
				}
				got := contentTypes(resp.Value)
				if status == "204" {
					if len(got) != 0 {
						t.Errorf("204 must have no content: %v", got)
					}
					continue
				}
				if len(got) != 1 || got[0] != want {
					t.Errorf("%s %s %s: типы содержимого %v, ожидался %q", method, path, status, got, want)
				}
				if isErrorStatus(status) && strings.HasPrefix(path, "/api/v1") && schemaRefOf(resp.Value) != errorSchemaRef {
					t.Errorf("%s %s %s: схема %q, ожидалась %q",
						method, path, status, schemaRefOf(resp.Value), errorSchemaRef)
				}
			}
		}
	}
}

func TestSpecDocumentsAssessmentSourceUnavailable(t *testing.T) {
	const operation = "POST " + assessmentPath
	doc := loadOpenAPIDoc(t)
	for _, tc := range []struct {
		code string
		crm  *stubCRM
		site *stubSite
	}{
		{
			code: "crm_source_unavailable",
			crm:  &stubCRM{getErr: ports.ErrCRMSourceUnavailable},
			site: &stubSite{found: validSite},
		},
		{
			code: "site_source_unavailable",
			crm:  &stubCRM{found: validCRM},
			site: &stubSite{getErr: ports.ErrSiteSourceUnavailable},
		},
	} {
		t.Run(tc.code, func(t *testing.T) {
			srv := newParityServer(t, tc.crm, tc.site, &stubLink{}, nil)
			rec := do(t, srv, http.MethodPost, assessmentPath, pairJSON)
			if code := errCode(t, rec); rec.Code != http.StatusServiceUnavailable || code != tc.code {
				t.Fatalf("%s: получен %d %s, ожидался 503 %s", operation, rec.Code, code, tc.code)
			}
			assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
			resp := doc.Paths.Find(assessmentPath).Post.Responses.Status(rec.Code)
			if resp == nil || resp.Value == nil {
				t.Fatalf("%s: обработчик вернул %d %s, ответ отсутствует в OpenAPI", operation, rec.Code, tc.code)
			}
		})
	}
}

func unstructuredAssessmentSite() client.SiteClient {
	site := validSite
	site.FullName = "Иван Петрович Иванов"
	site.UnstructuredName = site.FullName
	site.ShortName, site.LastName = "", ""
	return site
}

func TestRuntimeJSONMatchesOpenAPISchemas(t *testing.T) {
	doc := loadOpenAPIDoc(t)
	conflictSchema := doc.Components.Schemas["handlers.AssessmentConflictResponse"].Value.Properties["code"].Value
	for _, code := range []string{"crm_title_uf_conflict", "crm_title_uf_role_uncertain"} {
		for _, candidate := range conflictSchema.Enum {
			if candidate == code {
				t.Errorf("handlers.AssessmentConflictResponse.code must not include legacy UF enum %q", code)
			}
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(*stubCRM, *stubSite, *stubLink)
	}{
		{"ready", nil},
		{"requires_confirmation", func(crm *stubCRM, site *stubSite, _ *stubLink) {
			site.found.ShortName = "Ваня"
			site.found.Birthday = nil
			crm.found.Birthday = nil
		}},
		{"blocked", func(crm *stubCRM, site *stubSite, _ *stubLink) {
			crm.getErr = client.ErrCRMNotFound
			site.getErr = client.ErrSiteNotFound
		}},
		{"conflict", func(crm *stubCRM, _ *stubSite, _ *stubLink) {
			crm.found.SourceFullName = "Иванов Иван"
			crm.found.LastName = "Иванов"
			crm.found.FirstName = "Пётр"
		}},
		{"swapped_roles", func(crm *stubCRM, site *stubSite, _ *stubLink) {
			crm.found.SourceFullName = "Егорова Дарья"
			crm.found.LastName = "Егорова"
			crm.found.FirstName = "Дарья"
			site.found.LastName = "Дарья"
			site.found.ShortName = "Егорова"
		}},
		{"unstructured_site_name", func(_ *stubCRM, site *stubSite, _ *stubLink) {
			site.found = unstructuredAssessmentSite()
		}},
		{"full_name_remainder", func(crm *stubCRM, site *stubSite, _ *stubLink) {
			crm.found.SourceFullName = "Егорова Дарья Лишнее"
			crm.found.LastName = "Егорова"
			crm.found.FirstName = "Дарья"
			site.found.LastName = "Дарья"
			site.found.ShortName = "Егорова"
		}},
	} {
		t.Run("assessment "+tc.name, func(t *testing.T) {
			crm, site, links := &stubCRM{found: validCRM}, &stubSite{found: validSite}, &stubLink{}
			if tc.setup != nil {
				tc.setup(crm, site, links)
			}
			srv := newParityServer(t, crm, site, links, nil)
			rec := do(t, srv, http.MethodPost, assessmentPath, pairJSON)
			if rec.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", rec.Code, rec.Body)
			}
			assertJSONMatchesSchema(t, responseSchema(t, doc, assessmentPath, http.MethodPost, 200, "application/json"), rec.Body.Bytes())
			assertNoExcludedFields(t, rec.Body.Bytes())
			var response map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			assertKeys(t, response, []string{"status", "checks", "confirmation_required", "blocked_reasons", "token", "expires_at", "site_client", "crm_client", "crm_name_conflicts"})
			wantStatus := tc.name
			if tc.name == "conflict" {
				wantStatus = "ready"
			}
			if tc.name == "swapped_roles" || tc.name == "full_name_remainder" || tc.name == "unstructured_site_name" {
				wantStatus = "requires_confirmation"
			}
			if string(response["status"]) != strconv.Quote(wantStatus) {
				t.Fatalf("assessment status = %s, want %s", response["status"], wantStatus)
			}
			var checks []map[string]string
			if err := json.Unmarshal(response["checks"], &checks); err != nil {
				t.Fatal(err)
			}
			if string(response["crm_name_conflicts"]) != "[]" {
				t.Fatalf("unexpected conflicts: %s", response["crm_name_conflicts"])
			}
			if tc.name == "swapped_roles" || tc.name == "full_name_remainder" {
				wantFields := []string{"full_name", "birthday"}
				if tc.name == "full_name_remainder" {
					wantFields = []string{"full_name", "full_name", "birthday"}
				}
				if len(checks) != len(wantFields) {
					t.Fatalf("checks = %v, want fields %v", checks, wantFields)
				}
				for i, field := range wantFields {
					if checks[i]["field"] != field {
						t.Fatalf("check %d = %v, want field %s", i, checks[i], field)
					}
				}
				if checks[0]["code"] != "probable_match" || tc.name == "full_name_remainder" && checks[1]["code"] != "mismatch" {
					t.Fatalf("unexpected checks: %v", checks)
				}
			}
			if tc.name == "unstructured_site_name" {
				if len(checks) != 2 || len(checks[0]) != 2 || len(checks[1]) != 2 ||
					checks[0]["field"] != "full_name" || checks[0]["code"] != "unstructured_site_name" ||
					checks[1]["field"] != "birthday" || checks[1]["code"] != "exact" ||
					string(response["confirmation_required"]) != "true" {
					t.Fatalf("assessment = %s", rec.Body)
				}
				assertJSONKeys(t, response["site_client"], []string{"id", "full_name", "birthday"})
				var siteSnapshot struct {
					FullName string `json:"full_name"`
				}
				if err := json.Unmarshal(response["site_client"], &siteSnapshot); err != nil || siteSnapshot.FullName != site.found.FullName {
					t.Fatalf("site snapshot = %s, error = %v", response["site_client"], err)
				}
			}
			if tc.name != "blocked" && len(checks) == 0 {
				t.Fatal("active assessment has no checks")
			}
			for _, value := range checks {
				assertEnum(t, doc, "handlers.AssessmentCheckResponse", "code", value["code"])
				assertEnum(t, doc, "handlers.AssessmentCheckResponse", "field", value["field"])
			}
			if tc.name == "blocked" {
				for _, key := range []string{"site_client", "crm_client", "token", "expires_at"} {
					if string(response[key]) != "null" {
						t.Errorf("blocked %s = %s", key, response[key])
					}
				}
				if string(response["checks"]) != "[]" || string(response["crm_name_conflicts"]) != "[]" {
					t.Errorf("blocked collections are not empty: %s", rec.Body)
				}
				var reasons []string
				if err := json.Unmarshal(response["blocked_reasons"], &reasons); err != nil {
					t.Fatal(err)
				}
				if len(reasons) == 0 {
					t.Errorf("blocked_reasons is empty")
				}
			}
			if tc.name == "conflict" {
				if strings.Contains(rec.Body.String(), crm.found.FirstName) {
					t.Fatal("assessment exposes raw CRM first name")
				}
			}
		})
	}

	for _, tc := range []struct {
		name           string
		crmErr         error
		site           client.SiteClient
		empty          bool
		status, reason string
	}{
		{"completed with candidates", nil, client.SiteClient{ID: 1, FullName: "Иван Иванов", Birthday: validSite.Birthday}, false, "completed", ""},
		{"completed empty", nil, client.SiteClient{ID: 1, FullName: "Иван Иванов"}, true, "completed", ""},
		{"not performed", nil, client.SiteClient{ID: 1}, true, "not_performed", "no_searchable_name"},
		{"partial read failed", errors.Join(ports.ErrCRMSearchIncomplete, ports.ErrCRMSearchReadFailed, ports.ErrCRMSourceUnavailable), client.SiteClient{ID: 1, FullName: "Иван Иванов"}, false, "partial", "read_failed"},
	} {
		t.Run("candidates "+tc.name, func(t *testing.T) {
			crm := &siteCandidateCRM{searchErr: tc.crmErr}
			if !tc.empty {
				crm.results = []client.CRMClient{validCRM}
			}
			srv := newParityServer(t, crm, &stubSite{found: tc.site}, &stubLink{}, nil)
			rec := do(t, srv, http.MethodGet, "/api/v1/site-clients/1/candidates", "")
			if rec.Code != 200 {
				t.Fatalf("HTTP %d: %s", rec.Code, rec.Body)
			}
			assertJSONMatchesSchema(t, responseSchema(t, doc, "/api/v1/site-clients/{id}/candidates", http.MethodGet, 200, "application/json"), rec.Body.Bytes())
			assertNoExcludedFields(t, rec.Body.Bytes())
			var response map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			var status string
			if err := json.Unmarshal(response["search_status"], &status); err != nil {
				t.Fatal(err)
			}
			assertEnum(t, doc, "handlers.SiteCandidateSearchResponse", "search_status", status)
			if status != tc.status {
				t.Errorf("search_status = %q, want %q", status, tc.status)
			}
			var candidates []json.RawMessage
			if err := json.Unmarshal(response["candidates"], &candidates); err != nil {
				t.Fatal(err)
			}
			if candidates == nil || tc.empty != (len(candidates) == 0) {
				t.Fatalf("unexpected candidates: %s", response["candidates"])
			}
			if tc.reason != "" {
				var reason string
				if err := json.Unmarshal(response["search_reason"], &reason); err != nil {
					t.Fatal(err)
				}
				assertEnum(t, doc, "handlers.SiteCandidateSearchResponse", "search_reason", reason)
				if reason != tc.reason {
					t.Errorf("search_reason = %q, want %q", reason, tc.reason)
				}
			} else if _, ok := response["search_reason"]; ok {
				t.Error("completed response contains search_reason")
			}
		})
	}

	siteSchema := responseSchema(t, doc, "/api/v1/site-clients/{id}/candidates", http.MethodGet, 200, "application/json")
	if property := siteSchema.Properties["search_reason"]; property == nil || !slices.Equal(property.Value.Enum, []any{"no_searchable_name", "page_budget_exceeded", "query_too_short", "read_failed"}) {
		t.Fatalf("unexpected SITE-first search_reason enum: %+v", property)
	}
	manualSchema := responseSchema(t, doc, manualSearchPath, http.MethodPost, 200, "application/json")
	for field, want := range map[string][]any{"search_status": {"completed", "partial"}, "search_reason": {"page_budget_exceeded", "read_failed"}} {
		property := manualSchema.Properties[field]
		if property == nil || !slices.Equal(property.Value.Enum, want) {
			t.Fatalf("unexpected enum for %s: %+v", field, property)
		}
	}
	required := slices.Clone(manualSchema.Required)
	slices.Sort(required)
	if !slices.Equal(required, []string{"candidates", "search_status"}) {
		t.Fatalf("manual required properties: %v", required)
	}
	for _, tc := range []struct {
		body, status, reason string
		err                  error
		count                int
	}{
		{`{"mode":"name","query":"Иван"}`, "completed", "", nil, 1},
		{`{"mode":"id","id":"1"}`, "completed", "", nil, 1},
		{`{"mode":"name","query":"Иван"}`, "partial", "page_budget_exceeded", ports.ErrCRMSearchIncomplete, 0},
		{`{"mode":"name","query":"Иван"}`, "partial", "read_failed", errors.Join(ports.ErrCRMSearchIncomplete, ports.ErrCRMSearchReadFailed, client.ErrInvalidSourceData), 0},
	} {
		rec := do(t, newParityServer(t, &stubCRM{found: validCRM, searchErr: tc.err}, &stubSite{found: validSite}, &stubLink{}, nil), http.MethodPost, manualSearchPath, tc.body)
		assertManualSearchResult(t, rec, tc.status, tc.reason, tc.count)
		assertJSONMatchesSchema(t, manualSchema, rec.Body.Bytes())
		assertNoExcludedFields(t, rec.Body.Bytes())
	}
	srv := newParityServer(t, &stubCRM{found: validCRM}, &stubSite{found: validSite}, &stubLink{links: []link.ClientLink{{CRMID: "1", SiteID: 1}}}, nil)
	rec := do(t, srv, http.MethodGet, linksPath, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: HTTP %d: %s", linksPath, rec.Code, rec.Body)
	}
	assertJSONMatchesSchema(t, responseSchema(t, doc, linksPath, http.MethodGet, 200, "application/json"), rec.Body.Bytes())
	var links []json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &links); err != nil || len(links) != 1 {
		t.Fatalf("expected one saved link, got %s (%v)", rec.Body, err)
	}
	assertJSONKeys(t, links[0], []string{"id", "crm_id", "site_id", "created_at", "crm_title", "crm_birthday"})
}

func TestSuccessfulResponsesMatchOpenAPISchemas(t *testing.T) {
	doc := loadOpenAPIDoc(t)
	const crmPath = "/api/v1/crm-clients"
	const crmQueryPath = crmPath + "?q=иван"

	t.Run("GET "+crmPath+" with results", func(t *testing.T) {
		srv := newParityServer(t, &stubCRM{found: validCRM}, &stubSite{found: validSite}, &stubLink{}, nil)
		rec := do(t, srv, http.MethodGet, crmQueryPath, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP %d, want %d: %s", rec.Code, http.StatusOK, rec.Body)
		}
		assertJSONMatchesSchema(t, responseSchema(t, doc, crmPath, http.MethodGet, http.StatusOK, "application/json"), rec.Body.Bytes())
		assertNoExcludedFields(t, rec.Body.Bytes())
		var cards []json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &cards); err != nil || len(cards) == 0 {
			t.Fatalf("expected a nonempty CRM card array, got %s (%v)", rec.Body, err)
		}
		assertJSONKeys(t, cards[0], []string{"id", "full_name", "birthday", "bitrix_url"})
	})

	t.Run("GET "+crmPath+" without results", func(t *testing.T) {
		srv := newParityServer(t, &siteCandidateCRM{results: nil}, &stubSite{found: validSite}, &stubLink{}, nil)
		rec := do(t, srv, http.MethodGet, crmQueryPath, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP %d, want %d: %s", rec.Code, http.StatusOK, rec.Body)
		}
		assertJSONMatchesSchema(t, responseSchema(t, doc, crmPath, http.MethodGet, http.StatusOK, "application/json"), rec.Body.Bytes())
		var cards []json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &cards); err != nil || cards == nil || len(cards) != 0 {
			t.Fatalf("expected [], got %s (%v)", rec.Body, err)
		}
	})

	t.Run("GET /api/v1/site-clients/{id}", func(t *testing.T) {
		srv := newParityServer(t, &stubCRM{found: validCRM}, &stubSite{found: validSite}, &stubLink{}, nil)
		rec := do(t, srv, http.MethodGet, "/api/v1/site-clients/1", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP %d, want %d: %s", rec.Code, http.StatusOK, rec.Body)
		}
		assertJSONMatchesSchema(t, responseSchema(t, doc, "/api/v1/site-clients/{id}", http.MethodGet, http.StatusOK, "application/json"), rec.Body.Bytes())
		assertJSONKeys(t, rec.Body.Bytes(), []string{"id", "full_name", "birthday"})
	})

	t.Run("POST "+linksPath, func(t *testing.T) {
		srv := newParityServer(t, &stubCRM{found: validCRM}, &stubSite{found: validSite}, &stubLink{}, nil)
		token := requireAssessmentToken(t, srv, pairJSON)
		body := withAssessmentToken(t, pairJSON, token)
		rec := do(t, srv, http.MethodPost, linksPath, body)
		if rec.Code != http.StatusCreated {
			t.Fatalf("HTTP %d, want %d: %s", rec.Code, http.StatusCreated, rec.Body)
		}
		assertJSONMatchesSchema(t, responseSchema(t, doc, linksPath, http.MethodPost, http.StatusCreated, "application/json"), rec.Body.Bytes())
		assertJSONKeys(t, rec.Body.Bytes(), []string{"id", "crm_id", "site_id", "created_at", "crm_title", "crm_birthday"})
	})
}

func assertEnum(t *testing.T, doc *openapi3.T, schemaName, field, value string) {
	t.Helper()
	schema := doc.Components.Schemas[schemaName].Value.Properties[field].Value
	for _, candidate := range schema.Enum {
		if candidate == value {
			return
		}
	}
	t.Errorf("%s.%s value %q not in enum %v", schemaName, field, value, schema.Enum)
}

func assertNoExcludedFields(t *testing.T, body []byte) {
	t.Helper()
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatal(err)
	}
	excluded := map[string]bool{}
	for _, key := range []string{"clinic", "organization", "short_name", "first_name", "last_name", "patronymic", "crm_value", "site_value"} {
		excluded[key] = true
	}
	var walk func(any)
	walk = func(value any) {
		switch item := value.(type) {
		case map[string]any:
			for key, nested := range item {
				if excluded[key] {
					t.Errorf("excluded field %q present", key)
				}
				walk(nested)
			}
		case []any:
			for _, nested := range item {
				walk(nested)
			}
		}
	}
	walk(value)
}

func TestOpenAPISchemasExcludeSourceFieldsAndManualSearchIsOneOf(t *testing.T) {
	doc := loadOpenAPIDoc(t)
	excluded := []string{"clinic", "organization", "short_name", "first_name", "last_name", "patronymic", "crm_value", "site_value"}
	for _, name := range []string{"handlers.CRMClientResponse", "handlers.SiteClientResponse", "handlers.AssessmentCheckResponse", "handlers.AssessmentConflictResponse"} {
		for _, field := range excluded {
			if _, ok := doc.Components.Schemas[name].Value.Properties[field]; ok {
				t.Errorf("%s contains excluded property %q", name, field)
			}
		}
	}
	request := doc.Paths.Find(manualSearchPath).Post.RequestBody.Value.Content["application/json"].Schema.Value
	if len(request.OneOf) != 2 {
		t.Fatalf("manual search oneOf has %d alternatives", len(request.OneOf))
	}
	assertJSONMatchesSchema(t, request, []byte(`{"mode":"name","query":"Иван"}`))
	assertJSONMatchesSchema(t, request, []byte(`{"mode":"id","id":"1"}`))
	// Swag v2 не генерирует not/dependentSchemas для запрета поля другого режима.
	// Запрет одновременных query+id проверяется runtime в router_test.go.
}

func TestCSVExportMatchesDocumentedSemantics(t *testing.T) {
	const exportPath = "/api/v1/links/export.csv"
	doc := loadOpenAPIDoc(t)
	const header = exportCSVHeader
	responseSchema(t, doc, exportPath, http.MethodGet, http.StatusOK, "text/csv")
	response := doc.Paths.Find(exportPath).Get.Responses.Status(http.StatusOK).Value
	columns := strings.TrimSuffix(strings.TrimPrefix(header, "\ufeff"), "\n")
	if response.Description == nil || *response.Description != columns {
		t.Fatalf("OpenAPI must document the CSV columns in order: %q", columns)
	}
	tests := []struct {
		name  string
		links *stubLink
		crm   *stubCRM
		site  *stubSite
		want  string
	}{
		{
			name:  "filled and escaped",
			links: &stubLink{links: []link.ClientLink{{CRMID: "7", SiteID: 9}}},
			crm:   &stubCRM{found: client.CRMClient{ID: "7", SourceFullName: "Иванов, \"Иван\"", Birthday: &client.Date{Year: 1990, Month: 1, Day: 2}}},
			site:  &stubSite{found: client.SiteClient{ID: 9, FullName: "SITE\nКлиент", Birthday: &client.Date{Year: 1988, Month: 3, Day: 4}}},
			want:  header + "9,\"SITE\nКлиент\",1988-03-04,7,\"Иванов, \"\"Иван\"\"\",1990-01-02\n",
		},
		{
			name:  "formula prefixes with canonical IDs and birthdays",
			links: &stubLink{links: []link.ClientLink{{CRMID: "7", SiteID: -9}}},
			crm:   &stubCRM{found: client.CRMClient{ID: "7", SourceFullName: "+7 900", Birthday: &client.Date{Year: 1990, Month: 1, Day: 2}}},
			site:  &stubSite{found: client.SiteClient{ID: -9, FullName: "=1+1", Birthday: &client.Date{Year: 1988, Month: 3, Day: 4}}},
			want:  header + "-9,'=1+1,1988-03-04,7,'+7 900,1990-01-02\n",
		},
		{
			name:  "at and minus prefixes",
			links: &stubLink{links: []link.ClientLink{{CRMID: "7", SiteID: 9}}},
			crm:   &stubCRM{found: client.CRMClient{ID: "7", SourceFullName: "@user"}},
			site:  &stubSite{found: client.SiteClient{ID: 9, FullName: "-Имя"}},
			want:  header + "9,'-Имя,,7,'@user,\n",
		},
		{
			name:  "tab prefix",
			links: &stubLink{links: []link.ClientLink{{CRMID: "7", SiteID: 9}}},
			crm:   &stubCRM{found: client.CRMClient{ID: "7", SourceFullName: "\tИван"}},
			site:  &stubSite{found: validSite},
			want:  header + "9,Иван Иванов,1990-01-01,7,'\tИван,\n",
		},
		{
			name:  "carriage return prefix",
			links: &stubLink{links: []link.ClientLink{{CRMID: "7", SiteID: 9}}},
			crm:   &stubCRM{found: client.CRMClient{ID: "7", SourceFullName: "\rИван"}},
			site:  &stubSite{found: validSite},
			want:  header + "9,Иван Иванов,1990-01-01,7,\"'\rИван\",\n",
		},
		{
			name:  "missing CRM card",
			links: &stubLink{links: []link.ClientLink{{CRMID: "7", SiteID: 9}}},
			crm:   &stubCRM{getErr: client.ErrCRMNotFound}, site: &stubSite{found: validSite},
			want: header + "9,Иван Иванов,1990-01-01,7,,\n",
		},
		{
			name:  "missing SITE card",
			links: &stubLink{links: []link.ClientLink{{CRMID: "7", SiteID: 9}}},
			crm:   &stubCRM{found: validCRM}, site: &stubSite{getErr: client.ErrSiteNotFound},
			want: header + "9,,,7,Иванов Иван,1990-01-01\n",
		},
		{
			name:  "missing CRM birthday",
			links: &stubLink{links: []link.ClientLink{{CRMID: "7", SiteID: 9}}},
			crm:   &stubCRM{found: client.CRMClient{ID: "7", SourceFullName: "Иванов Иван"}},
			site:  &stubSite{found: client.SiteClient{ID: 9, FullName: "Иван Иванов", Birthday: &client.Date{Year: 1990, Month: 1, Day: 1}}},
			want:  header + "9,Иван Иванов,1990-01-01,7,Иванов Иван,\n",
		},
		{
			name:  "missing both birthdays",
			links: &stubLink{links: []link.ClientLink{{CRMID: "7", SiteID: 9}}},
			crm:   &stubCRM{found: client.CRMClient{ID: "7", SourceFullName: "Иванов Иван"}},
			site:  &stubSite{found: client.SiteClient{ID: 9, FullName: "Иван Иванов"}},
			want:  header + "9,Иван Иванов,,7,Иванов Иван,\n",
		},
		{name: "empty", links: &stubLink{}, crm: &stubCRM{found: validCRM}, site: &stubSite{found: validSite}, want: header},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, newParityServer(t, tc.crm, tc.site, tc.links, nil), http.MethodGet, exportPath, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", rec.Code, rec.Body)
			}
			if got := rec.Body.String(); got != tc.want {
				t.Fatalf("CSV = %q, want %q", got, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		name  string
		links *stubLink
		crm   *stubCRM
	}{
		{"list error", &stubLink{listErr: errors.New("boom")}, &stubCRM{found: validCRM}},
		{"source error", &stubLink{links: []link.ClientLink{{CRMID: "1", SiteID: 1}}}, &stubCRM{getErr: errors.New("boom")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, newParityServer(t, tc.crm, &stubSite{found: validSite}, tc.links, nil), http.MethodGet, exportPath, "")
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("HTTP %d: %s", rec.Code, rec.Body)
			}
			assertJSONMatchesSchema(t, responseSchema(t, doc, exportPath, http.MethodGet, rec.Code, "application/json"), rec.Body.Bytes())
			assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
			if rec.Header().Get("Content-Type") != "application/json; charset=utf-8" || rec.Header().Get("Content-Disposition") != "" || rec.Header().Get("Cache-Control") != "" {
				t.Fatalf("error headers: %v", rec.Header())
			}
		})
	}
}

func loadOpenAPIDoc(t *testing.T) *openapi3.T {
	t.Helper()

	doc, err := openapi3.NewLoader().LoadFromData(openapi.JSON)
	if err != nil {
		t.Fatalf("разобрать спецификацию: %v", err)
	}
	return doc
}

// documentedStatuses собирает статусы, описанные в спецификации, по ключу
// "METHOD path".
func documentedStatuses(t *testing.T) map[string]map[string]bool {
	t.Helper()

	doc := loadOpenAPIDoc(t)
	out := map[string]map[string]bool{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			key := method + " " + path
			if out[key] == nil {
				out[key] = map[string]bool{}
			}
			for status := range op.Responses.Map() {
				out[key][status] = true
			}
		}
	}
	return out
}

func newParityServer(t *testing.T, crm ports.CRMReader, site *stubSite, links *stubLink, healthErr error) *gin.Engine {
	t.Helper()

	return newParityServerWithClock(t, crm, site, links, healthErr, ports.SystemClock{})
}

func newParityServerWithClock(t *testing.T, crm ports.CRMReader, site *stubSite, links *stubLink, healthErr error, clock ports.Clock) *gin.Engine {
	t.Helper()
	svc := services.NewClientLinkService(crm, site, links, tokenOutbound.NewHMACToken([32]byte{1}, clock), clock)
	caseSvc, err := services.NewCaseQueryService(&stubCaseRepo{}, services.NewClientSearchService(crm, site), clock, nil, services.CaseQueryOptions{})
	if err != nil {
		t.Fatalf("собрать сервис дел: %v", err)
	}
	srv, err := web.NewRouter(
		handlers.NewClientHandler(services.NewClientSearchService(crm, site)),
		handlers.NewLinkHandler(svc, true),
		handlers.NewAssessmentHandler(svc, true),
		handlers.NewCaseHandler(caseSvc),
		handlers.NewHealthHandler(func(context.Context) error { return healthErr }),
	)
	if err != nil {
		t.Fatalf("собрать роутер: %v", err)
	}
	return srv
}

func sameStatuses(left, right map[string]bool) bool {
	if len(left) != len(right) {
		return false
	}
	for key := range left {
		if !right[key] {
			return false
		}
	}
	return true
}

func sortedKeys(statuses map[string]bool) []string {
	out := make([]string, 0, len(statuses))
	for key := range statuses {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func contentTypes(resp *openapi3.Response) []string {
	out := make([]string, 0, len(resp.Content))
	for mediaType := range resp.Content {
		out = append(out, mediaType)
	}
	sort.Strings(out)
	return out
}

func schemaRefOf(resp *openapi3.Response) string {
	for _, mediaType := range resp.Content {
		if mediaType.Schema == nil {
			return ""
		}
		return mediaType.Schema.Ref
	}
	return ""
}

func isErrorStatus(status string) bool {
	return strings.HasPrefix(status, "4") || strings.HasPrefix(status, "5")
}

func (s *stubLink) LookupBySourceIDs(context.Context, string, int64) (bool, bool, error) {
	return s.crmBusy, s.siteBusy, nil
}

func TestNullableResponseSchemas(t *testing.T) {
	doc := loadOpenAPIDoc(t)
	for schema, fields := range map[string][]string{
		"handlers.CRMClientResponse":  {"birthday"},
		"handlers.SiteClientResponse": {"birthday"},
		"handlers.AssessmentResponse": {"token", "expires_at"},
		"handlers.CreateRequest":      {"reason"},
		"handlers.AssessmentRequest":  {"replace_link_id"},
	} {
		definition := doc.Components.Schemas[schema].Value
		for _, field := range fields {
			if !definition.Properties[field].Value.Type.IncludesNull() {
				t.Errorf("%s.%s must allow null", schema, field)
			}
			if field == "birthday" && !slices.Contains(definition.Required, field) {
				t.Errorf("%s.%s must be required", schema, field)
			}
		}
	}
	assessment := doc.Components.Schemas["handlers.AssessmentRequest"].Value
	if slices.Contains(assessment.Required, "replace_link_id") {
		t.Fatal("replace_link_id must be optional")
	}
	create := doc.Components.Schemas["handlers.CreateRequest"].Value
	if !slices.Contains(create.Required, "assessment_token") || slices.Contains(create.Required, "reason") {
		t.Errorf("CreateRequest required = %v", create.Required)
	}
}

func (*stubLink) RevokeLink(context.Context, uuid.UUID, string, string) error {
	panic("unexpected revoke")
}
func (*stubLink) ReplaceLink(context.Context, uuid.UUID, ports.LinkWrite, string) (link.ClientLink, error) {
	panic("unexpected replace")
}

func (f *stubLink) LinkByID(_ context.Context, id uuid.UUID) (link.ClientLink, error) {

	for _, row := range f.links {
		if row.ID == id {
			return row, nil
		}
	}
	return link.ClientLink{}, link.ErrNotFound
}
func (f *stubLink) LookupExcluding(_ context.Context, id uuid.UUID, crmID string, siteID int64) (bool, bool, error) {

	var crm, site bool
	for _, row := range f.links {
		if row.ID != id {
			crm = crm || row.CRMID == crmID
			site = site || row.SiteID == siteID
		}
	}
	return crm, site, nil
}
