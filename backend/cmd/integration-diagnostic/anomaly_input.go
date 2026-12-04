//go:build integrationdiagnostic

package main

import (
	"flag"
	"strings"
	"time"
	"unicode"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

const anomalyScope = "bitrix-anomalies"
const bitrixLoopbackURL = "http://127.0.0.1:8081/"

type anomalyInput struct {
	Version          int          `json:"version"`
	IngressConfirmed bool         `json:"bitrix_ingress_logging_confirmed"`
	Rows             []anomalyRow `json:"rows"`
}

type anomalyRow struct {
	Number   int              `json:"row"`
	Category string           `json:"category"`
	Title    *string          `json:"site_title"`
	Date     *string          `json:"site_date"`
	Variants []anomalyVariant `json:"variants"`
}

type anomalyVariant struct {
	ID       int    `json:"id"`
	Category string `json:"category"`
	Query    string `json:"query"`
}

func decodeAnomalyInput(data []byte) (anomalyInput, error) {
	var input anomalyInput
	if len(data) > maxInput || !decodeStrictInputWithNullStrings(data, &input, true) || input.Version != 1 || len(input.Rows) < 1 || len(input.Rows) > 8 {
		return anomalyInput{}, errInput
	}
	rows := [9]bool{}
	for _, row := range input.Rows {
		if row.Number < 1 || row.Number > 8 || rows[row.Number] || row.Title == nil || len(*row.Title) > 512 ||
			!oneOf(row.Category, "missing_title", "single_word", "multi_word", "other") || len(row.Variants) < 1 || len(row.Variants) > 8 {
			return anomalyInput{}, errInput
		}
		rows[row.Number] = true
		if row.Date != nil {
			date, err := client.ParseDate(*row.Date)
			if err != nil || date.String() != *row.Date {
				return anomalyInput{}, errInput
			}
		}
		ids := [9]bool{}
		for _, v := range row.Variants {
			if v.ID < 1 || v.ID > 8 || ids[v.ID] || !oneOf(v.Category, "exact", "fragment", "alternative", "other") ||
				len(v.Query) > 512 || strings.TrimSpace(v.Query) == "" || strings.ContainsAny(v.Query, "%_*?\\") || strings.ContainsFunc(v.Query, unicode.IsControl) {
				return anomalyInput{}, errInput
			}
			ids[v.ID] = true
		}
	}
	return input, nil
}

type anomalyBudget struct {
	attempts, pages, gets int
	deadline, interval    time.Duration
}

func (b *anomalyBudget) flags(fs *flag.FlagSet) {
	fs.IntVar(&b.attempts, "max-http-attempts", 100, "")
	fs.IntVar(&b.pages, "max-pages-per-variant", 8, "")
	fs.IntVar(&b.gets, "max-gets", 40, "")
	fs.DurationVar(&b.deadline, "deadline", 45*time.Second, "")
	fs.DurationVar(&b.interval, "min-request-interval", 100*time.Millisecond, "")
}

func (b anomalyBudget) valid() bool {
	return b.attempts > 0 && b.attempts <= 1000 && b.pages >= 4 && b.pages <= 100 &&
		b.gets > 0 && b.gets <= 1000 && b.deadline > 0 && b.deadline <= 10*time.Minute &&
		b.interval > 0 && b.interval <= b.deadline
}
