package ports

import (
	"context"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

// CRMReaderBatch опционально читает карточки CRM по списку ID.
// Результат содержит только найденные записи. Пустой список не требует I/O.
// Сбой источника возвращается как ошибка, ошибка входящего ctx имеет приоритет.
type CRMReaderBatch interface {
	GetByIDs(ctx context.Context, ids []string) (map[string]client.CRMClient, error)
}

// SiteReaderBatch опционально читает записи сайта по списку ID.
// Семантика отсутствующих записей, пустого списка и ошибок та же, что у CRMReaderBatch.
type SiteReaderBatch interface {
	GetByIDs(ctx context.Context, ids []int64) (map[int64]client.SiteClient, error)
}
