//go:build integrationdiagnostic

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/437i/client-matcher/backend/internal/adapters/outbound/crm/bitrix24"
	b24 "github.com/bitrix24/b24gosdk"
)

const (
	maxResponse       = 1 << 20
	maxFieldsResponse = 2 << 20
)

var errTooLarge = errors.New("RESPONSE_TOO_LARGE")
var errUnexpectedRequest = errors.New("UNEXPECTED_REQUEST")

type numberMeta struct {
	Kind  string `json:"kind"`
	Value int    `json:"-"`
	Valid bool   `json:"valid_integer"`
}

func (m numberMeta) unknown() bool {
	return oneOf(m.Kind, "missing", "null")
}

type envelope struct {
	HTTP           int         `json:"http_status"`
	JSON           bool        `json:"json_envelope"`
	Result         bool        `json:"result_present"`
	Error          bool        `json:"error_present"`
	Next           numberMeta  `json:"next"`
	Total          numberMeta  `json:"total"`
	ItemsKind      string      `json:"items_kind"`
	Rows           int         `json:"-"`
	Fields         recordShape `json:"-"`
	code           string
	filterRejected bool
}

type observer struct {
	transport  http.RoundTripper
	responses  []envelope
	starts     []numberMeta
	failure    string
	quota      bool
	budget     *anomalyLimiter
	httpStatus int
	retryAfter string
}

func (o *observer) reset() {
	o.responses = nil
	o.starts = nil
	o.failure = ""
	o.httpStatus = 0
	o.retryAfter = ""
}

func (o *observer) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || req.URL.Scheme != "http" || req.URL.Host != "127.0.0.1:8081" || req.URL.User != nil || req.URL.RawQuery != "" ||
		!oneOf(req.URL.EscapedPath(), "/crm.item.fields.json", "/crm.item.list.json", "/crm.item.get.json") {
		o.failure = "UNEXPECTED_REQUEST"
		return nil, errUnexpectedRequest
	}
	if o.quota {
		return nil, errUnexpectedRequest
	}
	if req.URL.Path == "/crm.item.list.json" {
		var params map[string]json.RawMessage
		if req.GetBody == nil {
			o.failure = "UNEXPECTED_REQUEST"
			return nil, errUnexpectedRequest
		}
		body, err := req.GetBody()
		if err != nil {
			o.failure = "UNEXPECTED_REQUEST"
			return nil, errUnexpectedRequest
		}
		err = json.NewDecoder(io.LimitReader(body, 16<<10)).Decode(&params)
		body.Close()
		if err != nil {
			o.failure = "UNEXPECTED_REQUEST"
			return nil, errUnexpectedRequest
		}
		o.starts = append(o.starts, parseNumber(params["start"]))
	}
	if o.budget != nil {
		if reason := o.budget.before(req.Context(), req.URL.Path == "/crm.item.get.json"); reason != "" {
			o.failure = reason
			return nil, errUnexpectedRequest
		}
	}
	resp, err := o.transport.RoundTrip(req)
	if err != nil {
		o.failure = transportFailure(err)
		return nil, err
	}
	o.httpStatus, o.retryAfter = resp.StatusCode, resp.Header.Get("Retry-After")
	if o.budget != nil && o.httpStatus == http.StatusTooManyRequests {
		o.budget.stop = "HTTP_429"
	}
	limit := maxResponse
	if req.URL.Path == "/crm.item.fields.json" {
		limit = maxFieldsResponse
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	resp.Body.Close()
	if len(data) > limit {
		o.failure = "RESPONSE_TOO_LARGE"
		return nil, errTooLarge
	}
	if err != nil {
		o.failure = transportFailure(err)
		return nil, err
	}
	summary := inspectEnvelope(resp.StatusCode, data)
	o.responses = append(o.responses, summary)
	if oneOf(summary.code, "QUERY_LIMIT_EXCEEDED", "OPERATION_TIME_LIMIT") {
		o.quota = true
	}
	resp.Body = io.NopCloser(bytes.NewReader(data))
	return resp, nil
}

