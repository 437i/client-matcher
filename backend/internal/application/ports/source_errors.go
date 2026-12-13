package ports

import "errors"

var (
	ErrSiteSourceUnavailable    = errors.New("site source unavailable")
	ErrCRMSourceUnavailable     = errors.New("crm source unavailable")
	ErrCRMSourceInvalidResponse = errors.New("crm source invalid response")
	ErrCRMSearchFailed          = errors.New("crm search failed")
	ErrCRMSearchIncomplete      = errors.New("crm search incomplete")
)
