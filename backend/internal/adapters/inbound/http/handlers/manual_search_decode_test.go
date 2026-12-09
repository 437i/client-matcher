package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestDecodeManualSearchJSONValid(t *testing.T) {
	tests := []struct {
		name string
		body string
		want manualSearchRequest
	}{
		{"name", `{"mode":"name","query":"  Иванов Иван  "}`, manualSearchRequest{Mode: "name", Query: "  Иванов Иван  "}},
		{"name unknown keys", `{"mode":"name","query":"Иван","extra":{"id":null}}`, manualSearchRequest{Mode: "name", Query: "Иван"}},
		{"minimum id", `{"mode":"id","id":"1"}`, manualSearchRequest{Mode: "id", ID: "1"}},
		{"maximum id", `{"mode":"id","id":"9223372036854775807"}`, manualSearchRequest{Mode: "id", ID: "9223372036854775807"}},
		{"id unknown keys", `{"mode":"id","id":"42","extra":[null,1]}`, manualSearchRequest{Mode: "id", ID: "42"}},
		{"surrounding whitespace", " \n{\"mode\":\"id\",\"id\":\"1\"}\t", manualSearchRequest{Mode: "id", ID: "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeManualSearchJSON([]byte(tt.body))
			if err != nil {
				t.Fatalf("decode error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("decoded request = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func invalidManualSearchBodies() []struct{ name, body string } {
	return []struct{ name, body string }{
		{"name whitespace", `{"mode":"name","query":" \t\n\u00a0"}`},
		{"name query missing", `{"mode":"name"}`},
		{"name query null", `{"mode":"name","query":null}`},
		{"name query number", `{"mode":"name","query":123}`},
		{"name query bool", `{"mode":"name","query":true}`},
		{"name query array", `{"mode":"name","query":[]}`},
		{"name query object", `{"mode":"name","query":{}}`},
		{"name with id", `{"mode":"name","query":"Иван","id":"1"}`},
		{"name with null id", `{"mode":"name","query":"Иван","id":null}`},
		{"name with object id", `{"mode":"name","query":"Иван","id":{}}`},
		{"id missing", `{"mode":"id"}`},
		{"id empty", `{"mode":"id","id":""}`},
		{"id zero", `{"mode":"id","id":"0"}`},
		{"id leading zero", `{"mode":"id","id":"01"}`},
		{"id plus", `{"mode":"id","id":"+1"}`},
		{"id negative", `{"mode":"id","id":"-1"}`},
		{"id decimal", `{"mode":"id","id":"1.0"}`},
		{"id leading space", `{"mode":"id","id":" 1"}`},
		{"id trailing space", `{"mode":"id","id":"1 "}`},
		{"id letters", `{"mode":"id","id":"abc"}`},
		{"id unicode digits", `{"mode":"id","id":"١"}`},
		{"id url", `{"mode":"id","id":"https://example.test/details/1/"}`},
		{"id overflow", `{"mode":"id","id":"9223372036854775808"}`},
		{"id null", `{"mode":"id","id":null}`},
		{"id number", `{"mode":"id","id":1}`},
		{"id bool", `{"mode":"id","id":true}`},
		{"id array", `{"mode":"id","id":[]}`},
		{"id object", `{"mode":"id","id":{}}`},
		{"id with query", `{"mode":"id","id":"1","query":"Иван"}`},
		{"id with null query", `{"mode":"id","id":"1","query":null}`},
		{"id with array query", `{"mode":"id","id":"1","query":[]}`},
		{"mode missing", `{"query":"Иван"}`},
		{"mode null", `{"mode":null,"query":"Иван"}`},
		{"mode number", `{"mode":1,"query":"Иван"}`},
		{"mode bool", `{"mode":true}`},
		{"mode array", `{"mode":[]}`},
		{"mode object", `{"mode":{}}`},
		{"mode title case", `{"mode":"Name","query":"Иван"}`},
		{"mode uppercase", `{"mode":"NAME","query":"Иван"}`},
		{"mode empty", `{"mode":"","query":"Иван"}`},
		{"mode unknown", `{"mode":"other","query":"Иван"}`},
		{"null", `null`},
		{"array", `[]`},
		{"string", `"str"`},
		{"number", `123`},
		{"bool", `true`},
		{"empty", ``},
		{"whitespace body", " \t\n"},
		{"empty object", `{}`},
		{"broken json", `{"mode":"name","query":`},
		{"two objects", `{"mode":"id","id":"1"}{}`},
		{"trailing junk", `{"mode":"id","id":"1"}junk`},
	}
}

func TestDecodeManualSearchJSONInvalid(t *testing.T) {
	for _, tt := range invalidManualSearchBodies() {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeManualSearchJSON([]byte(tt.body))
			if !errors.Is(err, errInvalidManualSearchBody) {
				t.Fatalf("decode error = %v, want invalid body error", err)
			}
			if got != (manualSearchRequest{}) {
				t.Fatalf("invalid body returned partial request: %#v", got)
			}
		})
	}
}

func TestBindManualSearchJSON(t *testing.T) {
	const limit = 16 * 1024
	valid := `{"mode":"name","query":"Иван"}`
	padded := func(body string, size int) string {
		return body + strings.Repeat(" ", size-len(body))
	}
	tests := []struct {
		name       string
		body       string
		want       manualSearchRequest
		wantStatus int
		wantError  ErrorResponse
	}{
		{name: "valid name", body: valid, want: manualSearchRequest{Mode: "name", Query: "Иван"}},
		{name: "valid id", body: `{"mode":"id","id":"1"}`, want: manualSearchRequest{Mode: "id", ID: "1"}},
		{name: "unknown keys", body: `{"mode":"id","id":"1","extra":null}`, want: manualSearchRequest{Mode: "id", ID: "1"}},
		{name: "below limit", body: padded(valid, limit-1), want: manualSearchRequest{Mode: "name", Query: "Иван"}},
		{name: "at limit", body: padded(valid, limit), want: manualSearchRequest{Mode: "name", Query: "Иван"}},
		{name: "invalid below limit", body: padded(`{}`, limit-1), wantStatus: 400, wantError: ErrorResponse{Code: "invalid_body", Message: "Некорректный запрос поиска"}},
		{name: "invalid at limit", body: padded(`{}`, limit), wantStatus: 400, wantError: ErrorResponse{Code: "invalid_body", Message: "Некорректный запрос поиска"}},
		{name: "above limit", body: padded(valid, limit+1), wantStatus: 413, wantError: ErrorResponse{Code: "request_too_large", Message: "Запрос слишком большой"}},
		{name: "oversized malformed body", body: strings.Repeat("x", limit+1), wantStatus: 413, wantError: ErrorResponse{Code: "request_too_large", Message: "Запрос слишком большой"}},
	}
	for _, tt := range invalidManualSearchBodies() {
		tests = append(tests, struct {
			name       string
			body       string
			want       manualSearchRequest
			wantStatus int
			wantError  ErrorResponse
		}{name: tt.name, body: tt.body, wantStatus: 400, wantError: ErrorResponse{Code: "invalid_body", Message: "Некорректный запрос поиска"}})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/crm-clients/search", strings.NewReader(tt.body))
			c.Request.Header.Set("Content-Type", "application/json")
			got, err := bindManualSearchJSON(c)
			if tt.wantStatus == 0 {
				if err != nil || got != tt.want {
					t.Fatalf("bind = %#v, %v; want %#v, nil", got, err, tt.want)
				}
				if c.Writer.Written() || recorder.Body.Len() != 0 {
					t.Fatal("successful binding wrote a response")
				}
				return
			}
			if err == nil || got != (manualSearchRequest{}) {
				t.Fatalf("bind = %#v, %v; want empty request and error", got, err)
			}
			if tt.wantStatus == http.StatusBadRequest && !errors.Is(err, errInvalidManualSearchBody) {
				t.Fatalf("bind error = %v, want invalid body error", err)
			}
			if tt.wantStatus == http.StatusRequestEntityTooLarge {
				var sizeErr *http.MaxBytesError
				if !errors.As(err, &sizeErr) || sizeErr.Limit != limit {
					t.Fatalf("bind error = %v, want MaxBytesError with limit %d", err, limit)
				}
			}
			assertManualSearchErrorResponse(t, recorder, tt.wantStatus, tt.wantError)
		})
	}
}

func assertManualSearchErrorResponse(t *testing.T, recorder *httptest.ResponseRecorder, status int, want ErrorResponse) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d", recorder.Code, status)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("response must be exactly one JSON object: %v", err)
	}
	if len(body) != 2 || body["code"] != want.Code || body["message"] != want.Message {
		t.Fatalf("response = %#v, want %#v", body, want)
	}
}
