//go:build integrationdiagnostic

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/platform/config"
	"github.com/437i/client-matcher/backend/internal/platform/db"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestExpectedDatabaseIdentity(t *testing.T) {
	in, err := decodeInput([]byte(`{"site":{"expected_backend_database":"podari","expected_backend_user":"podari"}}`))
	if err != nil {
		t.Fatal(err)
	}
	site := config.DBConfig{Name: "site", User: "ext_gress"}
	od := config.DBConfig{Name: "od", User: "od_role"}
	for _, tc := range []struct {
		name           string
		cfg            config.DBConfig
		input          diagnosticInput
		od             bool
		database, user string
	}{
		{"site without override", site, diagnosticInput{}, false, "site", "ext_gress"},
		{"site with override", site, in, false, "podari", "podari"},
		{"od with site override", od, in, true, "od", "od_role"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, user := expectedDatabaseIdentity(tc.cfg, tc.input, tc.od)
			if database != tc.database || user != tc.user {
				t.Fatal("unexpected expected identity")
			}
		})
	}
}

func TestSiteEffectivePrivileges(t *testing.T) {
	const warn = "WARN_EXCESS_PRIVILEGES"
	for _, tc := range []struct {
		create, tableSelect, otherSelect, tableWrite, columnWrite bool
		createStatus, selectStatus, writeStatus                   string
	}{
		{false, false, false, false, false, "PASS", "PASS", "PASS"},
		{true, false, false, false, false, warn, "PASS", "PASS"},
		{false, true, false, false, false, "PASS", warn, "PASS"},
		{false, false, true, false, false, "PASS", warn, "PASS"},
		{false, false, false, true, false, "PASS", "PASS", warn},
		{false, false, false, false, true, "PASS", "PASS", warn},
	} {
		g := newGroup()
		sitePrivileges{exists: true, usage: true, types: true, requiredSelect: true, create: tc.create, tableSelect: tc.tableSelect, extraSelect: tc.otherSelect, tableWrite: tc.tableWrite, columnWrite: tc.columnWrite}.report(g)
		if g.Checks["schema_create_denied"] != tc.createStatus || g.Checks["extra_select_denied"] != tc.selectStatus || g.Checks["write_privileges_denied"] != tc.writeStatus {
			t.Fatalf("wrong privilege verdict: %v", g.Checks)
		}
	}
}

func TestOutcomeWithSiteWarnings(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		additional []string
		code       int
	}{
		{"warning", "PASS_WITH_WARNINGS", nil, 0},
		{"warning and skip", "PASS_WITH_WARNINGS_AND_SKIPS", []string{noControl}, 0},
		{"unattested PgBouncer", "BLOCKED", []string{siteAttestation(siteConfirmation{}, true)}, 2},
		{"site not found", "BLOCKED", []string{"SITE_NOT_FOUND"}, 2},
		{"invalid configuration", "BLOCKED", []string{"INVALID_CONFIGURATION"}, 2},
		{"technical failure", "FAIL", []string{"FAIL_PRIVILEGES", "PENDING_DBA", noControl}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGroup()
			sitePrivileges{exists: true, usage: true, types: true, requiredSelect: true, create: true}.report(g)
			other := newGroup()
			for i, status := range tc.additional {
				other.Checks[fmt.Sprint(i)] = status
			}
			if got, code := outcome(g, other); got != tc.want || code != tc.code {
				t.Fatalf("outcome = %s, %d, want %s, %d", got, code, tc.want, tc.code)
			}
		})
	}
}

