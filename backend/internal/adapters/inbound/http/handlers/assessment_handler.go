package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type AssessmentHandler struct {
	service           *services.ClientLinkService
	correctionEnabled bool
}

func NewAssessmentHandler(service *services.ClientLinkService, correctionEnabled bool) *AssessmentHandler {
	return &AssessmentHandler{service: service, correctionEnabled: correctionEnabled}
}

// Assess оценивает пару без сохранения связи.
//
// @Summary Оценить пару CRM и сайта
// @Description Возвращает ready, requires_confirmation или blocked. Токен действует пять минут. При blocked проверки и конфликты пусты, карточки, токен и срок действия равны null.
// @Tags links
// @Accept json
// @Produce json
// @Param request body handlers.AssessmentRequest true "Идентификаторы пары"
// @Success 200 {object} handlers.AssessmentResponse
// @Failure 400 {object} handlers.ErrorResponse "invalid_body для отсутствующих полей или JSON-числа, invalid_id для некорректной строки ID"
// @Failure 403 {object} handlers.ErrorResponse "correction_forbidden"
// @Failure 404 {object} handlers.ErrorResponse "link_not_found"
// @Failure 413 {object} handlers.ErrorResponse
// @Failure 499 {object} handlers.ErrorResponse "Запрос отменён клиентом"
// @Failure 500 {object} handlers.ErrorResponse
// @Failure 502 {object} handlers.ErrorResponse
// @Failure 503 {object} handlers.ErrorResponse "site_source_unavailable или crm_source_unavailable"
// @Failure 504 {object} handlers.ErrorResponse
// @Router /api/v1/link-assessments [post]
func (h *AssessmentHandler) Assess(c *gin.Context) {
	var req AssessmentRequest
	if h.correctionEnabled {
		if err := bindLinkJSON(c, &req); err != nil {
			return
		}
	} else {
		var body json.RawMessage
		if err := bindLinkJSON(c, &body); err != nil {
			return
		}
		var fields struct {
			ReplaceLinkID json.RawMessage `json:"replace_link_id"`
		}
		if err := json.Unmarshal(body, &fields); err != nil {
			respondBadRequest(c, "invalid_body", "Укажите crm_id и site_id")
			return
		}
		if len(fields.ReplaceLinkID) != 0 && !bytes.Equal(fields.ReplaceLinkID, []byte("null")) {
			respondError(c, ErrCorrectionForbidden)
			return
		}
		if err := json.Unmarshal(body, &req); err != nil {
			respondBadRequest(c, "invalid_body", "Укажите crm_id и site_id")
			return
		}
	}
	var replaceLinkID *uuid.UUID
	if req.ReplaceLinkID != nil {
		id, err := uuid.Parse(strings.TrimSpace(*req.ReplaceLinkID))
		if err != nil {
			respondError(c, services.ErrInvalidID)
			return
		}
		replaceLinkID = &id
	}
	if req.CRMID == "" || req.SiteID == "" {
		respondBadRequest(c, "invalid_body", "Укажите crm_id и site_id")
		return
	}
	siteID, ok := parseSiteID(c, req.SiteID)
	if !ok {
		return
	}
	a, err := h.service.Assess(c.Request.Context(), req.CRMID, siteID, replaceLinkID)
	if err != nil {
		respondError(c, err)
		return
	}
	checks := make([]AssessmentCheckResponse, 0, len(a.Checks))
	for _, check := range a.Checks {
		checks = append(checks, AssessmentCheckResponse{Field: string(check.Field), Code: string(check.Code)})
	}
	conflicts := make([]AssessmentConflictResponse, 0, len(a.CRMNameConflicts))
	for _, conflict := range a.CRMNameConflicts {
		conflicts = append(conflicts, AssessmentConflictResponse{Field: string(conflict.Field), Code: string(conflict.Code)})
	}
	response := AssessmentResponse{
		Status:               string(a.Status),
		Checks:               checks,
		ConfirmationRequired: a.ConfirmationRequired,
		BlockedReasons:       a.BlockedReasons,
		Token:                a.Token,
		ExpiresAt:            a.ExpiresAt,
		CRMNameConflicts:     conflicts,
	}
	if a.Status != matcher.StatusBlocked {
		crm, err := newCRMClientResponse(a.CRM)
		if err != nil {
			respondError(c, err)
			return
		}
		site := newSiteClientResponse(a.Site)
		response.CRMClient = &crm
		response.SiteClient = &site
	}
	c.JSON(http.StatusOK, response)
}
