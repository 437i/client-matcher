package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

var errInvalidManualSearchBody = errors.New("invalid manual search body")

type manualSearchRequest struct {
	Mode  string `json:"mode"`
	Query string `json:"query"`
	ID    string `json:"id"`
}

func decodeManualSearchJSON(body []byte) (manualSearchRequest, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return manualSearchRequest{}, errInvalidManualSearchBody
	}
	var req manualSearchRequest
	if err := json.Unmarshal(fields["mode"], &req.Mode); err != nil {
		return manualSearchRequest{}, errInvalidManualSearchBody
	}
	switch req.Mode {
	case "name":
		if _, present := fields["id"]; present {
			return manualSearchRequest{}, errInvalidManualSearchBody
		}
		if err := json.Unmarshal(fields["query"], &req.Query); err != nil || strings.TrimSpace(req.Query) == "" {
			return manualSearchRequest{}, errInvalidManualSearchBody
		}
	case "id":
		if _, present := fields["query"]; present {
			return manualSearchRequest{}, errInvalidManualSearchBody
		}
		if err := json.Unmarshal(fields["id"], &req.ID); err != nil {
			return manualSearchRequest{}, errInvalidManualSearchBody
		}
		if _, err := bitrixChildCardURL(req.ID); err != nil {
			return manualSearchRequest{}, errInvalidManualSearchBody
		}
	default:
		return manualSearchRequest{}, errInvalidManualSearchBody
	}
	return req, nil
}

func bindManualSearchJSON(c *gin.Context) (manualSearchRequest, error) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 16*1024))
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		c.JSON(http.StatusRequestEntityTooLarge, ErrorResponse{Code: "request_too_large", Message: "Запрос слишком большой"})
		return manualSearchRequest{}, err
	}
	if err != nil {
		respondBadRequest(c, "invalid_body", "Некорректный запрос поиска")
		return manualSearchRequest{}, err
	}
	req, err := decodeManualSearchJSON(body)
	if err != nil {
		respondBadRequest(c, "invalid_body", "Некорректный запрос поиска")
	}
	return req, err
}
