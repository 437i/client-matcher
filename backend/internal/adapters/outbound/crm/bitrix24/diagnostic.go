//go:build integrationdiagnostic

package bitrix24

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/437i/client-matcher/backend/internal/domain/client"
	b24 "github.com/bitrix24/b24gosdk"
)

func NewDiagnosticRepo(sdk *b24.Client) *Repo {
	repo := NewWithClient(sdk)
	repo.policy.maxPages = 2
	return repo
}

func DiagnosticPageBudgetExceeded(err error) bool { return errors.Is(err, errPages) }

func DiagnosticDecodeItem(raw json.RawMessage) (client.CRMClient, error) { return decodeItem(raw) }

func DiagnosticSearchTransport(next http.RoundTripper) http.RoundTripper {
	return searchStatsTransport{base: next}
}