func TestOutcomeKnownAndUnknownStatuses(t *testing.T) {
	const warning = "WARN_EXCESS_PRIVILEGES"
	const unknownWarning = "WARN_EXCESS_PRIVILEGES_TYPO"
	const unknownSkip = "SKIP_UNKNOWN_STATUS"
	for _, tc := range []struct {
		name     string
		statuses []string
		want     string
		code     int
	}{
		{"known warning", []string{warning}, "PASS_WITH_WARNINGS", 0},
		{"no control", []string{"SKIP_NO_CONTROL"}, "PASS_WITH_SKIPS", 0},
		{"no next page", []string{"SKIP_NO_NEXT"}, "PASS_WITH_SKIPS", 0},
		{"Bitrix quota", []string{"SKIP_BITRIX_QUOTA"}, "PASS_WITH_SKIPS", 0},
		{"fields failed", []string{"SKIP_FIELDS_FAILED"}, "PASS_WITH_SKIPS", 0},
		{"control not on first page", []string{"SKIP_CONTROL_NOT_IN_FIRST_PAGE"}, "PASS_WITH_SKIPS", 0},
		{"search too broad", []string{"SKIP_TOO_BROAD"}, "PASS_WITH_SKIPS", 0},
		{"schema or privileges", []string{"SKIP_SCHEMA_OR_PRIVILEGES"}, "PASS_WITH_SKIPS", 0},
		{"ingress logging unconfirmed", []string{"SKIP_INGRESS_LOGGING_NOT_CONFIRMED"}, "BLOCKED", 2},
		{"SITE logging unconfirmed", []string{"SKIP_SITE_DB_LOGGING_NOT_CONFIRMED"}, "BLOCKED", 2},
		{"unknown warning", []string{unknownWarning}, "FAIL", 1},
		{"unknown skip", []string{unknownSkip}, "FAIL", 1},
		{"unknown warning with known warning and skip", []string{unknownWarning, warning, noControl}, "FAIL", 1},
		{"unknown skip with known warning and skip", []string{unknownSkip, warning, noControl}, "FAIL", 1},
		{"unknown status outranks blocked", []string{unknownSkip, siteLoggingNotConfirmed}, "FAIL", 1},
		{"blocked outranks warning and skip", []string{siteLoggingNotConfirmed, warning, noControl}, "BLOCKED", 2},
		{"failure outranks blocked, warning and skip", []string{"FAIL_PRIVILEGES", siteLoggingNotConfirmed, warning, noControl}, "FAIL", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGroup()
			for i, status := range tc.statuses {
				g.Checks[fmt.Sprint(i)] = status
			}
			if got, code := outcome(g); got != tc.want || code != tc.code {
				t.Fatalf("outcome = %s, %d, want %s, %d", got, code, tc.want, tc.code)
			}
		})
	}
}

func TestDiagnosticSQLIsReadOnly(t *testing.T) {
	read := regexp.MustCompile(`^(?:SELECT|WITH)\b`)
	literal := regexp.MustCompile(`'(?:[^']|'')*'`)
	mutation := regexp.MustCompile(`(?i)\b(?:insert|update|delete|merge|truncate|create|alter|drop|grant|revoke|lock|do|copy|call|set|into|nextval|setval|pg_(?:try_)?advisory_\w+)\b|;`)
	for name, query := range map[string]string{
		"identity": databaseIdentitySQL, "site": siteCatalogSQL, "od_schema": odSchemaSQL,
		"od_objects": odObjectsSQL, "od_prerequisites": odPrerequisitesSQL, "session": sessionSQL,
	} {
		if !read.MatchString(query) || mutation.MatchString(literal.ReplaceAllString(query, "''")) {
			t.Errorf("%s query is not read-only", name)
		}
	}
}

func TestSiteDBLoggingInput(t *testing.T) {
	for _, tc := range []struct {
		input                          string
		confirmed, riskAccepted, valid bool
	}{
		{`{}`, false, false, true},
		{`{"admin_confirmations":{}}`, false, false, true},
		{`{"admin_confirmations":{"site_db_logging_confirmed":false}}`, false, false, true},
		{`{"admin_confirmations":{"site_db_logging_confirmed":true}}`, true, false, true},
		{`{"admin_confirmations":{"site_db_logging_confirmed":"true"}}`, false, false, false},
		{`{"admin_confirmations":{"site_db_logging_confirmed":null}}`, false, false, false},
		{`{"admin_confirmations":{"site_db_logging_confirmed":true,"site_db_logging_confirmed":false}}`, false, false, false},
		{`{"admin_confirmations":{"SITE_DB_LOGGING_CONFIRMED":true}}`, false, false, false},
		{`{"admin_confirmations":{"site_db_logging_risk_accepted":false}}`, false, false, true},
		{`{"admin_confirmations":{"site_db_logging_risk_accepted":true}}`, false, true, true},
		{`{"admin_confirmations":{"site_db_logging_risk_accepted":"true"}}`, false, false, false},
		{`{"admin_confirmations":{"site_db_logging_risk_accepted":null}}`, false, false, false},
		{`{"admin_confirmations":{"site_db_logging_risk_accepted":true,"site_db_logging_risk_accepted":false}}`, false, false, false},
		{`{"admin_confirmations":{"SITE_DB_LOGGING_RISK_ACCEPTED":true}}`, false, false, false},
	} {
		in, err := decodeInput([]byte(tc.input))
		if (err == nil) != tc.valid || in.Admin.SiteDBLogging != tc.confirmed || in.Admin.SiteDBLoggingRiskAccepted != tc.riskAccepted {
			t.Errorf("wrong input result for %s", tc.input)
		}
	}
}

