package services_test

import (
	"context"
	"errors"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/google/uuid"
	"testing"
)

// Test: ListLinkDetails with batch reader
func TestListLinkDetailsBatch(t *testing.T) {
	links := []link.ClientLink{
		{CRMID: "10", SiteID: 1},
		{CRMID: "20", SiteID: 2},
		{CRMID: "10", SiteID: 3}, // Duplicate CRM ID
	}
	repo := &mockLinkRepo{links: links}

	var batchCalls [][]string
	batch := &mockBatchReader{
		getByIDs: func(_ context.Context, ids []string) (map[string]client.CRMClient, error) {
			batchCalls = append(batchCalls, ids)
			return map[string]client.CRMClient{
				"10": {ID: "10", SourceFullName: "Alice", Birthday: &client.Date{Year: 2000, Month: 1, Day: 15}},
				"20": {ID: "20", SourceFullName: "Bob", Birthday: &client.Date{Year: 1995, Month: 6, Day: 20}},
			}, nil
		},
	}

	svc := services.NewClientLinkService(batch, nil, repo, nil, nil)
	details, err := svc.ListLinkDetails(context.Background())

	if err != nil {
		t.Fatalf("ListLinkDetails failed: %v", err)
	}
	if len(details) != 3 {
		t.Fatalf("Expected 3 details, got %d", len(details))
	}
	if len(batchCalls) != 1 {
		t.Fatalf("Expected 1 batch call, got %d", len(batchCalls))
	}
	if len(batchCalls[0]) != 2 || batchCalls[0][0] != "10" || batchCalls[0][1] != "20" {
		t.Errorf("Batch IDs incorrect: %v", batchCalls[0])
	}

	// Check deduplication: CRM ID 10 should be fetched once, applied to indices 0 and 2
	if details[0].CRM == nil || details[0].CRM.SourceFullName != "Alice" {
		t.Errorf("details[0].CRM incorrect: %v", details[0].CRM)
	}
	if details[2].CRM == nil || details[2].CRM.SourceFullName != "Alice" {
		t.Errorf("details[2].CRM (duplicate ID) incorrect: %v", details[2].CRM)
	}
	if details[1].CRM == nil || details[1].CRM.SourceFullName != "Bob" {
		t.Errorf("details[1].CRM incorrect: %v", details[1].CRM)
	}
}

// Test: Empty list
func TestListLinkDetailsEmpty(t *testing.T) {
	repo := &mockLinkRepo{links: []link.ClientLink{}}
	batch := &mockBatchReader{
		getByIDs: func(_ context.Context, ids []string) (map[string]client.CRMClient, error) {
			t.Fatal("Should not call GetByIDs for empty list")
			return nil, nil
		},
	}

	svc := services.NewClientLinkService(batch, nil, repo, nil, nil)
	details, err := svc.ListLinkDetails(context.Background())

	if err != nil {
		t.Fatalf("ListLinkDetails failed: %v", err)
	}
	if len(details) != 0 {
		t.Errorf("Expected empty list, got %d items", len(details))
	}
}

// Test: Missing CRM cards (not found in batch response)
func TestListLinkDetailsMissingCard(t *testing.T) {
	links := []link.ClientLink{
		{CRMID: "10", SiteID: 1},
		{CRMID: "99", SiteID: 2}, // Not in response
	}
	repo := &mockLinkRepo{links: links}

	batch := &mockBatchReader{
		getByIDs: func(_ context.Context, ids []string) (map[string]client.CRMClient, error) {
			return map[string]client.CRMClient{
				"10": {ID: "10", SourceFullName: "Alice"},
			}, nil
		},
	}

	svc := services.NewClientLinkService(batch, nil, repo, nil, nil)
	details, err := svc.ListLinkDetails(context.Background())

	if err != nil {
		t.Fatalf("ListLinkDetails failed: %v", err)
	}
	if len(details) != 2 {
		t.Fatalf("Expected 2 details, got %d", len(details))
	}
	if details[0].CRM == nil || details[0].CRM.SourceFullName != "Alice" {
		t.Errorf("details[0].CRM incorrect")
	}
	if details[1].CRM != nil {
		t.Errorf("details[1].CRM should be nil for missing card, got %v", details[1].CRM)
	}
}

// Test: Batch returns error immediately (no fallback)
func TestListLinkDetailsBatchError(t *testing.T) {
	links := []link.ClientLink{{CRMID: "10", SiteID: 1}}
	repo := &mockLinkRepo{links: links}

	batch := &mockBatchReader{
		getByIDs: func(_ context.Context, ids []string) (map[string]client.CRMClient, error) {
			return nil, errors.New("batch read error")
		},
	}

	svc := services.NewClientLinkService(batch, nil, repo, nil, nil)
	_, err := svc.ListLinkDetails(context.Background())

	if err == nil {
		t.Fatal("Expected error from batch read")
	}
}

