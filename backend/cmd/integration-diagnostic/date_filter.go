//go:build integrationdiagnostic

package main

import (
	"context"
	"slices"
	"time"

	b24 "github.com/bitrix24/b24gosdk"
)

var dateFilterChecks = [...]string{"date_filter_day_range", "date_filter_other_day", "date_filter_eq", "date_filter_invalid", "date_filter_empty"}

func (b bitrixInput) dateFilterAnchor() condition {
	fragments := [...]string{b.Fragments.Title, b.Fragments.LastName, b.Fragments.FirstName, b.Fragments.Patronymic}
	for i, field := range crmFields[1:5] {
		if field.name == b.DateFilterField {
			return condition{field.key, fragments[i]}
		}
	}
	return condition{}
}

func (g *group) skipDateFilter(status string) {
	for _, check := range dateFilterChecks {
		g.Checks[check] = status
	}
}

func checkDateFilter(ctx context.Context, sdk *b24.Client, o *observer, g *group, b bitrixInput, control int64) {
	date, _ := time.Parse(time.DateOnly, b.Birthday)
	midnight := func(days int) string { return date.AddDate(0, 0, days).Format(time.DateOnly) + "T00:00:00+03:00" }
	field := crmFields[5].key
	conditions := [...]map[string]string{
		{">=" + field: midnight(0), "<" + field: midnight(1)},
		{">=" + field: midnight(1), "<" + field: midnight(2)},
		{"=" + field: b.Birthday},
		{"=" + field: "2000-02-30"},
	}
	observations := make(map[string]map[string]any)
	g.Observations["date_filter"] = observations
	g.skipDateFilter("SKIP_BITRIX_QUOTA")
	g.Checks["date_filter_empty"] = "SKIP_EMPTY_DATE_UNSUPPORTED"
	for i, terms := range conditions {
		if o.quota {
			break
		}
		check := dateFilterChecks[i]
		params := listParams([]condition{b.dateFilterAnchor()})
		filter := params["filter"].(map[string]any)
		for key, value := range terms {
			filter[key] = value
		}
		page, status := probeList(ctx, sdk, o, params, control, nil)
		if status != "PASS" {
			verdict, reason := dateFilterFailure(o, status, i >= 2)
			g.Checks[check] = verdict
			observations[check] = map[string]any{"response_shape": "unverified", "reason": reason}
			continue
		}
		present := slices.Contains(page.IDs, control)
		observations[check] = map[string]any{"response_shape": "valid", "first_page_rows": len(page.IDs), "control_present": present}
		switch {
		case i == 0 && !present:
			g.Checks[check] = "FAIL_CONTROL_NOT_FOUND"
		case i == 1 && present:
			g.Checks[check] = "FAIL_CONTROL_PRESENT"
		case i < 2:
			g.Checks[check] = "PASS"
		case present:
			g.Checks[check] = "OBSERVED_CONTROL_PRESENT"
		default:
			g.Checks[check] = "OBSERVED_CONTROL_ABSENT"
		}
	}
}

func dateFilterFailure(o *observer, status string, observational bool) (string, string) {
	switch {
	case o.quota || o.httpStatus == 429 || o.httpStatus == 402 || oneOf(status, "QUERY_LIMIT_EXCEEDED", "OPERATION_TIME_LIMIT"):
		o.quota = true
		return "UNKNOWN", "QUOTA"
	case o.httpStatus >= 500:
		return "UNKNOWN", "SERVER"
	case o.httpStatus == 408 || status == "TIMEOUT":
		return "UNKNOWN", "TIMEOUT"
	case status == "TRANSPORT_ERROR":
		return "UNKNOWN", "TRANSPORT_ERROR"
	case status == "CANCELED":
		return "UNKNOWN", "CANCELED"
	case o.httpStatus == 401 || o.httpStatus == 403 || oneOf(status, "ACCESS_DENIED", "INSUFFICIENT_SCOPE", "NO_AUTH_FOUND", "INVALID_CREDENTIALS"):
		return "UNKNOWN", "AUTH"
	case o.httpStatus == 404 || status == "NOT_FOUND":
		return "UNKNOWN", "NOT_FOUND"
	case oneOf(status, "INVALID_ARG_VALUE") || len(o.responses) == 1 && o.responses[0].filterRejected:
		if observational {
			return "OBSERVED_FORM_REJECTED", "FORM_REJECTED"
		}
		return "FAIL_FILTER_FORM", "FILTER_REJECTED"
	case observational && o.httpStatus >= 400 && o.httpStatus < 500:
		return "OBSERVED_FORM_REJECTED", "FORM_REJECTED"
	default:
		return "UNKNOWN", "RESPONSE_UNVERIFIED"
	}
}
