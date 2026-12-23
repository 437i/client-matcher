package bitrix24

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	b24 "github.com/bitrix24/b24gosdk"
)

var _ ports.CRMStrictVerifier = (*Repo)(nil)

type strictVerifyFailure struct {
	reason   ports.StrictVerificationReason
	category string
	cause    error
}

func (e *strictVerifyFailure) Error() string {
	return "bitrix24 strict verification: " + string(e.reason)
}

func (e *strictVerifyFailure) Unwrap() error { return e.cause }

func (r *Repo) VerifyStrict(ctx context.Context, req ports.CRMStrictVerificationRequest) (result ports.CRMStrictVerificationResult, err error) {
	started := time.Now()
	result.RuleVersion = matcher.StrictRuleVersion
	purpose := normalizeVerificationPurpose(req.Purpose)
	stats := &searchHTTPStats{}
	errorCategory := "none"
	defer func() {
		attempts, failures := stats.snapshot()
		result.HTTPAttempts = attempts
		result.HTTPFailures = failures
		slog.InfoContext(ctx, "bitrix24: strict verification measurement",
			"purpose", purpose,
			"coverage", string(result.Coverage),
			"reason", string(result.Reason),
			"classification_reason", string(result.Summary.Reason),
			"pages_read", result.PagesRead,
			"records_examined", result.RecordsExamined,
			"unique_records", result.UniqueRecords,
			"duplicate_rows", result.DuplicateRows,
			"eligible_count", result.Summary.EligibleCount,
			"competing_ambiguous_count", result.Summary.CompetingCount,
			"duration_ms", time.Since(started).Milliseconds(),
			"http_attempts", attempts,
			"http_failures", failures,
			"error_category", errorCategory,
		)
	}()

	if ctxErr := ctx.Err(); ctxErr != nil {
		result.Coverage = ports.StrictCoverageUnknown
		errorCategory = verificationContextCategory(ctxErr)
		return result, ctxErr
	}

	predicates := normalizedTitlePredicates(req.TitlePredicates)
	switch req.Mode {
	case ports.StrictVerificationUnverified:
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = ports.StrictReasonDateFilterUnverified
		return result, nil
	case ports.StrictVerificationDayAndFull, ports.StrictVerificationDayAndTitle:
	default:
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = ports.StrictReasonUnsupported
		return result, nil
	}
	if req.Mode == ports.StrictVerificationDayAndTitle && (!req.TitleSupersetProven || len(predicates) == 0) {
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = ports.StrictReasonTitleFilterUnverified
		return result, nil
	}
	if len(predicates) > r.policy.maxConditions {
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = ports.StrictReasonUnsupported
		return result, nil
	}
	if siteReason := matcher.StrictSiteReason(req.Site); siteReason != "" {
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = strictVerificationSiteReason(siteReason)
		result.Summary = matcher.StrictSummary{Reason: siteReason}
		return result, nil
	}
	startDay, nextDay, ok := strictVerificationDayRange(req.Site.Birthday)
	if !ok {
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = ports.StrictReasonSiteBirthdayInvalid
		result.Summary = matcher.StrictSummary{Reason: matcher.ReasonSiteBirthdayInvalid}
		return result, nil
	}

	verifyCtx, cancel := context.WithTimeout(ctx, r.policy.verificationTimeout)
	defer cancel()
	verifyCtx = context.WithValue(verifyCtx, searchHTTPStatsKey{}, stats)

	remaining := r.policy.verificationMaxPages
	records := make(map[string]client.CRMClient)

	dayParams := strictVerificationParams(map[string]any{
		">=" + birthdayField: startDay,
		"<" + birthdayField:  nextDay,
	})
	runErr := r.collectStrictBranch(verifyCtx, ctx, &result, records, &remaining, dayParams)
	if runErr == nil && remaining <= 0 {
		runErr = &strictVerifyFailure{reason: ports.StrictReasonPageBudgetExhausted, category: "none"}
	}
	if runErr == nil {
		var branchB map[string]any
		switch req.Mode {
		case ports.StrictVerificationDayAndFull:
			branchB = strictVerificationParams(nil)
		case ports.StrictVerificationDayAndTitle:
			branchB = strictVerificationParams(strictTitleFilter(predicates))
		}
		runErr = r.collectStrictBranch(verifyCtx, ctx, &result, records, &remaining, branchB)
	}

	if runErr != nil {
		if incomingErr := ctx.Err(); incomingErr != nil {
			result.Coverage = ports.StrictCoverageUnknown
			result.Reason = ports.StrictReasonNone
			errorCategory = verificationContextCategory(incomingErr)
			return result, incomingErr
		}
		var failure *strictVerifyFailure
		if errors.As(runErr, &failure) {
			result.Coverage = strictReasonCoverage(failure.reason)
			result.Reason = failure.reason
			errorCategory = failure.category
		} else {
			result.Coverage = ports.StrictCoverageIncomplete
			result.Reason = ports.StrictReasonReadFailed
			errorCategory = "other"
		}
		finalizeStrictVerification(&result, req.Site, records)
		return result, nil
	}

	result.Coverage = ports.StrictCoverageComplete
	result.Reason = ports.StrictReasonNone
	finalizeStrictVerification(&result, req.Site, records)
	return result, nil
}

