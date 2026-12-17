package handlers

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
)

type ClientHandler struct {
	clientService *services.ClientSearchService
}

func NewClientHandler(svc *services.ClientSearchService) *ClientHandler {
	return &ClientHandler{clientService: svc}
}

// Search ищет клиентов CRM по имени: GET /api/v1/crm-clients?q=иванов ив
//
//	@Summary		Поиск клиентов в CRM
//	@Description	Ищет по любой части ФИО, порядок слов не важен. Поддерживает нормализацию, варианты имён, частичные совпадения и ограниченный поиск опечаток. Возвращает не более 50 кандидатов; результат не подтверждает личность.
//	@Tags			crm
//	@Produce		json
//	@Param			q	query		string	true	"Любая часть ФИО; порядок слов не важен"	example(артем семенов)
//	@Success		200	{array}		handlers.CRMClientResponse
//	@Failure		400	{object}	handlers.ErrorResponse
//	@Failure		499	{object}	handlers.ErrorResponse	"Запрос отменён клиентом (нестандартный код 499)"
//	@Failure		500	{object}	handlers.ErrorResponse
//	@Failure		502	{object}	handlers.ErrorResponse	"invalid_source_client_data, crm_source_invalid_response или crm_search_failed"
//	@Failure		503	{object}	handlers.ErrorResponse	"crm_source_unavailable"
//	@Failure		504	{object}	handlers.ErrorResponse	"Превышено время ожидания"
//	@Router			/api/v1/crm-clients [get]
func (h *ClientHandler) Search(c *gin.Context) {
	var q SearchQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		respondBadRequest(c, "invalid_query", "Укажите параметр q")
		return
	}

	clients, err := h.clientService.SearchClients(c.Request.Context(), q.Q)
	if err != nil {
		respondError(c, err)
		return
	}

	responses, err := newCRMClientResponses(clients)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, responses)
}

// GetSiteClient возвращает клиента сайта по ID: GET /api/v1/site-clients/:id
//
//	@Summary		Клиент сайта по ID
//	@Description	Возвращает клиента сайта по его ID, чтобы сверить данные перед сохранением связи.
//	@Tags			site
//	@Produce		json
//	@Param			id	path		string	true	"Десятичное целое от -9223372036854775808 до 9223372036854775807. Допустимы знак, ведущие нули и внешние пробелы. Некорректная строка возвращает invalid_id."	example(3586)
//	@Success		200	{object}	handlers.SiteClientResponse
//	@Failure		400	{object}	handlers.ErrorResponse
//	@Failure		404	{object}	handlers.ErrorResponse
//	@Failure		499	{object}	handlers.ErrorResponse	"Запрос отменён клиентом (нестандартный код 499)"
//	@Failure		500	{object}	handlers.ErrorResponse
//	@Failure		504	{object}	handlers.ErrorResponse	"Превышено время ожидания"
//	@Failure 502 {object} handlers.ErrorResponse "Источник вернул некорректные данные клиента"
//	@Failure 503 {object} handlers.ErrorResponse "site_source_unavailable"
//	@Router			/api/v1/site-clients/{id} [get]
func (h *ClientHandler) GetSiteClient(c *gin.Context) {
	id, ok := parseSiteID(c, c.Param("id"))
	if !ok {
		return
	}
	cl, err := h.clientService.GetSiteClient(c.Request.Context(), id)
	if err != nil {
		respondError(c, err)
		return
	}

	c.JSON(http.StatusOK, newSiteClientResponse(cl))
}