func TestSiteControlLoggingGate(t *testing.T) {
	const controlID = "87654321012"
	const privateValue = "synthetic-private-control-value"
	const privateError = "synthetic-private-postgres-error"
	for _, tc := range []struct {
		name, id, lookup, overall      string
		confirmed, riskAccepted, ready bool
		calls, code                    int
		riskUsed                       bool
		lookupErr                      error
	}{
		{"no control with risk accepted", "", noControl, "PASS_WITH_SKIPS", false, true, true, 0, 0, false, nil},
		{"neither flag", controlID, siteLoggingNotConfirmed, "BLOCKED", false, false, true, 0, 2, false, nil},
		{"neither flag and schema not ready", controlID, siteLoggingNotConfirmed, "BLOCKED", false, false, false, 0, 2, false, nil},
		{"risk accepted", controlID, "PASS", "PASS", false, true, true, 1, 0, true, nil},
		{"risk accepted and schema not ready", controlID, "SKIP_SCHEMA_OR_PRIVILEGES", "PASS_WITH_SKIPS", false, true, false, 0, 0, false, nil},
		{"logging confirmed", controlID, "PASS", "PASS", true, false, true, 1, 0, false, nil},
		{"logging confirmed and schema not ready", controlID, "SKIP_SCHEMA_OR_PRIVILEGES", "PASS_WITH_SKIPS", true, false, false, 0, 0, false, nil},
		{"both flags", controlID, "PASS", "PASS", true, true, true, 1, 0, false, nil},
		{
			name: "risk accepted and PostgreSQL error", id: controlID,
			lookup: "FAIL_PRIVILEGES", overall: "FAIL", riskAccepted: true, ready: true, calls: 1, code: 1,
			riskUsed: true, lookupErr: &pgconn.PgError{Code: "42501", Message: privateError},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var in diagnosticInput
			in.Site.ControlID = tc.id
			in.Admin.SiteDBLogging = tc.confirmed
			in.Admin.SiteDBLoggingRiskAccepted = tc.riskAccepted
			g := newGroup()
			calls := 0
			checkSiteControl(context.Background(), g, in, tc.ready, func(_ context.Context, id int64) (client.SiteClient, error) {
				calls++
				if id != 87654321012 {
					t.Fatal("wrong control ID")
				}
				return client.SiteClient{ID: id, UnstructuredName: privateValue}, tc.lookupErr
			})
			status, code := outcome(g)
			if g.Checks["control_lookup"] != tc.lookup || calls != tc.calls || status != tc.overall || code != tc.code {
				t.Errorf("lookup=%s calls=%d outcome=%s code=%d", g.Checks["control_lookup"], calls, status, code)
			}
			if value, present := g.Observations["site_db_logging_risk_accepted"]; present != tc.riskUsed || (present && value != true) {
				t.Errorf("risk observation = %v, present = %v, want present = %v", value, present, tc.riskUsed)
			}
			raw, err := json.Marshal(report{Site: g, Overall: status})
			if err != nil || strings.Contains(string(raw), controlID) || strings.Contains(string(raw), privateValue) || strings.Contains(string(raw), privateError) {
				t.Fatal("unsafe SITE report")
			}
		})
	}
}

func TestSiteControlNotFoundBlocks(t *testing.T) {
	const controlID = "87654321012"
	const privateValue = "synthetic-private-control-value"
	var in diagnosticInput
	in.Site.ControlID, in.Admin.SiteDBLogging = controlID, true
	g := newGroup()
	checkSiteControl(context.Background(), g, in, true, func(_ context.Context, id int64) (client.SiteClient, error) {
		if id != 87654321012 {
			t.Fatal("wrong control ID")
		}
		return client.SiteClient{ID: id, UnstructuredName: privateValue}, client.ErrSiteNotFound
	})
	if got := g.Checks["control_lookup"]; got != "SITE_NOT_FOUND" {
		t.Errorf("control_lookup = %s", got)
	}
	status, code := outcome(g)
	if status != "BLOCKED" || code != 2 {
		t.Errorf("outcome = %s, %d", status, code)
	}
	raw, err := json.Marshal(report{Site: g, Overall: status})
	if err != nil || strings.Contains(string(raw), controlID) || strings.Contains(string(raw), privateValue) {
		t.Fatal("unsafe SITE report")
	}
	databaseError(g, "privileges", &pgconn.PgError{Code: "42501"})
	if status, code := outcome(g); status != "FAIL" || code != 1 {
		t.Errorf("outcome with technical failure = %s, %d", status, code)
	}
}