// Test: Context cancelled
func TestListLinkDetailsContextCancelled(t *testing.T) {
	links := []link.ClientLink{{CRMID: "10", SiteID: 1}}
	repo := &mockLinkRepo{links: links}

	batch := &mockBatchReader{}

	svc := services.NewClientLinkService(batch, nil, repo, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := svc.ListLinkDetails(ctx)

	if err == nil {
		t.Fatal("Expected context error")
	}
}

// Test: Invalid domain date becomes nil
func TestListLinkDetailsInvalidBirthdayCleared(t *testing.T) {
	links := []link.ClientLink{{CRMID: "10", SiteID: 1}}
	repo := &mockLinkRepo{links: links}

	batch := &mockBatchReader{
		getByIDs: func(_ context.Context, ids []string) (map[string]client.CRMClient, error) {
			return map[string]client.CRMClient{
				"10": {
					ID:             "10",
					SourceFullName: "Alice",
					Birthday:       &client.Date{Year: 2000, Month: 2, Day: 30}, // Invalid
				},
			}, nil
		},
	}

	svc := services.NewClientLinkService(batch, nil, repo, nil, nil)
	details, err := svc.ListLinkDetails(context.Background())

	if err != nil {
		t.Fatalf("ListLinkDetails failed: %v", err)
	}
	if len(details) != 1 {
		t.Fatalf("Expected 1 detail, got %d", len(details))
	}
	if details[0].CRM == nil || details[0].CRM.Birthday != nil {
		t.Errorf("Invalid birthday should be nil, got %v", details[0].CRM.Birthday)
	}
}

// Test: Fallback reader (no batch)
func TestListLinkDetailsFallback(t *testing.T) {
	links := []link.ClientLink{
		{CRMID: "10", SiteID: 1},
		{CRMID: "20", SiteID: 2},
	}
	repo := &mockLinkRepo{links: links}

	var getByIDCalls []string
	fallbackReader := &mockReader{
		getByID: func(_ context.Context, id string) (client.CRMClient, error) {
			getByIDCalls = append(getByIDCalls, id)
			if id == "10" {
				return client.CRMClient{ID: "10", SourceFullName: "Alice"}, nil
			}
			if id == "20" {
				return client.CRMClient{ID: "20", SourceFullName: "Bob"}, nil
			}
			return client.CRMClient{}, client.ErrCRMNotFound
		},
	}

	svc := services.NewClientLinkService(fallbackReader, nil, repo, nil, nil)
	details, err := svc.ListLinkDetails(context.Background())

	if err != nil {
		t.Fatalf("ListLinkDetails failed: %v", err)
	}
	if len(details) != 2 {
		t.Fatalf("Expected 2 details, got %d", len(details))
	}
	// Deduplication: each ID fetched once
	if len(getByIDCalls) != 2 {
		t.Errorf("Expected 2 GetByID calls, got %d", len(getByIDCalls))
	}
}

// Test: Fallback skips ErrInvalidCRMID
func TestListLinkDetailsFallbackInvalidID(t *testing.T) {
	links := []link.ClientLink{
		{CRMID: "10", SiteID: 1},
		{CRMID: "0042", SiteID: 2}, // Non-canonical, batch reader would skip
	}
	repo := &mockLinkRepo{links: links}

	fallbackReader := &mockReader{
		getByID: func(_ context.Context, id string) (client.CRMClient, error) {
			if id == "10" {
				return client.CRMClient{ID: "10", SourceFullName: "Alice"}, nil
			}
			return client.CRMClient{}, client.ErrInvalidCRMID
		},
	}

	svc := services.NewClientLinkService(fallbackReader, nil, repo, nil, nil)
	details, err := svc.ListLinkDetails(context.Background())

	if err != nil {
		t.Fatalf("ListLinkDetails failed: %v", err)
	}
	if len(details) != 2 {
		t.Fatalf("Expected 2 details, got %d", len(details))
	}
	if details[1].CRM != nil {
		t.Errorf("details[1].CRM should be nil for invalid ID")
	}
}

// Mocks
type mockLinkRepo struct {
	links []link.ClientLink
}

func (m *mockLinkRepo) LookupBySourceIDs(context.Context, string, int64) (bool, bool, error) {
	return false, false, nil
}

func (m *mockLinkRepo) List(context.Context) ([]link.ClientLink, error) {
	return m.links, nil
}

func (m *mockLinkRepo) Create(context.Context, link.Decision) (link.ClientLink, error) {
	return link.ClientLink{}, nil
}

func (*mockLinkRepo) SaveLink(context.Context, ports.LinkWrite) (link.ClientLink, error) {
	panic("unexpected save")
}

func (*mockLinkRepo) WasPairRevoked(context.Context, int64, string) (bool, error) {
	panic("unexpected revoked check")
}

type mockBatchReader struct {
	getByIDs func(context.Context, []string) (map[string]client.CRMClient, error)
}

func (m *mockBatchReader) Search(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error) {
	return nil, nil
}

func (m *mockBatchReader) GetByID(context.Context, string) (client.CRMClient, error) {
	return client.CRMClient{}, nil
}

func (m *mockBatchReader) GetByIDs(ctx context.Context, ids []string) (map[string]client.CRMClient, error) {
	if m.getByIDs != nil {
		return m.getByIDs(ctx, ids)
	}
	return map[string]client.CRMClient{}, nil
}

type mockReader struct {
	getByID func(context.Context, string) (client.CRMClient, error)
}

func (m *mockReader) Search(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error) {
	return nil, nil
}

func (m *mockReader) GetByID(ctx context.Context, id string) (client.CRMClient, error) {
	if m.getByID != nil {
		return m.getByID(ctx, id)
	}
	return client.CRMClient{}, nil
}

func (*mockLinkRepo) RevokeLink(context.Context, uuid.UUID, string, string) error {
	panic("unexpected revoke")
}
func (*mockLinkRepo) ReplaceLink(context.Context, uuid.UUID, ports.LinkWrite, string) (link.ClientLink, error) {
	panic("unexpected replace")
}

func (*mockLinkRepo) LinkByID(context.Context, uuid.UUID) (link.ClientLink, error) {
	panic("unexpected link lookup")
}
func (*mockLinkRepo) LookupExcluding(context.Context, uuid.UUID, string, int64) (bool, bool, error) {
	panic("unexpected excluding lookup")
}
