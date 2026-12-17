package ports

import (
	"context"
	"errors"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

// ErrCRMSearchReadFailed accompanies ErrCRMSearchIncomplete when reading fails
// after at least one fully decoded page.
var ErrCRMSearchReadFailed = errors.New("crm search read failed")

type CRMSearchOptions struct {
	Limit    int
	Birthday *client.Date
	Origin   string
}

// CRMReader сообщает о технической недоступности источника через
// ErrCRMSourceUnavailable, о некорректном ответе — через ErrCRMSourceInvalidResponse.
type CRMReader interface {
	// Search ищет по любым компонентам ФИО, независимо от порядка слов.
	// Реализация может использовать нормализацию, варианты имён и ранжирование.
	// Возвращает не более Limit кандидатов в стабильном порядке; пустой результат — не ошибка.
	// При валидной Birthday до обрезки по Limit все накопленные кандидаты
	// упорядочиваются по убыванию релевантности имени, затем по точному
	// совпадению даты рождения, затем по прежнему стабильному порядку адаптера.
	// Отсутствующая или невалидная Birthday оставляет порядок без изменений.
	// При ErrCRMSearchIncomplete кандидаты валидны, ранжированы и ограничены Limit.
	// ErrCRMSearchIncomplete без ErrCRMSearchReadFailed означает исчерпание бюджета страниц.
	// При любой другой ошибке кандидаты равны nil.
	Search(ctx context.Context, query string, options CRMSearchOptions) ([]client.CRMClient, error)

	// GetByID возвращает client.ErrCRMNotFound (можно обёрнутую), если записи нет.
	GetByID(ctx context.Context, id string) (client.CRMClient, error)
}
