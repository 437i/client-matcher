package matcher

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

// StrictVerificationEvaluation — результат локальной классификации карточек,
// прочитанных строгой проверкой CRM.
type StrictVerificationEvaluation struct {
	Summary     StrictSummary
	EligibleIDs []string
}

// EvaluateStrictVerification классифицирует все карточки объединения и
// возвращает сводку вместе с ID подходящих кандидатов.
func EvaluateStrictVerification(site client.SiteClient, cards []client.CRMClient) StrictVerificationEvaluation {
	evaluation := StrictVerificationEvaluation{Summary: SummarizeCandidates(site, cards)}
	seen := make(map[string]struct{})
	for _, card := range cards {
		if ClassifyCandidate(site, card).Class != StrictEligible {
			continue
		}
		if _, exists := seen[card.ID]; exists {
			continue
		}
		seen[card.ID] = struct{}{}
		evaluation.EligibleIDs = append(evaluation.EligibleIDs, card.ID)
	}
	slices.SortFunc(evaluation.EligibleIDs, compareNumericCRMID)
	return evaluation
}

// StrictSiteReason сообщает причину непригодности SITE для строгой проверки.
// Пустая строка означает, что запись пригодна.
func StrictSiteReason(site client.SiteClient) StrictReason {
	if _, reason, ok := validateStrictSite(site); !ok {
		return reason
	}
	return ""
}

func compareNumericCRMID(a, b string) int {
	ai, aerr := strconv.ParseInt(a, 10, 64)
	bi, berr := strconv.ParseInt(b, 10, 64)
	switch {
	case aerr == nil && berr == nil:
		return cmp.Compare(ai, bi)
	case aerr == nil:
		return -1
	case berr == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}