func TestODPrerequisites(t *testing.T) {
	for _, tc := range []struct {
		check, want string
		deny        func(*odPrerequisites)
	}{
		{"connect_privilege", "FAIL_SCHEMA_PRIVILEGES", func(p *odPrerequisites) { p.connect = false }},
		{"uuid_function", "FAIL_UUID_FUNCTION", func(p *odPrerequisites) { p.uuid = false }},
		{"migration_builtin_functions", "FAIL_MIGRATION_FUNCTION_PRIVILEGES", func(p *odPrerequisites) { p.builtins = false }},
		{"plpgsql_usage", "FAIL_PLPGSQL_USAGE", func(p *odPrerequisites) { p.plpgsql = false }},
		{"migration_operator_functions", "FAIL_MIGRATION_OPERATOR_PRIVILEGES", func(p *odPrerequisites) { p.operators = false }},
		{"goose_session_locker_functions", "FAIL_GOOSE_LOCK_FUNCTION_PRIVILEGES", func(p *odPrerequisites) { p.locker = false }},
		{"goose_catalog_access", "FAIL_GOOSE_CATALOG_PRIVILEGES", func(p *odPrerequisites) { p.gooseCatalog = false }},
	} {
		t.Run(tc.check, func(t *testing.T) {
			p := odPrerequisites{true, true, true, true, true, true, true}
			g := newGroup()
			p.report(g, true)
			if got := g.Checks["migration_prerequisites"]; got != "PREREQUISITES_PASS" {
				t.Fatalf("all prerequisites met: %s", got)
			}
			p.report(g, false)
			if got := g.Checks["migration_prerequisites"]; got != "FAIL_MIGRATION_PREREQUISITES" {
				t.Fatalf("unstable session: %s", got)
			}
			tc.deny(&p)
			p.report(g, true)
			if _, code := outcome(g); g.Checks[tc.check] != tc.want || g.Checks["migration_prerequisites"] != "FAIL_MIGRATION_PREREQUISITES" || code != 1 {
				t.Fatalf("checks=%v code=%d", g.Checks, code)
			}
		})
	}
}

func TestODStateAndAttestation(t *testing.T) {
	table, view := "r", "v"
	if tableState(nil, nil) != "EXPECTED_ABSENT" || tableState(&table, &table) != "EXISTING_SCHEMA" || tableState(&table, nil) != "PARTIAL_OR_UNEXPECTED_STATE" || tableState(&view, &table) != "PARTIAL_OR_UNEXPECTED_STATE" {
		t.Fatal("wrong initial state")
	}
	for _, tc := range []struct {
		c      odConfirmation
		stable bool
		want   string
	}{
		{odConfirmation{}, true, "PENDING_DBA"},
		{odConfirmation{Route: "pgbouncer", Mode: "transaction"}, true, "PENDING_DBA"},
		{odConfirmation{Route: "pgbouncer", Mode: "statement"}, true, "PENDING_DBA"},
		{odConfirmation{Route: "direct", Confirmed: true}, true, "DIRECT_ROUTE_CONFIRMED"},
		{odConfirmation{Route: "direct", Mode: "not_applicable", Confirmed: true}, true, "DIRECT_ROUTE_CONFIRMED"},
		{odConfirmation{Route: "direct", Mode: "session", Confirmed: true}, true, "PENDING_DBA"},
		{odConfirmation{Route: "pgbouncer", Mode: "session", Confirmed: true}, true, "SESSION_MODE_CONFIRMED"},
		{odConfirmation{Route: "pgbouncer", Mode: "transaction", Confirmed: true}, true, "FAIL_SESSION_COMPATIBILITY"},
		{odConfirmation{Route: "pgbouncer", Mode: "statement", Confirmed: true}, true, "FAIL_SESSION_COMPATIBILITY"},
		{odConfirmation{}, false, "FAIL_SESSION_COMPATIBILITY"},
		{odConfirmation{Route: "pgbouncer", Mode: "session", Confirmed: true}, false, "FAIL_SESSION_COMPATIBILITY"},
		{odConfirmation{Route: "direct", Confirmed: true}, false, "FAIL_SESSION_COMPATIBILITY"},
	} {
		if got := odAttestation(tc.c, tc.stable); got != tc.want {
			t.Errorf("got %s want %s", got, tc.want)
		}
	}
	for _, mode := range []string{"session", "transaction"} {
		s := siteConfirmation{Mode: mode, Version: "1.25.1", Confirmed: true}
		if siteAttestation(s, true) != "PASS" || siteAttestation(s, false) != "PENDING_DBA" {
			t.Fatal("wrong SITE attestation")
		}
	}
	g := newGroup()
	g.Checks["route"] = "PENDING_DBA"
	if _, code := outcome(g); code != 2 {
		t.Fatal("DBA review must block success")
	}
}

