package handlers

import (
	"net/http"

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

func (h *ClientHandler) SearchManual(c *gin.Context) {
	req, err := bindManualSearchJSON(c)
	if err != nil {
		return
	}

	var clients []client.CRMClient
	switch req.Mode {
	case "name":
		clients, err = h.clientService.SearchClients(c.Request.Context(), req.Query)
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
	c.JSON(http.StatusOK, responses)
}
