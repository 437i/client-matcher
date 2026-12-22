package ports

import (
	"context"
	"time"
)

const MaxDiscoveryPageSize = 1000

type SiteCreatedCursor struct {
	CreatedAt time.Time
	ID        int64
}

type SiteBaselineSnapshot struct {
	RowCount     int64
	MaxID        *int64
	MaxCreatedAt *time.Time
	IDs          []int64 // Полный набор в порядке ID при IDsComplete, иначе nil. Пустой SITE: IDsComplete=true, IDs=nil.
	IDsComplete  bool
}

// SiteDiscoveryReader читает ключи SITE для фонового обнаружения. CSV SITE этот порт не поддерживает.
// Размер страницы должен быть в диапазоне [1, MaxDiscoveryPageSize].
// Неверные параметры дают ErrInvalidDiscoveryQuery, сбои источника — ErrSiteSourceUnavailable.
// Ошибка входящего контекста имеет приоритет. При ошибке частичные результаты не возвращаются.
type SiteDiscoveryReader interface {
	// ReadBaselineSnapshot читает агрегаты и, если RowCount <= maxStoredIDs, все ID
	// в одном согласованном read-only снимке. maxStoredIDs должен быть неотрицательным.
	ReadBaselineSnapshot(ctx context.Context, maxStoredIDs int) (SiteBaselineSnapshot, error)
	// ReadCreatedPage читает в порядке (created_at, id) строго после after, если курсор задан,
	// до upper включительно. NULL created_at пропускается. Время сравнивается как timestamp(6) SITE;
	// наносекундные доли меньше микросекунды усекаются до точности колонки без округления.
	ReadCreatedPage(ctx context.Context, after *SiteCreatedCursor, upper time.Time, limit int) ([]DiscoveredSite, error)
	// ReadIDPage читает в порядке ID из (afterID, upperID], в том числе строки с NULL created_at.
	// afterID должен быть не больше upperID.
	ReadIDPage(ctx context.Context, afterID, upperID int64, limit int) ([]DiscoveredSite, error)
}
