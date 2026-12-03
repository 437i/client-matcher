//go:build integrationdiagnostic

package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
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
	Scope     string `json:"scope"`
	Overall   string `json:"overall_status"`
	Error     string `json:"error,omitempty"`
	Parameter string `json:"parameter,omitempty"`
	Bitrix    *group `json:"bitrix,omitempty"`
	Site      *group `json:"site,omitempty"`
	OD        *group `json:"od,omitempty"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	r, code := execute(ctx, os.Args[1:])
	stop()
	if json.NewEncoder(os.Stdout).Encode(r) != nil {
		code = 1
	}
	os.Exit(code)
}

func execute(ctx context.Context, args []string) (r report, code int) {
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
	if fs.Parse(args) != nil || fs.NArg() != 0 || !oneOf(*only, "all", "bitrix", "site", "od") {
		return report{Scope: scope, Overall: "BLOCKED", Error: "INVALID_ARGUMENTS"}, 2
	}
	scope = *only
	r.Scope = scope
	cfg, err := config.Load()
	if err != nil {
		r.Overall, r.Error = "BLOCKED", "INVALID_CONFIGURATION"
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
	case cfg.Bitrix24WebhookURL != "http://127.0.0.1:8081/":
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
	var input diagnosticInput
	if *path != "" {
		input, err = readInput(*path)
		if err != nil {
			r.Overall, r.Error = "BLOCKED", "INVALID_INPUT"
			return r, 2
		}
	}
	if oneOf(scope, "all", "bitrix") {
		r.Bitrix = checkBitrix(ctx, cfg.Bitrix24WebhookURL, input, nil)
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
				"SKIP_CONTROL_NOT_IN_FIRST_PAGE", "SKIP_TOO_BROAD", "SKIP_SCHEMA_OR_PRIVILEGES":
				skipped = true
			case "WARN_EXCESS_PRIVILEGES":
				warned = true
			case "PASS", "EXPECTED_ABSENT", "EXISTING_SCHEMA", "PREREQUISITES_PASS", "DIRECT_ROUTE_CONFIRMED", "SESSION_MODE_CONFIRMED", "NEXT_VALID":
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
