package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
)

func TestMapErrorSourceCategories(t *testing.T) {
	const raw = "synthetic upstream body webhook=https://example.invalid/token=secret"
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	tests := []struct {
		name    string
		cause   error
		status  int
		code    string
		message string
	}{
		{"SITE unavailable", ports.ErrSiteSourceUnavailable, http.StatusServiceUnavailable, "site_source_unavailable", "Внутренняя ошибка сервера"},
		{"CRM unavailable", ports.ErrCRMSourceUnavailable, http.StatusServiceUnavailable, "crm_source_unavailable", "Внутренняя ошибка сервера"},
		{"CRM invalid response", ports.ErrCRMSourceInvalidResponse, http.StatusBadGateway, "crm_source_invalid_response", "Внутренняя ошибка сервера"},
		{"CRM search failed", ports.ErrCRMSearchFailed, http.StatusBadGateway, "crm_search_failed", "Внутренняя ошибка сервера"},
		{"invalid source client data", client.ErrInvalidSourceData, http.StatusBadGateway, "invalid_source_client_data", "Источник вернул некорректные данные клиента"},
		{"late invalid source client data", errors.Join(client.ErrInvalidSourceData, ports.ErrCRMSearchIncomplete, ports.ErrCRMSearchReadFailed), http.StatusBadGateway, "invalid_source_client_data", "Источник вернул некорректные данные клиента"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, err := range []error{tc.cause, fmt.Errorf("application operation: %w: %s", tc.cause, raw)} {
				got := mapError(err)
				if got.status != tc.status || got.code != tc.code || got.message != tc.message {
					t.Fatalf("mapError() = %#v, want status=%d code=%q message=%q", got, tc.status, tc.code, tc.message)
				}
				logs.Reset()
				recorder := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(recorder)
				ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/crm-clients", nil)
				respondError(ctx, err)
				var body map[string]string
				if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &body); decodeErr != nil {
					t.Fatal(decodeErr)
				}
				if recorder.Code != tc.status || len(body) != 2 || body["code"] != tc.code || body["message"] != tc.message || recorder.Header().Get("Content-Type") != "application/json; charset=utf-8" {
					t.Fatalf("response = %d %s, want %d %q %q", recorder.Code, recorder.Body, tc.status, tc.code, tc.message)
				}
				for _, marker := range []string{raw, "synthetic", "example.invalid", "token=secret"} {
					if strings.Contains(recorder.Body.String(), marker) || strings.Contains(logs.String(), marker) {
						t.Fatal("source error leaked to response or logs")
					}
				}
				if !strings.Contains(logs.String(), tc.code) {
					t.Fatalf("log does not contain public error code: %s", logs.String())
				}
			}
		})
	}
}

func TestMapErrorPreservesExistingAndContextMappings(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"CRM not found", fmt.Errorf("lookup: %w", client.ErrCRMNotFound), http.StatusNotFound, "crm_client_not_found"},
		{"SITE not found", fmt.Errorf("lookup: %w", client.ErrSiteNotFound), http.StatusNotFound, "site_client_not_found"},
		{"incoming deadline", context.DeadlineExceeded, http.StatusGatewayTimeout, "timeout"},
		{"incoming cancellation", context.Canceled, statusClientClosedRequest, "request_canceled"},
		{"unknown", errors.New("synthetic internal failure"), http.StatusInternalServerError, "internal_error"},
		{"ambiguous Bitrix NOT_FOUND classified unavailable", fmt.Errorf("Bitrix NOT_FOUND: %w", ports.ErrCRMSourceUnavailable), http.StatusServiceUnavailable, "crm_source_unavailable"},
		{"CRM internal timeout retains source category", fmt.Errorf("CRM call: %w: %w", ports.ErrCRMSourceUnavailable, context.DeadlineExceeded), http.StatusServiceUnavailable, "crm_source_unavailable"},
		{"wrapped source category", fmt.Errorf("service: %w", ports.ErrCRMSearchFailed), http.StatusBadGateway, "crm_search_failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mapError(tc.err)
			if got.status != tc.status || got.code != tc.code {
				t.Fatalf("mapError() = %#v, want status=%d code=%q", got, tc.status, tc.code)
			}
		})
	}
}

func TestRespondErrorIncomingContextTakesPriority(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithDeadline(context.Background(), time.Unix(0, 0))
	t.Cleanup(stop)
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		status int
		code   string
	}{
		{"active", context.Background(), http.StatusServiceUnavailable, "crm_source_unavailable"},
		{"deadline", expired, http.StatusGatewayTimeout, "timeout"},
		{"cancellation", canceled, statusClientClosedRequest, "request_canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = httptest.NewRequestWithContext(tc.ctx, http.MethodGet, "/api/v1/crm-clients", nil)
			respondError(ctx, fmt.Errorf("application: %w: %w", ports.ErrCRMSourceUnavailable, context.DeadlineExceeded))
			var body ErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if response.Code != tc.status || body.Code != tc.code {
				t.Fatalf("response = %d %s, want %d %q", response.Code, response.Body, tc.status, tc.code)
			}
		})
	}
}
