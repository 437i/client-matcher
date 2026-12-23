package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/437i/client-matcher/backend/internal/application/services"
)

const caseBodyLimit = 16 * 1024

var errInvalidRetrySearchBody = errors.New("invalid retry search body")

type CaseHandler struct {
	service *services.CaseQueryService
}

func NewCaseHandler(svc *services.CaseQueryService) *CaseHandler {
	return &CaseHandler{service: svc}
}

// ListCases возвращает дела сопоставления: GET /api/v1/matching-cases
//
//	@Summary		Список дел сопоставления
//	@Description	Возвращает дела из собственной БД приложения без чтения SITE/CRM. scope=open включает все состояния кроме linked, scope=closed — только linked. state — необязательный список состояний через запятую; он пересекается со scope. Пустое пересечение возвращает пустой items. Сортировка updated_at DESC, site_id DESC. Пагинация через limit и непрозрачный cursor из next_cursor.
//	@Tags			matching-cases
//	@Produce		json
//	@Param			scope	query		string	true	"open или closed"	Enums(open, closed)
//	@Param			state	query		string	false	"Состояния через запятую: pending,retry_wait,needs_review,no_candidates,insufficient_data,search_failed,linked"
//	@Param			limit	query		int		false	"Количество дел от 1 до 100, по умолчанию 50"	minimum(1)	maximum(100)
//	@Param			cursor	query		string	false	"Непрозрачный курсор из next_cursor"
//	@Success		200		{object}	handlers.CaseListResponse
//	@Failure		400		{object}	handlers.ErrorResponse	"invalid_query"
//	@Failure		499		{object}	handlers.ErrorResponse	"request_canceled"
//	@Failure		500		{object}	handlers.ErrorResponse	"internal_error"
//	@Failure		504		{object}	handlers.ErrorResponse	"timeout"
//	@Router			/api/v1/matching-cases [get]
func (h *CaseHandler) List(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	limit := ""
	if rawLimit, ok := c.GetQuery("limit"); ok {
		if strings.TrimSpace(rawLimit) == "" {
			respondError(c, services.ErrInvalidCaseQuery)
			return
		}
		limit = rawLimit
	}
	state := ""
	if rawState, ok := c.GetQuery("state"); ok {
		if strings.TrimSpace(rawState) == "" {
			respondError(c, services.ErrInvalidCaseQuery)
			return
		}
		state = rawState
	}
	cursor := ""
	if rawCursor, ok := c.GetQuery("cursor"); ok {
		if strings.TrimSpace(rawCursor) == "" {
			respondError(c, services.ErrInvalidCaseQuery)
			return
		}
		cursor = rawCursor
	}
	result, err := h.service.ListCases(c.Request.Context(), services.CaseListQuery{
		Scope:  c.Query("scope"),
		States: state,
		Limit:  limit,
		Cursor: cursor,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, newCaseListResponse(result))
}

// GetCase возвращает дело с актуальными данными SITE, кандидатов CRM и активной связью.
//
//	@Summary		Дело сопоставления
//	@Description	Возвращает сохранённое дело и актуальные карточки SITE/CRM по сохранённым ID без запуска поиска и без сохранения связи. Отсутствующая карточка SITE или CRM даёт null при сохранении ID; недоступность источника возвращает ошибку. Первое открытие фиксирует first_opened_at идемпотентно.
//	@Tags			matching-cases
//	@Produce		json
//	@Param			site_id	path		string	true	"Десятичное целое от -9223372036854775808 до 9223372036854775807. Допустимы знак, ведущие нули и внешние пробелы."	example(3586)
//	@Success		200		{object}	handlers.CaseDetailResponse
//	@Failure		400		{object}	handlers.ErrorResponse	"invalid_id"
//	@Failure		404		{object}	handlers.ErrorResponse	"case_not_found"
//	@Failure		499		{object}	handlers.ErrorResponse	"request_canceled"
//	@Failure		500		{object}	handlers.ErrorResponse	"internal_error"
//	@Failure		502		{object}	handlers.ErrorResponse	"invalid_source_client_data или crm_source_invalid_response"
//	@Failure		503		{object}	handlers.ErrorResponse	"site_source_unavailable или crm_source_unavailable"
//	@Failure		504		{object}	handlers.ErrorResponse	"timeout"
//	@Router			/api/v1/matching-cases/{site_id} [get]
func (h *CaseHandler) Get(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	siteID, ok := parseSiteID(c, c.Param("site_id"))
	if !ok {
		return
	}
	result, err := h.service.GetCaseDetail(c.Request.Context(), siteID)
	if err != nil {
		respondError(c, err)
		return
	}
	response, err := newCaseDetailResponse(result)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

// RetrySearch запускает явный повторный поиск по делу.
//
//	@Summary		Повторить поиск по делу
//	@Description	Синхронно перечитывает актуальную запись SITE и выполняет поиск кандидатов CRM. Дело получает manual_only=true, связь не создаётся. Требуется текущая ревизия дела; при конфликте ревизии, активной lease или недоступном состоянии возвращается 409 без изменения дела и без событий.
//	@Tags			matching-cases
//	@Accept			json
//	@Produce		json
//	@Param			site_id	path		string						true	"Десятичное целое от -9223372036854775808 до 9223372036854775807. Допустимы знак, ведущие нули и внешние пробелы."	example(3586)
//	@Param			request	body		handlers.RetrySearchRequest	true	"Ожидаемая ревизия дела"
//	@Success		200		{object}	handlers.CaseResponse
//	@Failure		400		{object}	handlers.ErrorResponse	"invalid_body или invalid_id"
//	@Failure		404		{object}	handlers.ErrorResponse	"case_not_found"
//	@Failure		409		{object}	handlers.ErrorResponse	"revision_conflict или case_not_retryable"
//	@Failure		413		{object}	handlers.ErrorResponse	"request_too_large"
//	@Failure		499		{object}	handlers.ErrorResponse	"request_canceled"
//	@Failure		500		{object}	handlers.ErrorResponse	"internal_error"
//	@Failure		504		{object}	handlers.ErrorResponse	"timeout"
//	@Router			/api/v1/matching-cases/{site_id}/retry-search [post]
func (h *CaseHandler) RetrySearch(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	siteID, ok := parseSiteID(c, c.Param("site_id"))
	if !ok {
		return
	}
	req, err := bindRetrySearchJSON(c)
	if err != nil {
		return
	}
	updated, err := h.service.RetrySearch(c.Request.Context(), siteID, req.ExpectedRevision)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, newCaseResponse(updated, false))
}

func bindRetrySearchJSON(c *gin.Context) (RetrySearchRequest, error) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, caseBodyLimit))
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		c.JSON(http.StatusRequestEntityTooLarge, ErrorResponse{Code: "request_too_large", Message: "Запрос слишком большой"})
		return RetrySearchRequest{}, err
	}
	if err != nil {
		respondBadRequest(c, "invalid_body", "Проверьте запрос")
		return RetrySearchRequest{}, err
	}
	req, err := decodeRetrySearchJSON(body)
	if err != nil {
		respondBadRequest(c, "invalid_body", "Проверьте запрос")
	}
	return req, err
}

func decodeRetrySearchJSON(body []byte) (RetrySearchRequest, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return RetrySearchRequest{}, errInvalidRetrySearchBody
	}
	raw, ok := fields["expected_revision"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return RetrySearchRequest{}, errInvalidRetrySearchBody
	}
	var revision int64
	if err := json.Unmarshal(raw, &revision); err != nil || revision < 0 {
		return RetrySearchRequest{}, errInvalidRetrySearchBody
	}
	return RetrySearchRequest{ExpectedRevision: revision}, nil
}
