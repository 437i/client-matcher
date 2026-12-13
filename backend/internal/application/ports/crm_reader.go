package ports

import (
	"context"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

// CRMReader сообщает о технической недоступности источника через
// ErrCRMSourceUnavailable, о некорректном ответе — через ErrCRMSourceInvalidResponse.
type CRMReader interface {
	// Search ищет по любым компонентам ФИО, независимо от порядка слов.
	// Реализация может использовать нормализацию, варианты имён и ранжирование.
	// Возвращает не более limit кандидатов в стабильном порядке; пустой результат — не ошибка.
	// При ErrCRMSearchIncomplete кандидаты валидны, ранжированы и ограничены limit.
	// При любой другой ошибке кандидаты равны nil. Сбой обозначается ErrCRMSearchFailed.
	Search(ctx context.Context, query string, limit int) ([]client.CRMClient, error)

	// GetByID возвращает client.ErrCRMNotFound (можно обёрнутую), если записи нет.
	GetByID(ctx context.Context, id string) (client.CRMClient, error)
}