func (r *Repo) collectStrictBranch(
	verifyCtx, incoming context.Context,
	result *ports.CRMStrictVerificationResult,
	records map[string]client.CRMClient,
	remaining *int,
	params map[string]any,
) error {
	pager, err := r.sdk.Core().Pages(itemList, params, b24.WithCallOptions(b24.WithTimeout(r.policy.callTimeout)))
	if err != nil {
		return strictVerificationSDKFailure(incoming, verifyCtx, err)
	}
	var lastID int64
	offset := 0
	for {
		if incomingErr := incoming.Err(); incomingErr != nil {
			return incomingErr
		}
		if verifyCtx.Err() != nil {
			return strictVerifyTimeout(verifyCtx.Err())
		}
		if *remaining <= 0 {
			return &strictVerifyFailure{reason: ports.StrictReasonPageBudgetExhausted, category: "none"}
		}
		if !pager.Next(verifyCtx) {
			if err := pager.Err(); err != nil {
				if incomingErr := incoming.Err(); incomingErr != nil {
					return incomingErr
				}
				if verifyCtx.Err() != nil {
					return strictVerifyTimeout(verifyCtx.Err())
				}
				if errors.Is(err, b24.ErrCursorStalled) {
					return &strictVerifyFailure{reason: ports.StrictReasonPaginationIntegrity, category: "invalid_response", cause: err}
				}
				return strictVerificationSDKFailure(incoming, verifyCtx, err)
			}
			return nil
		}
		rows := pager.Rows()
		pageRecords := make([]client.CRMClient, 0, len(rows))
		for _, raw := range rows {
			if incomingErr := incoming.Err(); incomingErr != nil {
				return incomingErr
			}
			if verifyCtx.Err() != nil {
				return strictVerifyTimeout(verifyCtx.Err())
			}
			record, failure := decodeStrictVerificationItem(raw)
			if failure != nil {
				return failure
			}
			numeric, ok := strictVerificationNumericID(record.ID)
			if !ok {
				return &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "invalid_response"}
			}
			if numeric <= lastID {
				return &strictVerifyFailure{reason: ports.StrictReasonPaginationIntegrity, category: "invalid_response"}
			}
			lastID = numeric
			pageRecords = append(pageRecords, record)
		}
		*remaining = *remaining - 1
		result.PagesRead++
		result.RecordsExamined += len(pageRecords)
		for _, record := range pageRecords {
			if existing, exists := records[record.ID]; exists {
				if !sameStrictVerificationRecord(existing, record) {
					// Изменение карточки между ветвями даёт pagination_integrity.
					return &strictVerifyFailure{reason: ports.StrictReasonPaginationIntegrity, category: "invalid_response"}
				}
				result.DuplicateRows++
				continue
			}
			records[record.ID] = record
			result.UniqueRecords++
		}
		if incomingErr := incoming.Err(); incomingErr != nil {
			return incomingErr
		}
		if verifyCtx.Err() != nil {
			return strictVerifyTimeout(verifyCtx.Err())
		}
		next := pager.Page().Next
		if next == nil {
			return nil
		}
		if *remaining <= 0 {
			return &strictVerifyFailure{reason: ports.StrictReasonPageBudgetExhausted, category: "none"}
		}
		if *next <= offset {
			return &strictVerifyFailure{reason: ports.StrictReasonPaginationIntegrity, category: "invalid_response"}
		}
		offset = *next
	}
}

