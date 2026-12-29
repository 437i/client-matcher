//go:build integrationdiagnostic

package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/437i/client-matcher/backend/internal/platform/config"
)

type group struct {
	Checks       map[string]string `json:"checks"`
	Observations map[string]any    `json:"observations,omitempty"`
}

func newGroup() *group { return &group{Checks: map[string]string{}, Observations: map[string]any{}} }

type report struct {
	Scope            string                  `json:"scope"`
	Overall          string                  `json:"overall_status"`
	Error            string                  `json:"error,omitempty"`
	Parameter        string                  `json:"parameter,omitempty"`
	ConfigError      string                  `json:"config_error,omitempty"`
	Bitrix           *group                  `json:"bitrix,omitempty"`
	Site             *group                  `json:"site,omitempty"`
	OD               *group                  `json:"od,omitempty"`
	Rows             []anomalyRowReport      `json:"rows,omitempty"`
	StrictDiagnostic *strictDiagnosticReport `json:"strict_diagnostic,omitempty"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := runDiagnostic(ctx, os.Args[1:], nil, os.Stdout)
	stop()
	os.Exit(code)
}

func runDiagnostic(ctx context.Context, args []string, transport http.RoundTripper, output io.Writer) int {
	r, code := executeWithBitrixTransport(ctx, args, transport)
	if json.NewEncoder(output).Encode(r) != nil {
		return 1
	}
	return code
}

func execute(ctx context.Context, args []string) (r report, code int) {
	return executeWithBitrixTransport(ctx, args, nil)
}

func executeWithBitrixTransport(ctx context.Context, args []string, transport http.RoundTripper) (r report, code int) {
	scope := "all"
	defer func() {
		if recover() != nil {
			r, code = report{Scope: scope, Overall: "FAIL", Error: "INTERNAL_ERROR"}, 1
		}
	}()
	fs := flag.NewFlagSet("integration-diagnostic", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	only := fs.String("only", "all", "")
	path := fs.String("input", "", "")
	var budget anomalyBudget
	budget.flags(fs)
	if fs.Parse(args) != nil || fs.NArg() != 0 || !oneOf(*only, "all", "bitrix", "site", "od", anomalyScope, strictDiagnosticScope) {
		return report{Scope: scope, Overall: "BLOCKED", Error: "INVALID_ARGUMENTS"}, 2
	}
	scope = *only
	r.Scope = scope
	if scope == anomalyScope {
		return executeAnomalies(ctx, *path, budget, transport)
	}
	invalidScopeFlag := false
	fs.Visit(func(f *flag.Flag) {
		if !oneOf(f.Name, "only", "input") {
			invalidScopeFlag = true
		}
	})
	if invalidScopeFlag {
		return report{Scope: scope, Overall: "BLOCKED", Error: "INVALID_ARGUMENTS"}, 2
	}
	cfg, err := config.Load()
	if err != nil {
		r.Overall, r.Error = "BLOCKED", "INVALID_CONFIGURATION"
		r.ConfigError = err.Error()
		for _, key := range []string{"WEBHOOK_URL", "SITE_HOST", "SITE_PORT", "SITE_NAME", "SITE_USER", "SITE_PASSWORD", "OD_HOST", "OD_PORT", "OD_NAME", "OD_USER", "OD_PASSWORD"} {
			if os.Getenv(key) == "" {
				r.Parameter = key
				break
			}
		}
		return r, 2
	}
	switch {
	case cfg.DBTransport != config.TransportProduction:
		r.Parameter = "DB_TRANSPORT"
	case cfg.CRMSource != config.CRMBitrix24:
		r.Parameter = "CRM_SOURCE"
	case cfg.SiteSource != config.SitePostgres:
		r.Parameter = "SITE_SOURCE"
	case cfg.Bitrix24WebhookURL != bitrixLoopbackURL:
		r.Parameter = "WEBHOOK_URL"
	case cfg.SiteDB.Host != "127.0.0.1":
		r.Parameter = "SITE_HOST"
	case cfg.SiteDB.Port != "6432":
		r.Parameter = "SITE_PORT"
	case cfg.DB.Host != "127.0.0.1":
		r.Parameter = "OD_HOST"
	case cfg.DB.Port != "15433":
		r.Parameter = "OD_PORT"
	}
	if r.Parameter != "" {
		r.Overall, r.Error = "BLOCKED", "INVALID_CONFIGURATION"
		return r, 2
	}
	if scope == strictDiagnosticScope {
		return executeStrictDiagnostic(ctx, *path, cfg, transport)
	}
	var input diagnosticInput
	if *path != "" {
		input, err = readInput(*path)
		if err != nil {
			r.Overall, r.Error = "BLOCKED", "INVALID_INPUT"
			return r, 2
		}
	}
	if oneOf(scope, "all", "bitrix") {
		r.Bitrix = checkBitrix(ctx, cfg.Bitrix24WebhookURL, input, transport)
	}
	if oneOf(scope, "all", "site") {
		r.Site = checkDatabase(ctx, cfg.SiteDB, input, false)
	}
	if oneOf(scope, "all", "od") {
		r.OD = checkDatabase(ctx, cfg.DB, input, true)
	}
	r.Overall, code = outcome(r.Bitrix, r.Site, r.OD)
	return r, code
}

func outcome(groups ...*group) (string, int) {
	var fail, blocked, warned, skipped bool
	for _, g := range groups {
		if g == nil {
			continue
		}
		for _, status := range g.Checks {
			switch status {
			case "PENDING_DBA", "SKIP_INGRESS_LOGGING_NOT_CONFIRMED", siteLoggingNotConfirmed, "INVALID_CONFIGURATION", "SITE_NOT_FOUND":
				blocked = true
			case noControl, "SKIP_NO_NEXT", "SKIP_BITRIX_QUOTA", "SKIP_FIELDS_FAILED",
				"SKIP_ANCHOR_NOT_CONFIRMED", "SKIP_CONTROL_BIRTHDAY_NOT_CONFIRMED", "SKIP_EMPTY_DATE_UNSUPPORTED",
				"SKIP_CONTROL_NOT_IN_FIRST_PAGE", "SKIP_TOO_BROAD", "SKIP_SCHEMA_OR_PRIVILEGES":
				skipped = true
			case "WARN_EXCESS_PRIVILEGES":
				warned = true
			case "OBSERVED_CONTROL_PRESENT", "OBSERVED_CONTROL_ABSENT", "OBSERVED_FORM_REJECTED",
				"PASS", "EXPECTED_ABSENT", "EXISTING_SCHEMA", "PREREQUISITES_PASS", "DIRECT_ROUTE_CONFIRMED", "SESSION_MODE_CONFIRMED", "NEXT_VALID":
			default:
				fail = true
			}
		}
	}
	if fail {
		return "FAIL", 1
	}
	if blocked {
		return "BLOCKED", 2
	}
	if warned && skipped {
		return "PASS_WITH_WARNINGS_AND_SKIPS", 0
	}
	if warned {
		return "PASS_WITH_WARNINGS", 0
	}
	if skipped {
		return "PASS_WITH_SKIPS", 0
	}
	return "PASS", 0
}
