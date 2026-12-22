package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/437i/client-matcher/backend/internal/application/services"
)

const linkListTimeout = 15 * time.Second

type LinkHandler struct {
	linkService       *services.ClientLinkService
	correctionEnabled bool
}

func NewLinkHandler(svc *services.ClientLinkService, correctionEnabled bool) *LinkHandler {
	return &LinkHandler{linkService: svc, correctionEnabled: correctionEnabled}
}

// CreateLink сохраняет связь: POST /api/v1/links {"crm_id": "...", "site_id": "..."}
//
//	@Summary		Создать связь CRM и сайта
//	@Description	Повторно получает обе записи. Для ready и requires_confirmation передайте актуальный assessment_token. Для requires_confirmation также передайте confirmed=true. Комментарий необязателен и может содержать от 0 до 1000 символов после удаления пробелов по краям.
//	@Tags			links
//	@Accept			json
//	@Produce		json
//	@Param			request	body		handlers.CreateRequest	true	"Пара идентификаторов"
//	@Success		201	{object}	handlers.LinkResponse
//	@Failure		400	{object}	handlers.ErrorResponse "invalid_body для некорректного тела, invalid_id для некорректного ID, assessment_token_required для отсутствующего, null или пустого токена"
//	@Failure		404	{object}	handlers.ErrorResponse
//	@Failure		409	{object}	handlers.ErrorResponse
//
// @Failure 413 {object} handlers.ErrorResponse "Тело запроса превышает 16 КиБ"
//
//	@Failure		422	{object}	handlers.ErrorResponse
//	@Failure		499	{object}	handlers.ErrorResponse	"Запрос отменён клиентом (нестандартный код 499)"
//	@Failure		500	{object}	handlers.ErrorResponse
//	@Failure		502	{object}	handlers.ErrorResponse	"Источник вернул некорректные данные клиента"
//	@Failure		503	{object}	handlers.ErrorResponse	"site_source_unavailable или crm_source_unavailable"
//	@Failure		504	{object}	handlers.ErrorResponse	"Превышено время ожидания"
//	@Router			/api/v1/links [post]
func (h *LinkHandler) CreateLink(c *gin.Context) {
	var req CreateRequest
	if err := bindLinkJSON(c, &req); err != nil {
		return
	}

	if req.CRMID == "" || req.SiteID == "" {
		respondBadRequest(c, "invalid_body", "Укажите crm_id и site_id")
		return
	}
	siteID, ok := parseSiteID(c, req.SiteID)
	if !ok {
		return
	}
	if strings.TrimSpace(req.CRMID) == "" {
		respondError(c, services.ErrInvalidID)
		return
	}
	if req.AssessmentToken == nil || strings.TrimSpace(*req.AssessmentToken) == "" {
		respondError(c, services.ErrAssessmentTokenRequired)
		return
	}
	confirmed := req.Confirmed != nil && *req.Confirmed
	details, err := h.linkService.CreateLinkDetails(c.Request.Context(), req.CRMID, siteID, req.AssessmentToken, confirmed, req.Reason)
	if err != nil {
		respondError(c, err)
		return
	}

	c.JSON(http.StatusCreated, newLinkResponse(details.Link, details.CRM))
}

// RevokeLink отменяет действующую связь.
// @Summary Отменить связь
// @Tags links
// @Param id path string true "UUID связи"
// @Param request body handlers.RevokeLinkRequest false "Комментарий"
// @Success 204 "Связь отменена"
// @Header 204 {string} Cache-Control "no-store"
// @Failure 400 {object} handlers.ErrorResponse "invalid_id, invalid_body, invalid_comment"
// @Failure 403 {object} handlers.ErrorResponse "correction_forbidden"
// @Failure 404 {object} handlers.ErrorResponse "link_not_found"
// @Failure 413 {object} handlers.ErrorResponse
// @Failure 499 {object} handlers.ErrorResponse "Запрос отменён клиентом"
// @Failure 500 {object} handlers.ErrorResponse
// @Failure 504 {object} handlers.ErrorResponse
// @Router /api/v1/links/{id}/revoke [post]
func (h *LinkHandler) RevokeLink(c *gin.Context) {
	id, ok := h.correctionID(c)
	if !ok {
		return
	}
	var req RevokeLinkRequest
	if err := bindLinkBody(c, &req, true, "Проверьте запрос"); err != nil {
		return
	}
	if err := h.linkService.RevokeLink(c.Request.Context(), id, req.Comment); err != nil {
		respondError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusNoContent)
}

