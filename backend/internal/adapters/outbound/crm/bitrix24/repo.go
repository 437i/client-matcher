package bitrix24

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/platform/config"
	b24 "github.com/bitrix24/b24gosdk"
)

const (
	entityTypeID  = 135
	itemGet       = "crm.item.get"
	itemList      = "crm.item.list"
	titleField    = "title"
	birthdayField = "ufCrm7_1656048422"
)

type policy struct {
	maxPages, maxConditions    int
	searchTimeout, callTimeout time.Duration
	expandTypos                bool
	verificationMaxPages       int
	verificationTimeout        time.Duration
}

type Repo struct {
	sdk    *b24.Client
	policy policy
}

type searchHTTPStats struct {
	mu       sync.Mutex
	attempts int
	failures int
}

type searchHTTPStatsKey struct{}

func (s *searchHTTPStats) add(failed bool) {
	s.mu.Lock()
	s.attempts++
	if failed {
		s.failures++
	}
	s.mu.Unlock()
}

func (s *searchHTTPStats) snapshot() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attempts, s.failures
}

type Options struct {
	VerificationMaxPages int
	VerificationTimeout  time.Duration
}

var _ ports.CRMReader = (*Repo)(nil)

var loopbackTransport = &http.Transport{
	DialContext:     (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	IdleConnTimeout: 90 * time.Second,
}

func New(webhook string) (*Repo, error) {
	return NewWithOptions(webhook, Options{})
}

func NewWithOptions(webhook string, opts Options) (*Repo, error) {
	repo, err := newWebhookRepo(webhook, &http.Client{})
	if err != nil {
		return nil, err
	}
	if opts.VerificationMaxPages > 0 {
		repo.policy.verificationMaxPages = opts.VerificationMaxPages
	}
	if opts.VerificationTimeout > 0 {
		repo.policy.verificationTimeout = opts.VerificationTimeout
	}
	return repo, nil
}

func newWebhookRepo(webhook string, transportClient *http.Client) (*Repo, error) {
	if err := config.ValidateBitrix24WebhookURL(webhook); err != nil {
		return nil, err
	}
	httpClient := *transportClient
	if strings.EqualFold(webhook[:5], "http:") && httpClient.Transport == nil {
		httpClient.Transport = loopbackTransport
	}
	baseTransport := httpClient.Transport
	if baseTransport == nil {
		baseTransport = http.DefaultTransport
	}
	httpClient.Transport = paginationIntegrityTransport{base: searchStatsTransport{base: baseTransport}}
	httpClient.Timeout = 3 * time.Second
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return NewWithClient(b24.NewClient(webhook, b24.WithHTTPClient(&httpClient), b24.WithRetry(b24.RetryConfig{MaxAttempts: 1}))), nil
}

var errInvalidPagination = errors.New("bitrix24 pagination metadata is invalid")

type paginationIntegrityTransport struct{ base http.RoundTripper }

var errSearchTransport = errors.New("bitrix24 search transport error")

type searchTransportError struct{ cause error }

func (e searchTransportError) Error() string        { return e.cause.Error() }
func (e searchTransportError) Unwrap() error        { return e.cause }
func (e searchTransportError) Is(target error) bool { return target == errSearchTransport }

type searchStatsTransport struct{ base http.RoundTripper }

func (t searchStatsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	stats, _ := req.Context().Value(searchHTTPStatsKey{}).(*searchHTTPStats)
	resp, err := t.base.RoundTrip(req)
	if stats != nil && isItemListRequest(req.URL) {
		failed := err != nil || resp == nil || resp.StatusCode < 200 || resp.StatusCode >= 300
		stats.add(failed)
		if err != nil {
			err = searchTransportError{err}
		}
	}
	return resp, err
}

func (t paginationIntegrityTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !isItemListRequest(req.URL) {
		return t.base.RoundTrip(req)
	}
	var requestBody []byte
	var err error
	if req.Body != nil {
		requestBody, err = io.ReadAll(req.Body)
		closeErr := req.Body.Close()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		return nil, errors.Join(errInvalidPagination, err)
	}
	var requestParams map[string]json.RawMessage
	if err := json.Unmarshal(requestBody, &requestParams); err != nil {
		return nil, errors.Join(errInvalidPagination, err)
	}
	offset := 0
	if rawOffset, ok := requestParams["start"]; ok {
		offset, ok = paginationInteger(rawOffset)
		if !ok || offset < 0 {
			return nil, errInvalidPagination
		}
	}
	req.Body = io.NopCloser(bytes.NewReader(requestBody))
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp == nil || resp.Body == nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp, err
	}
	body, err := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err := validatePaginationEnvelope(body, offset); err != nil {
		return nil, errors.Join(errInvalidPagination, err)
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

func isItemListRequest(u *url.URL) bool {
	return strings.HasSuffix(strings.TrimSuffix(u.Path, "/"), "/crm.item.list.json")
}

func validatePaginationEnvelope(body []byte, offset int) error {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return invalidPagination(fmt.Errorf("decode pagination envelope: %w", err))
	}
	if apiError, ok := envelope["error"]; ok && strings.TrimSpace(string(apiError)) != "null" && strings.TrimSpace(string(apiError)) != `""` {
		return nil
	}
	resultRaw, ok := envelope["result"]
	if !ok {
		return invalidPagination(errors.New("pagination envelope has no result"))
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(resultRaw, &result); err != nil || result == nil {
		return invalidPagination(errors.New("pagination result is not an object"))
	}
	items, ok := result["items"]
	if !ok {
		return invalidPagination(errors.New("pagination result has no items"))
	}
	trimmedItems := strings.TrimSpace(string(items))
	if trimmedItems != "null" && !strings.HasPrefix(trimmedItems, "[") {
		return invalidPagination(errors.New("pagination items is not an array or null"))
	}
	if trimmedItems != "null" {
		var rows []json.RawMessage
		if err := json.Unmarshal(items, &rows); err != nil {
			return invalidPagination(fmt.Errorf("decode pagination items: %w", err))
		}
	}
	next, hasNext := envelope["next"]
	total, hasTotal := envelope["total"]
	if hasTotal && string(total) != "null" {
		count, ok := paginationInteger(total)
		if !ok || count < 0 {
			return invalidPagination(errors.New("pagination total is not a nonnegative integer"))
		}
		if hasNext && string(next) != "null" {
			cursor, ok := paginationInteger(next)
			if !ok || cursor <= 0 || cursor >= count {
				return invalidPagination(errors.New("pagination next contradicts total"))
			}
		} else if int64(offset)+int64(len(rowsInItems(items))) < int64(count) {
			return invalidPagination(errors.New("pagination ended before total rows were read"))
		}
	}
	if !hasNext || string(next) == "null" {
		return nil
	}
	cursor, ok := paginationInteger(next)
	if !ok || cursor <= 0 {
		return invalidPagination(errors.New("pagination next is not a positive integer"))
	}
	return nil
}

func rowsInItems(items json.RawMessage) []json.RawMessage {
	var rows []json.RawMessage
	if string(items) == "null" {
		return rows
	}
	_ = json.Unmarshal(items, &rows)
	return rows
}

func paginationInteger(raw json.RawMessage) (int, bool) {
	var number int
	if err := json.Unmarshal(raw, &number); err != nil {
		return 0, false
	}
	return number, true
}

func invalidPagination(cause error) error {
	return errors.Join(errInvalidPagination, b24.ErrNoRows, cause)
}

func NewWithClient(sdk *b24.Client) *Repo {
	return &Repo{sdk: sdk, policy: policy{
		maxPages:             20,
		maxConditions:        128,
		searchTimeout:        12 * time.Second,
		callTimeout:          4 * time.Second,
		verificationMaxPages: 20,
		verificationTimeout:  15 * time.Second,
	}}
}

type item struct {
	ID       b24.ID `json:"id"`
	Title    string `json:"title"`
	Birthday string `json:"ufCrm7_1656048422"`
}

func decodeItem(raw json.RawMessage) (client.CRMClient, error) {
	var dto item
	if err := json.Unmarshal(raw, &dto); err != nil || dto.ID <= 0 {
		return client.CRMClient{}, client.ErrInvalidSourceData
	}
	record := client.CRMClient{ID: dto.ID.String(), SourceFullName: dto.Title}
	if dto.Birthday != "" {
		rawDate := dto.Birthday
		if len(rawDate) != len(time.DateOnly) {
			if _, err := time.Parse(time.RFC3339, rawDate); err != nil || !validTimestampOffset(rawDate) {
				return client.CRMClient{}, client.ErrInvalidSourceData
			}
			rawDate = rawDate[:len(time.DateOnly)]
		}
		date, err := client.ParseDate(rawDate)
		if err != nil {
			return client.CRMClient{}, client.ErrInvalidSourceData
		}
		record.Birthday = &date
	}
	return record, nil
}

func validTimestampOffset(value string) bool {
	if strings.HasSuffix(value, "Z") {
		return true
	}
	offset := value[len(value)-6:]
	// time.Parse accepts offsets whose hours or minutes reach 24 or 60.
	return offset[1:3] <= "23" && offset[4:] <= "59"
}

func (r *Repo) GetByID(ctx context.Context, id string) (client.CRMClient, error) {
	numeric, err := strconv.ParseInt(id, 10, 64)
	if err != nil || numeric <= 0 || strconv.FormatInt(numeric, 10) != id {
		return client.CRMClient{}, client.ErrInvalidCRMID
	}
	raw, err := r.sdk.Core().CallJSON(ctx, itemGet, map[string]any{"entityTypeId": entityTypeID, "id": numeric}, b24.WithIdempotent(), b24.WithTimeout(r.policy.callTimeout))
	if err != nil {
		return client.CRMClient{}, classifySDKError(ctx, itemGet, err)
	}
	if err := ctx.Err(); err != nil {
		return client.CRMClient{}, err
	}
	var result struct {
		Item json.RawMessage `json:"item"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return client.CRMClient{}, classifySDKError(ctx, itemGet, err)
	}
	if b24.Result(result.Item).Kind() != b24.KindObject {
		return client.CRMClient{}, fmt.Errorf("bitrix24 %s: expected result.item object: %w", itemGet, ports.ErrCRMSourceInvalidResponse)
	}
	record, err := decodeItem(result.Item)
	if ctx.Err() != nil {
		return client.CRMClient{}, ctx.Err()
	}
	if err != nil || record.ID != id {
		return client.CRMClient{}, client.ErrInvalidSourceData
	}
	return record, nil
}

// bitrixError exposes the cause to errors.Is and errors.As without rendering
// SDK response bodies or transport diagnostics in its message.
type bitrixError struct {
	operation string
	category  error
	cause     error
}

func (e bitrixError) Error() string { return "bitrix24 " + e.operation + ": " + e.category.Error() }

func (e bitrixError) Unwrap() []error { return []error{e.category, e.cause} }

func classifySDKError(ctx context.Context, operation string, err error) error {
	category := ctx.Err()
	if category == nil {
		category = sdkErrorCategory(operation, err)
	}
	return bitrixError{operation, category, err}
}

func sdkErrorCategory(operation string, err error) error {
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	var network net.Error
	var api *b24.APIError
	switch {
	case errors.Is(err, errInvalidPagination):
		return ports.ErrCRMSourceInvalidResponse
	case errors.Is(err, b24.ErrNoRows), errors.As(err, &syntax), errors.As(err, &shape):
		return ports.ErrCRMSourceInvalidResponse
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.As(err, &network):
		return ports.ErrCRMSourceUnavailable
	case errors.As(err, &api):
		switch api.HTTPStatus {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusPaymentRequired,
			http.StatusNotFound, http.StatusRequestTimeout, http.StatusTooManyRequests:
			return ports.ErrCRMSourceUnavailable
		}
		if api.HTTPStatus >= http.StatusInternalServerError {
			return ports.ErrCRMSourceUnavailable
		}
		code, _ := b24.CodeOf(api)
		switch code {
		case "NOT_FOUND", "INVALID_CREDENTIALS", "NO_AUTH_FOUND", "EXPIRED_TOKEN", "INVALID_TOKEN", "INVALID_GRANT",
			"ACCESS_DENIED", "INSUFFICIENT_SCOPE", "PAYMENT_REQUIRED", "QUERY_LIMIT_EXCEEDED", "OPERATION_TIME_LIMIT", "OVERLOAD_LIMIT",
			b24.CodeV3AccessDenied, b24.CodeV3EntityNotFound:
			return ports.ErrCRMSourceUnavailable
		}
		if operation == itemList && (code != "" || api.HTTPStatus == http.StatusBadRequest || api.HTTPStatus == http.StatusUnprocessableEntity) {
			return ports.ErrCRMSearchFailed
		}
	}
	return ports.ErrCRMSourceUnavailable
}