// SearchSiteCandidates получает запись SITE и автоматически ищет кандидатов CRM.
//
// @Summary Автоматический поиск кандидатов CRM по записи сайта
// @Description Возвращает карточку SITE и до 50 кандидатов CRM. При partial возвращаются кандидаты из полностью декодированных страниц. Причина — исчерпание бюджета страниц (page_budget_exceeded) или сбой чтения после полностью декодированной страницы (read_failed). Для имени короче двух кодовых точек или без поискового имени CRM не вызывается. search_reason присутствует при partial и not_performed.
// @Tags site
// @Produce json
// @Param id path string true "Десятичное целое от -9223372036854775808 до 9223372036854775807. Допустимы знак, ведущие нули и внешние пробелы." example(3586)
// @Success 200 {object} handlers.SiteCandidateSearchResponse
// @Failure 400 {object} handlers.ErrorResponse "invalid_id"
// @Failure 404 {object} handlers.ErrorResponse "site_client_not_found"
// @Failure 499 {object} handlers.ErrorResponse "request_canceled"
// @Failure 500 {object} handlers.ErrorResponse "internal_error"
// @Failure 502 {object} handlers.ErrorResponse "invalid_source_client_data, crm_source_invalid_response или crm_search_failed"
// @Failure 503 {object} handlers.ErrorResponse "site_source_unavailable или crm_source_unavailable"
// @Failure 504 {object} handlers.ErrorResponse "timeout"
// @Router /api/v1/site-clients/{id}/candidates [get]
func (h *ClientHandler) SearchSiteCandidates(c *gin.Context) {
	id, ok := parseSiteID(c, c.Param("id"))
	if !ok {
		return
	}
	result, err := h.clientService.SearchSiteCandidates(c.Request.Context(), id)
	if err != nil {
		respondError(c, err)
		return
	}
	response, err := newSiteCandidateSearchResponse(result)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

// SearchManual выполняет ручной поиск по имени или ID CRM.
//
// @Summary Ручной поиск в CRM
// @Description Для mode=name передайте query длиной не менее двух Unicode-кодовых точек после удаления внешних пробелов. Ответ содержит от 0 до 50 карточек в candidates. При исчерпании бюджета страниц или сбое чтения после полностью декодированной страницы search_status=partial, а search_reason равен page_budget_exceeded или read_failed соответственно. Для mode=id передайте канонический id от 1 до 9223372036854775807. Успешный ответ содержит одну карточку и search_status=completed. При completed поле search_reason отсутствует. Неизвестные свойства игнорируются. Одновременная передача query и id возвращает 400 invalid_body, даже если одно из полей равно null.
// @Tags crm
// @Accept json
// @Produce json
// @Param byName body handlers.ManualSearchByNameRequest true "Поиск по имени"
// @Param byID body handlers.ManualSearchByIDRequest true "Поиск по ID"
// @Success 200 {object} handlers.ManualSearchResponse
// @Failure 400 {object} handlers.ErrorResponse "invalid_body или query_too_short при имени короче двух Unicode-кодовых точек"
// @Failure 404 {object} handlers.ErrorResponse "crm_client_not_found при достоверном отсутствии карточки"
// @Failure 413 {object} handlers.ErrorResponse "request_too_large для тела больше 16 КиБ"
// @Failure 499 {object} handlers.ErrorResponse "request_canceled"
// @Failure 500 {object} handlers.ErrorResponse "internal_error"
// @Failure 502 {object} handlers.ErrorResponse "invalid_source_client_data, crm_source_invalid_response или crm_search_failed"
// @Failure 503 {object} handlers.ErrorResponse "crm_source_unavailable"
// @Failure 504 {object} handlers.ErrorResponse "timeout"
// @Router /api/v1/crm-clients/search [post]
func (h *ClientHandler) SearchManual(c *gin.Context) {
	req, err := bindManualSearchJSON(c)
	if err != nil {
		return
	}

	var clients []client.CRMClient
	status, reason := services.SiteCandidateSearchCompleted, ""
	switch req.Mode {
	case "name":
		if utf8.RuneCountInString(strings.TrimSpace(req.Query)) < 2 {
			respondBadRequest(c, "query_too_short", "Введите не менее двух символов имени или фамилии")
			return
		}
		result, searchErr := h.clientService.SearchManualClients(c.Request.Context(), req.Query)
		if searchErr != nil {
			respondError(c, searchErr)
			return
		}
		clients, status, reason = result.Candidates, result.SearchStatus, result.SearchReason
	case "id":
		var record client.CRMClient
		record, err = h.clientService.GetCRMClient(c.Request.Context(), req.ID)
		clients = []client.CRMClient{record}
	}
	if err != nil {
		respondError(c, err)
		return
	}
	responses, err := newCRMClientResponses(clients)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, ManualSearchResponse{Candidates: responses, SearchStatus: string(status), SearchReason: reason})
}