// ReplaceLink заменяет действующую связь проверенной парой.
// @Summary Заменить связь
// @Tags links
// @Accept json
// @Produce json
// @Param id path string true "UUID связи"
// @Param request body handlers.ReplaceLinkRequest true "Проверенная пара"
// @Success 201 {object} handlers.LinkResponse
// @Header 201 {string} Cache-Control "no-store"
// @Failure 400 {object} handlers.ErrorResponse "invalid_id, invalid_body, invalid_confirmation, invalid_comment, assessment_token_required, invalid_assessment_token"
// @Failure 403 {object} handlers.ErrorResponse "correction_forbidden"
// @Failure 404 {object} handlers.ErrorResponse "link_not_found, crm_client_not_found, site_client_not_found"
// @Failure 409 {object} handlers.ErrorResponse "assessment_stale, assessment_expired, crm_already_linked, site_already_linked"
// @Failure 413 {object} handlers.ErrorResponse
// @Failure 422 {object} handlers.ErrorResponse "confirmation_required"
// @Failure 499 {object} handlers.ErrorResponse "Запрос отменён клиентом"
// @Failure 500 {object} handlers.ErrorResponse
// @Failure 502 {object} handlers.ErrorResponse
// @Failure 503 {object} handlers.ErrorResponse
// @Failure 504 {object} handlers.ErrorResponse
// @Router /api/v1/links/{id}/replace [post]
func (h *LinkHandler) ReplaceLink(c *gin.Context) {
	id, ok := h.correctionID(c)
	if !ok {
		return
	}
	var req ReplaceLinkRequest
	if err := bindLinkJSON(c, &req); err != nil {
		return
	}
	if req.CRMID == "" || req.SiteID == "" || req.AssessmentToken == nil {
		respondBadRequest(c, "invalid_body", "Укажите crm_id, site_id и assessment_token")
		return
	}
	crmID := strings.TrimSpace(req.CRMID)
	siteID, ok := parseSiteID(c, req.SiteID)
	if !ok {
		return
	}
	if crmID == "" {
		respondError(c, services.ErrInvalidID)
		return
	}
	token := strings.TrimSpace(*req.AssessmentToken)
	if token == "" {
		respondError(c, services.ErrAssessmentTokenRequired)
		return
	}
	confirmed := req.Confirmed != nil && *req.Confirmed
	details, err := h.linkService.ReplaceLinkDetails(c.Request.Context(), id, crmID, siteID, &token, confirmed, req.Reason, req.Comment)
	if err != nil {
		respondError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, newLinkResponse(details.Link, details.CRM))
}

func (h *LinkHandler) correctionID(c *gin.Context) (uuid.UUID, bool) {
	if !h.correctionEnabled {
		respondError(c, ErrCorrectionForbidden)
		return uuid.Nil, false
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil || id == uuid.Nil {
		respondBadRequest(c, "invalid_id", "Некорректный ID связи")
		return uuid.Nil, false
	}
	return id, true
}

// GetList возвращает все сохранённые связи: GET /api/v1/links
//
//	@Summary		Список связей
//	@Description	Возвращает все сохранённые связи между клиентами CRM и сайта.
//	@Tags			links
//	@Produce		json
//	@Success		200	{array}	handlers.LinkResponse
//	@Failure		499	{object}	handlers.ErrorResponse	"Запрос отменён клиентом (нестандартный код 499)"
//	@Failure		500	{object}	handlers.ErrorResponse
//	@Failure		502	{object}	handlers.ErrorResponse	"invalid_source_client_data или crm_source_invalid_response"
//	@Failure		503	{object}	handlers.ErrorResponse	"crm_source_unavailable"
//	@Failure		504	{object}	handlers.ErrorResponse	"Превышено время ожидания"
//	@Router			/api/v1/links [get]
func (h *LinkHandler) GetList(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), linkListTimeout)
	defer cancel()

	c.Header("Cache-Control", "no-store")
	result, err := h.linkService.ListLinkDetails(ctx)
	if err != nil {
		respondError(c, err)
		return
	}

	c.JSON(http.StatusOK, newLinkResponses(result))
}

