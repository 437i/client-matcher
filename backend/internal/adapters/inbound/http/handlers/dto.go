package handlers

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
)

// Слой HTTP не отдаёт доменные структуры напрямую: формат API (snake_case,
// дата строкой) не должен меняться вместе с доменной моделью.

type SearchQuery struct {
	Q string `form:"q" binding:"required"`
}

// ManualSearchByNameRequest и ManualSearchByIDRequest описывают две формы запроса для OpenAPI.
type ManualSearchByNameRequest struct {
	Mode  string `json:"mode" binding:"required" enums:"name"`
	Query string `json:"query" binding:"required"`
}

type ManualSearchByIDRequest struct {
	Mode string `json:"mode" binding:"required" enums:"id"`
	ID   string `json:"id" binding:"required"`
}

type CreateRequest struct {
	CRMID string `json:"crm_id" binding:"required"`
	// SiteID — строка десятичного целого от -9223372036854775808 до 9223372036854775807. Допустимы знак, ведущие нули и внешние пробелы.
	SiteID string `json:"site_id" binding:"required"`
	// Актуальный токен оценки для ready и requires_confirmation.
	AssessmentToken *string `json:"assessment_token,omitempty" binding:"required"`
	// Для requires_confirmation передайте true.
	Confirmed *bool `json:"confirmed,omitempty"`
	// Необязательный комментарий от 0 до 1000 Unicode-символов после удаления внешних пробелов. Null равнозначен пустому комментарию.
	Reason string `json:"reason,omitempty" extensions:"x-nullable"`
}

type RevokeLinkRequest struct {
	// Необязательный комментарий от 0 до 1000 Unicode-символов после удаления внешних пробелов.
	Comment string `json:"comment,omitempty" extensions:"x-nullable"`
}

type ReplaceLinkRequest struct {
	CreateRequest
	Comment string `json:"comment,omitempty" extensions:"x-nullable"`
}

type AssessmentRequest struct {
	// ReplaceLinkID — UUID действующей связи, занятость которой исключается при оценке пары.
	ReplaceLinkID *string `json:"replace_link_id,omitempty" extensions:"x-nullable"`
	CRMID         string  `json:"crm_id" binding:"required"`
	// SiteID — строка десятичного целого от -9223372036854775808 до 9223372036854775807. Допустимы знак, ведущие нули и внешние пробелы.
	SiteID string `json:"site_id" binding:"required"`
}
type AssessmentCheckResponse struct {
	Field string `json:"field" enums:"last_name,first_name,full_name,birthday"`
	Code  string `json:"code" enums:"exact,normalized_match,alias_match,probable_match,mismatch,missing,unstructured_site_name"`
}

type AssessmentConflictResponse struct {
	Field string `json:"field" enums:"last_name,first_name,patronymic"`
	Code  string `json:"code" enums:"crm_title_uf_conflict,crm_title_uf_role_uncertain"`
}

type AssessmentResponse struct {
	BlockedReasons       []string                  `json:"blocked_reasons"`
	Status               string                    `json:"status" enums:"ready,requires_confirmation,blocked"`
	Checks               []AssessmentCheckResponse `json:"checks"`
	ConfirmationRequired bool                      `json:"confirmation_required"`
	Token                *string                   `json:"token" extensions:"x-nullable"`
	ExpiresAt            *time.Time                `json:"expires_at" extensions:"x-nullable"`
	SiteClient           *SiteClientResponse       `json:"site_client" extensions:"x-nullable"`
	CRMClient            *CRMClientResponse        `json:"crm_client" extensions:"x-nullable"`
	// Always an empty array. The legacy conflict schema is retained for compatibility.
	CRMNameConflicts []AssessmentConflictResponse `json:"crm_name_conflicts"`
}

type CRMClientResponse struct {
	ID        string  `json:"id"`
	FullName  string  `json:"full_name"`
	Birthday  *string `json:"birthday" binding:"required" format:"date" extensions:"x-nullable"` // YYYY-MM-DD
	BitrixURL string  `json:"bitrix_url"`
}

type SiteClientResponse struct {
	ID       string  `json:"id"`
	FullName string  `json:"full_name"`
	Birthday *string `json:"birthday" binding:"required" format:"date" extensions:"x-nullable"` // YYYY-MM-DD
}

