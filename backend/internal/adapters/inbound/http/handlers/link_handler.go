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

	"github.com/437i/client-matcher/backend/internal/application/services"
)

const linkListTimeout = 15 * time.Second

type LinkHandler struct {
	linkService *services.ClientLinkService
}

func NewLinkHandler(svc *services.ClientLinkService) *LinkHandler {
	return &LinkHandler{linkService: svc}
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
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 16*1024))
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		c.JSON(http.StatusRequestEntityTooLarge, ErrorResponse{Code: "request_too_large", Message: "Запрос слишком большой"})
		return err
	}
	if err == nil {
		if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
			err = errors.New("expected JSON object")
		} else {
			err = json.Unmarshal(body, target)
		}
	}
	if err != nil {
		respondBadRequest(c, "invalid_body", "Укажите crm_id и site_id")
	}
	return err
}