// ExportCSV выгружает сохранённые связи и данные связанных карточек.
//
// Порядок аннотаций важен: swag применяет @Produce только к ответам,
// объявленным после него. Поэтому @Produce стоит после @Failure — ошибки
// получают application/json, а успешный ответ — text/csv.
//
//	@Summary		Выгрузка связей в CSV
//	@Description	Отдаёт text/csv; charset=utf-8. Первая строка содержит колонки в порядке site_id,site_full_name,site_birthday,crm_id,crm_full_name,crm_birthday. ID канонические, даты в формате YYYY-MM-DD. При отсутствии имени или даты ячейка пуста. При достоверном отсутствии карточки её ID сохраняется, имя и дата пусты. Пустой список даёт только строку заголовков. При ошибке чтения возвращает JSON с code и message до начала выдачи файла.
//	@Tags			links
//	@Failure		499	{object}	handlers.ErrorResponse	"Запрос отменён клиентом (нестандартный код 499)"
//	@Failure		500	{object}	handlers.ErrorResponse	"Внутренняя ошибка"
//	@Failure		502	{object}	handlers.ErrorResponse	"invalid_source_client_data или crm_source_invalid_response"
//	@Failure		503	{object}	handlers.ErrorResponse	"site_source_unavailable или crm_source_unavailable"
//	@Failure		504	{object}	handlers.ErrorResponse	"Превышено время ожидания"
//	@Produce		text/csv
//	@Success		200	{string}	string	"site_id,site_full_name,site_birthday,crm_id,crm_full_name,crm_birthday"
//	@Header			200	{string}	Content-Disposition	"attachment с именем файла client_links_YYYYMMDD_HHMMSS.csv (UTC)"
//	@Header			200	{string}	Cache-Control	"no-store"
//	@Router			/api/v1/links/export.csv [get]
func (h *LinkHandler) ExportCSV(c *gin.Context) {
	rows, err := h.linkService.ExportLinks(c.Request.Context())
	if err != nil {
		respondError(c, err)
		return
	}

	filename := fmt.Sprintf("client_links_%s.csv", time.Now().UTC().Format("20060102_150405"))
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusOK)

	if err := writeLinksCSV(c.Writer, rows); err != nil {
		// заголовки уже отправлены — статус не изменить, остаётся залогировать
		slog.ErrorContext(c.Request.Context(), "export links csv", "error", err)
	}
}

func bindLinkJSON(c *gin.Context, target any) error {
	return bindLinkBody(c, target, false, "Укажите crm_id и site_id")
}

func bindLinkBody(c *gin.Context, target any, optional bool, message string) error {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 16*1024))
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		c.JSON(http.StatusRequestEntityTooLarge, ErrorResponse{Code: "request_too_large", Message: "Запрос слишком большой"})
		return err
	}
	if err == nil {
		trimmed := bytes.TrimSpace(body)
		if optional && (len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))) {
			return nil
		}
		if bytes.Equal(trimmed, []byte("null")) {
			err = errors.New("expected JSON object")
		} else {
			err = json.Unmarshal(body, target)
		}
	}
	if err != nil {
		respondBadRequest(c, "invalid_body", message)
	}
	return err
}