type ManualSearchResponse struct {
	Candidates   []CRMClientResponse `json:"candidates" binding:"required"`
	SearchStatus string              `json:"search_status" binding:"required" enums:"completed,partial"`
	SearchReason string              `json:"search_reason,omitempty" enums:"page_budget_exceeded,read_failed"`
}

type SiteCandidateSearchResponse struct {
	SiteClient   SiteClientResponse  `json:"site_client"`
	Candidates   []CRMClientResponse `json:"candidates"`
	SearchStatus string              `json:"search_status" enums:"completed,partial,not_performed"`
	SearchReason string              `json:"search_reason,omitempty" enums:"no_searchable_name,page_budget_exceeded,query_too_short,read_failed"`
}

type LinkResponse struct {
	ID          uuid.UUID `json:"id"` // UUID связи
	CRMID       string    `json:"crm_id"`
	SiteID      string    `json:"site_id"`
	CreatedAt   time.Time `json:"created_at"`                                                            // RFC 3339, например 2026-11-11T21:00:00Z
	CRMTitle    string    `json:"crm_title" binding:"required"`                                          // Только title карточки Bitrix, без UF и без fallback, в отличие от CSV crm_full_name.
	CRMBirthday *string   `json:"crm_birthday" binding:"required" format:"date" extensions:"x-nullable"` // YYYY-MM-DD или null
}

func newCRMClientResponse(c client.CRMClient) (CRMClientResponse, error) {
	url, err := bitrixChildCardURL(c.ID)
	if err != nil {
		return CRMClientResponse{}, fmt.Errorf("%w: invalid CRM ID", client.ErrInvalidSourceData)
	}
	return CRMClientResponse{
		ID:        c.ID,
		FullName:  c.FullName(),
		Birthday:  birthdayString(c.Birthday),
		BitrixURL: url,
	}, nil
}

func newSiteClientResponse(c client.SiteClient) SiteClientResponse {
	return SiteClientResponse{
		ID:       strconv.FormatInt(c.ID, 10),
		FullName: siteClientFullName(c),
		Birthday: birthdayString(c.Birthday),
	}
}

func siteClientFullName(c client.SiteClient) string {
	if name := strings.TrimSpace(c.FullName); name != "" {
		return name
	}
	if name := strings.TrimSpace(c.UnstructuredName); name != "" {
		return name
	}
	return strings.TrimSpace(strings.Join([]string{c.ShortName, c.LastName}, " "))
}

func newSiteCandidateSearchResponse(result *services.SiteCandidateSearchResult) (SiteCandidateSearchResponse, error) {
	candidates, err := newCRMClientResponses(result.Candidates)
	if err != nil {
		return SiteCandidateSearchResponse{}, err
	}
	return SiteCandidateSearchResponse{
		SiteClient:   newSiteClientResponse(result.SiteClient),
		Candidates:   candidates,
		SearchStatus: string(result.SearchStatus),
		SearchReason: result.SearchReason,
	}, nil
}

func newLinkResponse(l link.ClientLink, crm *client.CRMClient) LinkResponse {
	crmTitle := ""
	if crm != nil {
		crmTitle = crm.SourceFullName
	}
	return LinkResponse{
		ID:          l.ID,
		CRMID:       l.CRMID,
		SiteID:      strconv.FormatInt(l.SiteID, 10),
		CreatedAt:   l.CreatedAt,
		CRMTitle:    crmTitle,
		CRMBirthday: crmBirthdayString(crm),
	}
}

func crmBirthdayString(crm *client.CRMClient) *string {
	if crm == nil || crm.Birthday == nil {
		return nil
	}
	if !crm.Birthday.IsValid() {
		return nil
	}
	s := crm.Birthday.String()
	return &s
}

// make(..., 0, n): пустой список должен сериализоваться как [], а не null.
func newCRMClientResponses(list []client.CRMClient) ([]CRMClientResponse, error) {
	out := make([]CRMClientResponse, 0, len(list))
	for _, c := range list {
		response, err := newCRMClientResponse(c)
		if err != nil {
			return nil, err
		}
		out = append(out, response)
	}
	return out, nil
}

func newLinkResponses(list []services.LinkDetails) []LinkResponse {
	out := make([]LinkResponse, 0, len(list))
	for _, details := range list {
		out = append(out, newLinkResponse(details.Link, details.CRM))
	}
	return out
}

func birthdayString(date *client.Date) *string {
	if date == nil {
		return nil
	}
	s := date.String()
	return &s
}