func TestDatabaseErrorsDoNotExposeValues(t *testing.T) {
	g := newGroup()
	databaseError(g, "test", &pgconn.PgError{Message: "private-password", Detail: "private-row", Code: "42501"})
	raw, _ := json.Marshal(g)
	if strings.Contains(string(raw), "private-") || g.Checks["test"] != "FAIL_PRIVILEGES" {
		t.Fatal("unsafe SQL error report")
	}
}

type diagnosticRowFunc func(...any) error

func (scan diagnosticRowFunc) Scan(dest ...any) error { return scan(dest...) }

func TestODAfterConnectFailure(t *testing.T) {
	ctx := context.Background()
	g := newGroup()
	g.Checks["tcp"] = "PASS"
	if !recordPingFailure(ctx, g, db.ErrODAppsSchemaMismatch, true) {
		t.Fatal("AfterConnect failure did not request schema diagnostics")
	}
	assertStatuses := func() {
		t.Helper()
		for key, want := range map[string]string{
			"tcp": "PASS", "connect": "PASS", "authentication": "PASS", "after_connect": "FAIL_SEARCH_PATH",
		} {
			if g.Checks[key] != want {
				t.Errorf("%s = %s, want %s", key, g.Checks[key], want)
			}
		}
		if status, code := outcome(g); status != "FAIL" || code != 1 {
			t.Errorf("outcome = %s, %d", status, code)
		}
	}
	assertStatuses()
	if !readODSchema(ctx, diagnosticRowFunc(func(dest ...any) error {
		for _, field := range dest {
			*field.(*bool) = true
		}
		return nil
	}), g) || g.Checks["schema_apps"] != "PASS" {
		t.Fatal("schema diagnostics did not report a successful catalog check")
	}
	assertStatuses()
}

func TestRecordPingFailure(t *testing.T) {
	for _, tc := range []struct {
		name         string
		err          error
		afterConnect bool
		connect      string
		auth         string
		after        string
		diagnose     bool
	}{
		{"wrapped schema mismatch", fmt.Errorf("hook: %w", db.ErrODAppsSchemaMismatch), true, "PASS", "PASS", "FAIL_SEARCH_PATH", true},
		{"hook TCP reset", fmt.Errorf("hook: %w", &net.OpError{Op: "write", Net: "tcp", Err: syscall.ECONNRESET}), true, "TRANSPORT_ERROR", "PASS", "", false},
		{"hook connection exception", &pgconn.PgError{Code: "08006"}, true, "TRANSPORT_ERROR", "PASS", "", false},
		{"hook permission error", &pgconn.PgError{Code: "42501"}, true, "FAIL_PRIVILEGES", "PASS", "", false},
		{"ordinary authentication error", &pgconn.PgError{Code: "28P01"}, false, "FAIL_AUTHENTICATION", "", "", false},
		{"same text as sentinel", errors.New("OD requires the apps schema"), true, "TRANSPORT_ERROR", "PASS", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGroup()
			if diagnose := recordPingFailure(context.Background(), g, tc.err, tc.afterConnect); diagnose != tc.diagnose {
				t.Errorf("schema diagnostics requested = %t, want %t", diagnose, tc.diagnose)
			}
			for key, want := range map[string]string{"connect": tc.connect, "authentication": tc.auth, "after_connect": tc.after} {
				if got, present := g.Checks[key]; got != want || present != (want != "") {
					t.Errorf("%s = %q (present: %t), want %q", key, got, present, want)
				}
			}
			if status, code := outcome(g); status != "FAIL" || code != 1 {
				t.Errorf("outcome = %s, %d", status, code)
			}
		})
	}
}

func TestDatabasePingCancellation(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name         string
		ctx          context.Context
		err          error
		afterConnect bool
	}{
		{"ordinary cancellation", context.Background(), context.Canceled, false},
		{"ordinary timeout", context.Background(), context.DeadlineExceeded, false},
		{"wrapped hook cancellation", context.Background(), fmt.Errorf("hook: %w", context.Canceled), true},
		{"wrapped hook timeout", context.Background(), fmt.Errorf("hook: %w", context.DeadlineExceeded), true},
		{"canceled diagnostic context", canceled, db.ErrODAppsSchemaMismatch, true},
		{"server canceled hook query", context.Background(), &pgconn.PgError{Code: "57014"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGroup()
			if recordPingFailure(tc.ctx, g, tc.err, tc.afterConnect) || g.Checks["connect"] != "TIMEOUT_OR_CANCELED" || g.Checks["after_connect"] != "" {
				t.Errorf("unexpected ping check results: %v", g.Checks)
			}
		})
	}
}
