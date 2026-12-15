package bitrix24

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
)

func TestGetByIDsWire(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
		fail bool
	}{
		{"invalid IDs only", 0, false},
		{"one chunk", 50, false},
		{"two chunks", 51, false},
		{"multiple chunks", 101, false},
		{"late failure", 51, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const baseID int64 = 9007199254740992
			ids := []string{"01", "+2", "-1", "0", "x", "9223372036854775808"}
			for i := range tc.size {
				id := strconv.FormatInt(baseID+int64(i)+1, 10)
				ids = append(ids, id, id)
			}
			calls := 0
			transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				var params struct {
					Entity int64              `json:"entityTypeId"`
					Select []string           `json:"select"`
					Order  map[string]string  `json:"order"`
					Filter map[string][]int64 `json:"filter"`
				}
				if err := json.NewDecoder(req.Body).Decode(&params); err != nil {
					t.Errorf("decode request: %v", err)
					return nil, err
				}
				if req.Method != http.MethodPost || !isItemListRequest(req.URL) || params.Entity != 135 ||
					!slices.Equal(params.Select, []string{"id", titleField, lastField, firstField, patronymicField, birthdayField}) ||
					len(params.Order) != 1 || params.Order["id"] != "ASC" || len(params.Filter) != 1 {
					t.Errorf("unexpected request: %s %s %+v", req.Method, req.URL.Path, params)
				}
				start := calls * 50
				var wantIDs []int64
				for i := start; i < min(start+50, tc.size); i++ {
					wantIDs = append(wantIDs, baseID+int64(i)+1)
				}
				calls++
				if !slices.Equal(params.Filter["@id"], wantIDs) {
					t.Errorf("chunk %d: IDs = %v, want %v", calls, params.Filter["@id"], wantIDs)
				}
				status, body := http.StatusOK, `{"result":{"items":null},"total":0}`
				if calls == 1 {
					body = fmt.Sprintf(`{"result":{"items":[{"id":%d,"title":"Синтетическая карточка","%s":"2000-02-29"}]},"total":1}`, baseID+1, birthdayField)
				} else if tc.fail {
					status, body = http.StatusTooManyRequests, `{"error":"QUERY_LIMIT_EXCEEDED"}`
				} else if calls == 2 {
					body = `{"result":{"items":[]},"total":0}`
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			got, err := repo.GetByIDs(t.Context(), ids)
			if calls != (tc.size+49)/50 {
				t.Fatalf("calls = %d, size = %d", calls, tc.size)
			}
			if tc.fail {
				if got != nil || !errors.Is(err, ports.ErrCRMSourceUnavailable) {
					t.Fatalf("records = %v, err = %v", got, err)
				}
				return
			}
			if err != nil || got == nil {
				t.Fatalf("records = %v, err = %v", got, err)
			}
			if tc.size == 0 {
				if len(got) != 0 {
					t.Fatalf("unexpected records: %v", got)
				}
				return
			}
			card := got[strconv.FormatInt(baseID+1, 10)]
			if len(got) != 1 || card.SourceFullName != "Синтетическая карточка" || card.Birthday == nil || card.Birthday.String() != "2000-02-29" {
				t.Fatalf("unexpected records: %v", got)
			}
		})
	}
}

func TestGetByIDsPrioritizesRequestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		cancel()
		return nil, errors.New("transport failed")
	})
	repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByIDs(ctx, []string{"42"})
	if got != nil || err != context.Canceled {
		t.Fatalf("records = %v, err = %v", got, err)
	}
}

func TestGetByIDsRejectsIncompleteOrRejectedList(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"unexpected continuation", http.StatusOK, `{"result":{"items":[{"id":42}]},"next":1}`},
		{"filter rejected", http.StatusBadRequest, `{"error":"INVALID_FILTER"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				calls++
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			got, err := repo.GetByIDs(t.Context(), []string{"42"})
			if got != nil || !errors.Is(err, ports.ErrCRMSourceInvalidResponse) || calls != 1 {
				t.Fatalf("records = %v, err = %v, calls = %d", got, err, calls)
			}
		})
	}
}

func TestGetByIDsDecodeErrorInvalidBirthdayAbortsBatch(t *testing.T) {
	calls := 0
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		calls++
		body := fmt.Sprintf(`{"result":{"items":[{"id":42,"title":"Карточка","%s":"2024-02-30"}]}}`, birthdayField)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByIDs(t.Context(), []string{"42"})
	if got != nil || !errors.Is(err, client.ErrInvalidSourceData) || calls != 1 {
		t.Fatalf("records = %v, err = %v, calls = %d", got, err, calls)
	}
}

func TestGetByIDsTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByIDs(ctx, []string{"42"})
	if got != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("records = %v, err = %v", got, err)
	}
}