func newBitrixClient(url string, transport http.RoundTripper) (*b24.Client, *observer, func()) {
	cleanup := func() {}
	if transport == nil {
		direct := &http.Transport{
			DialContext:       (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			IdleConnTimeout:   90 * time.Second,
			DisableKeepAlives: true,
		}
		transport, cleanup = direct, direct.CloseIdleConnections
	}
	o := &observer{transport: bitrix24.DiagnosticSearchTransport(transport)}
	httpClient := &http.Client{Transport: o, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return b24.NewClient(url, b24.WithHTTPClient(httpClient), b24.WithRetry(b24.RetryConfig{MaxAttempts: 1})), o, cleanup
}

func inspectEnvelope(status int, data []byte) envelope {
	out := envelope{HTTP: status, Next: numberMeta{Kind: "missing"}, Total: numberMeta{Kind: "missing"}, ItemsKind: "missing"}
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil || raw == nil {
		return out
	}
	out.JSON = true
	result, hasResult := raw["result"]
	out.Result = hasResult
	apiError, hasError := raw["error"]
	out.Error = hasError
	if hasError {
		var code string
		if json.Unmarshal(apiError, &code) == nil {
			out.code = knownBitrixCode(code)
			out.filterRejected = oneOf(strings.ToUpper(code), "INVALID_FILTER", "ERROR_INVALID_FILTER", "INVALID_ARG_VALUE")
		}
	}
	out.Next, out.Total = parseNumber(raw["next"]), parseNumber(raw["total"])
	if items, ok := b24.Unwrap(result, "items"); ok {
		out.ItemsKind = jsonKind(items)
		var rows []json.RawMessage
		if out.ItemsKind == "array" && json.Unmarshal(items, &rows) == nil {
			out.Rows = len(rows)
		}
	}
	if item, ok := b24.Unwrap(result, "item"); ok {
		out.Fields = shapeOf(item)
	}
	return out
}

func jsonKind(raw json.RawMessage) string {
	if raw == nil {
		return "missing"
	}
	return b24.Result(raw).Kind().String()
}

func parseNumber(raw json.RawMessage) numberMeta {
	m := numberMeta{Kind: jsonKind(raw)}
	value := string(bytes.TrimSpace(raw))

	if oneOf(m.Kind, "number", "string") {
		var err error
		if m.Kind == "string" {
			err = json.Unmarshal(raw, &value)
		}
		if err == nil {
			m.Value, err = strconv.Atoi(value)
		}
		m.Valid = err == nil
	}
	return m
}

func knownBitrixCode(code string) string {
	switch strings.ToUpper(code) {
	case "QUERY_LIMIT_EXCEEDED":
		return "QUERY_LIMIT_EXCEEDED"
	case "OPERATION_TIME_LIMIT":
		return "OPERATION_TIME_LIMIT"
	case "ACCESS_DENIED":
		return "ACCESS_DENIED"
	case "INSUFFICIENT_SCOPE":
		return "INSUFFICIENT_SCOPE"
	case "NO_AUTH_FOUND":
		return "NO_AUTH_FOUND"
	case "INVALID_CREDENTIALS":
		return "INVALID_CREDENTIALS"
	case "NOT_FOUND":
		return "NOT_FOUND"
	case "INVALID_ARG_VALUE":
		return "INVALID_ARG_VALUE"
	case "ERROR_METHOD_NOT_FOUND":
		return "ERROR_METHOD_NOT_FOUND"
	default:
		return ""
	}
}

func transportFailure(err error) string {
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		return "TIMEOUT"
	}
	if errors.Is(err, context.Canceled) {
		return "CANCELED"
	}
	return "TRANSPORT_ERROR"
}

func (o *observer) status(err error) string {
	if o.failure != "" {
		return o.failure
	}
	for _, e := range o.responses {
		switch {
		case e.Error && e.code != "":
			return e.code
		case e.Error:
			return "BITRIX_API_ERROR"
		case e.HTTP < 200 || e.HTTP >= 300:
			return "HTTP_ERROR"
		case !e.JSON || !e.Result:
			return "INVALID_RESPONSE"
		}
	}
	if err != nil {
		if len(o.responses) == 0 {
			return transportFailure(err)
		}
		return "INVALID_RESPONSE"
	}
	return "PASS"
}
