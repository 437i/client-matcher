package bitrix24

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	b24 "github.com/bitrix24/b24gosdk"
)

var _ ports.CRMReaderBatch = (*Repo)(nil)

func (r *Repo) GetByIDs(ctx context.Context, ids []string) (map[string]client.CRMClient, error) {
	numericIDs := make([]int64, 0, len(ids))
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		numeric, err := strconv.ParseInt(id, 10, 64)
		if err != nil || numeric <= 0 || strconv.FormatInt(numeric, 10) != id {
			continue
		}
		if _, exists := seen[numeric]; !exists {
			seen[numeric] = struct{}{}
			numericIDs = append(numericIDs, numeric)
		}
	}

	const pageSize = 50
	records := make(map[string]client.CRMClient, len(numericIDs))
	for ids := range slices.Chunk(numericIDs, pageSize) {
		if err := r.readIDChunk(ctx, ids, records); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return records, nil
}

func (r *Repo) readIDChunk(ctx context.Context, ids []int64, records map[string]client.CRMClient) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	params := map[string]any{
		"entityTypeId": entityTypeID,
		"select":       []string{"id", titleField, lastField, firstField, patronymicField, birthdayField},
		"order":        map[string]string{"id": "ASC"},
		"filter":       map[string]any{"@id": ids},
	}
	page, err := r.sdk.Core().Call(ctx, itemList, params, b24.WithTimeout(r.policy.callTimeout))
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		classified := classifySDKError(ctx, itemList, err)
		if errors.Is(classified, ports.ErrCRMSearchFailed) {
			return bitrixError{itemList, ports.ErrCRMSourceInvalidResponse, err}
		}
		return classified
	}
	if page.Next != nil {
		return fmt.Errorf("bitrix24 %s: unexpected continuation: %w", itemList, ports.ErrCRMSourceInvalidResponse)
	}
	var result struct {
		Items json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(page.Result, &result); err != nil {
		return classifySDKError(ctx, itemList, err)
	}
	if result.Items == nil {
		return fmt.Errorf("bitrix24 %s: missing result.items: %w", itemList, ports.ErrCRMSourceInvalidResponse)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(result.Items, &items); err != nil {
		return classifySDKError(ctx, itemList, err)
	}
	for _, rawItem := range items {
		record, err := decodeItem(rawItem)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return fmt.Errorf("bitrix24 %s: %w", itemList, err)
		}
		id, _ := strconv.ParseInt(record.ID, 10, 64) // decodeItem returns a canonical positive int64.
		if _, exists := records[record.ID]; exists || !slices.Contains(ids, id) {
			return fmt.Errorf("bitrix24 %s: unexpected result ID: %w", itemList, ports.ErrCRMSourceInvalidResponse)
		}
		records[record.ID] = record
	}
	return nil
}