func strictVerificationParams(filter map[string]any) map[string]any {
	params := map[string]any{
		"entityTypeId": entityTypeID,
		"select":       []string{"id", titleField, birthdayField},
		"order":        map[string]string{"id": "ASC"},
	}
	if filter != nil {
		params["filter"] = filter
	}
	return params
}

func strictTitleFilter(predicates []string) map[string]any {
	or := map[string]any{"logic": "OR"}
	for i, predicate := range predicates {
		or[strconv.Itoa(i)] = map[string]string{"%" + titleField: predicate}
	}
	return map[string]any{"0": or}
}

func normalizedTitlePredicates(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		trimmed := string(bytes.TrimSpace([]byte(value)))
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}

func strictVerificationDayRange(birthday *client.Date) (string, string, bool) {
	if birthday == nil || !birthday.IsValid() {
		return "", "", false
	}
	current := time.Date(birthday.Year, time.Month(birthday.Month), birthday.Day, 0, 0, 0, 0, time.UTC)
	next := current.AddDate(0, 0, 1)
	if next.Year() > 9999 {
		return "", "", false
	}
	return current.Format(time.DateOnly), next.Format(time.DateOnly), true
}

func strictVerificationSiteReason(reason matcher.StrictReason) ports.StrictVerificationReason {
	switch reason {
	case matcher.ReasonSiteBirthdayMissing:
		return ports.StrictReasonSiteBirthdayMissing
	case matcher.ReasonSiteBirthdayInvalid:
		return ports.StrictReasonSiteBirthdayInvalid
	default:
		return ports.StrictReasonSiteNameUnusable
	}
}

func strictReasonCoverage(reason ports.StrictVerificationReason) ports.StrictVerificationCoverage {
	switch reason {
	case ports.StrictReasonPageBudgetExhausted, ports.StrictReasonReadFailed, ports.StrictReasonTimeout,
		ports.StrictReasonQuota, ports.StrictReasonPaginationIntegrity:
		return ports.StrictCoverageIncomplete
	default:
		return ports.StrictCoverageUnknown
	}
}

func normalizeVerificationPurpose(purpose string) string {
	switch purpose {
	case "worker", "diagnostic":
		return purpose
	default:
		return "unknown"
	}
}

func verificationContextCategory(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	return "other"
}

func strictVerifyTimeout(cause error) error {
	return &strictVerifyFailure{reason: ports.StrictReasonTimeout, category: "timeout", cause: cause}
}

func strictVerificationSDKFailure(incoming, verifyCtx context.Context, err error) error {
	if incomingErr := incoming.Err(); incomingErr != nil {
		return incomingErr
	}
	if verifyCtx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return strictVerifyTimeout(err)
	}
	if errors.Is(err, errInvalidPagination) || errors.Is(err, errCursor) || errors.Is(err, b24.ErrCursorStalled) ||
		errors.Is(err, b24.ErrNoRows) {
		return &strictVerifyFailure{reason: ports.StrictReasonPaginationIntegrity, category: "invalid_response", cause: err}
	}
	var api *b24.APIError
	var network net.Error
	var request *url.Error
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	var status int
	var code b24.ErrorCode
	if errors.As(err, &api) {
		status = api.HTTPStatus
		code, _ = b24.CodeOf(api)
	}
	switch {
	case status == 429 || slices.Contains([]b24.ErrorCode{"QUERY_LIMIT_EXCEEDED", "OPERATION_TIME_LIMIT", "OVERLOAD_LIMIT"}, code):
		return &strictVerifyFailure{reason: ports.StrictReasonQuota, category: "quota", cause: err}
	case status == 402 || slices.Contains([]b24.ErrorCode{"PAYMENT_REQUIRED"}, code):
		return &strictVerifyFailure{reason: ports.StrictReasonAccessDenied, category: "auth", cause: err}
	case status == 401 || status == 403 || slices.Contains([]b24.ErrorCode{
		"INVALID_CREDENTIALS", "NO_AUTH_FOUND", "EXPIRED_TOKEN", "INVALID_TOKEN", "INVALID_GRANT",
		"ACCESS_DENIED", "INSUFFICIENT_SCOPE", b24.CodeV3AccessDenied,
	}, code):
		return &strictVerifyFailure{reason: ports.StrictReasonAccessDenied, category: "auth", cause: err}
	case status == 404 || code == "NOT_FOUND" || code == b24.CodeV3EntityNotFound:
		return &strictVerifyFailure{reason: ports.StrictReasonEntityNotFound, category: "not_found", cause: err}
	case status >= 500:
		return &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "server", cause: err}
	case errors.As(err, &network) && network.Timeout():
		return &strictVerifyFailure{reason: ports.StrictReasonTimeout, category: "timeout", cause: err}
	case errors.Is(err, errSearchTransport) || errors.As(err, &request) || errors.As(err, &network) || errors.Is(err, io.ErrUnexpectedEOF):
		return &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "transport", cause: err}
	case errors.Is(err, ports.ErrCRMSourceInvalidResponse), errors.Is(err, client.ErrInvalidSourceData),
		errors.As(err, &syntax), errors.As(err, &shape):
		return &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "invalid_response", cause: err}
	default:
		return &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "other", cause: err}
	}
}

func decodeStrictVerificationItem(raw json.RawMessage) (client.CRMClient, *strictVerifyFailure) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return client.CRMClient{}, &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "invalid_response", cause: err}
	}
	rawID, hasID := fields["id"]
	rawTitle, hasTitle := fields[titleField]
	rawBirthday, hasBirthday := fields[birthdayField]
	if !hasID || !hasTitle || !hasBirthday {
		return client.CRMClient{}, &strictVerifyFailure{reason: ports.StrictReasonFieldNotVisible, category: "invalid_response"}
	}
	var id b24.ID
	if err := json.Unmarshal(rawID, &id); err != nil || id <= 0 {
		return client.CRMClient{}, &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "invalid_response", cause: err}
	}
	title := ""
	if trimmed := bytes.TrimSpace(rawTitle); !bytes.Equal(trimmed, []byte("null")) {
		if err := json.Unmarshal(rawTitle, &title); err != nil {
			return client.CRMClient{}, &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "invalid_response", cause: err}
		}
	}
	record := client.CRMClient{ID: id.String(), SourceFullName: title}
	record.Birthday = decodeStrictVerificationBirthday(rawBirthday)
	return record, nil
}

func decodeStrictVerificationBirthday(raw json.RawMessage) *client.Date {
	if trimmed := bytes.TrimSpace(raw); bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return &client.Date{}
	}
	if value == "" {
		return nil
	}
	if date, ok := parseStrictVerificationBirthday(value); ok {
		return &date
	}
	return &client.Date{}
}

func parseStrictVerificationBirthday(value string) (client.Date, bool) {
	rawDate := value
	if len(rawDate) != len(time.DateOnly) {
		if _, err := time.Parse(time.RFC3339, rawDate); err != nil || !validTimestampOffset(rawDate) {
			return client.Date{}, false
		}
		rawDate = rawDate[:len(time.DateOnly)]
	}
	date, err := client.ParseDate(rawDate)
	if err != nil {
		return client.Date{}, false
	}
	return date, true
}

func strictVerificationNumericID(id string) (int64, bool) {
	numeric, err := strconv.ParseInt(id, 10, 64)
	if err != nil || numeric <= 0 || strconv.FormatInt(numeric, 10) != id {
		return 0, false
	}
	return numeric, true
}

func sameStrictVerificationRecord(a, b client.CRMClient) bool {
	if a.SourceFullName != b.SourceFullName {
		return false
	}
	if a.Birthday == nil || b.Birthday == nil {
		return a.Birthday == nil && b.Birthday == nil
	}
	return *a.Birthday == *b.Birthday
}

func finalizeStrictVerification(result *ports.CRMStrictVerificationResult, site client.SiteClient, records map[string]client.CRMClient) {
	cards := make([]client.CRMClient, 0, len(records))
	for _, record := range records {
		cards = append(cards, record)
	}
	evaluation := matcher.EvaluateStrictVerification(site, cards)
	result.Summary = evaluation.Summary
	result.EligibleIDs = evaluation.EligibleIDs
	if result.Coverage == ports.StrictCoverageComplete && len(evaluation.EligibleIDs) == 1 {
		result.UniqueCRMID = evaluation.EligibleIDs[0]
	} else {
		result.UniqueCRMID = ""
	}
}
