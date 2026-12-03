//go:build integrationdiagnostic

package main

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	sitepg "github.com/437i/client-matcher/backend/internal/adapters/outbound/site/postgres"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/platform/config"
	"github.com/437i/client-matcher/backend/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func checkDatabase(parent context.Context, cfg config.DBConfig, input diagnosticInput, od bool) *group {
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	g := newGroup()
	owner := &db.ConnectionOwner{}
	owner.SetPhase(ctx)
	defer owner.Close()
	pool, err := db.NewDiagnosticPool(ctx, cfg, owner, od)
	if err != nil {
		databaseError(g, "connect", err)
		return g
	}
	defer func() { owner.Close(); pool.Close() }()
	tcpCtx, stopTCP := context.WithTimeout(ctx, 3*time.Second)
	socket, err := (&net.Dialer{}).DialContext(tcpCtx, "tcp", net.JoinHostPort(cfg.Host, cfg.Port))
	stopTCP()
	if err != nil {
		g.Checks["tcp"] = transportFailure(err)
		return g
	}
	socket.Close()
	g.Checks["tcp"] = "PASS"
	if err := pool.Ping(ctx); err != nil {
		if recordPingFailure(ctx, g, err, od && db.IsDiagnosticAfterConnectError(err)) {
			// Close before opening a catalog-only connection without the OD hook.
			owner.Close()
			pool.Close()
			diagnoseODHook(ctx, cfg, g)
		}
		return g
	}
	g.Checks["connect"] = "PASS"
	g.Checks["authentication"] = "PASS"
	if od {
		g.Checks["after_connect"] = "PASS"
	}
	var dbMatches, roleMatches bool
	var version int
	expectedDatabase, expectedUser := expectedDatabaseIdentity(cfg, input, od)
	err = pool.QueryRow(ctx, databaseIdentitySQL, expectedDatabase, expectedUser).Scan(&dbMatches, &roleMatches, &version)
	if err != nil {
		databaseError(g, "identity", err)
		return g
	}
	g.Observations["db_matches"], g.Observations["role_matches"] = dbMatches, roleMatches
	g.Observations["postgres_version_num"] = version
	g.Checks["identity"] = resultOf(dbMatches && roleMatches, "FAIL_DATABASE_OR_ROLE")
	if !dbMatches || !roleMatches {
		return g
	}
	if od {
		checkOD(ctx, pool, g, input.Admin.OD)
	} else {
		checkSite(ctx, pool, g, input)
	}
	return g
}

func expectedDatabaseIdentity(cfg config.DBConfig, input diagnosticInput, od bool) (database, user string) {
	if !od && input.Site.ExpectedBackendDatabase != nil && input.Site.ExpectedBackendUser != nil {
		return *input.Site.ExpectedBackendDatabase, *input.Site.ExpectedBackendUser
	}
	return cfg.Name, cfg.User
}

const databaseIdentitySQL = `SELECT current_database() = $1, current_user = $2 AND session_user = $2,
   current_setting('server_version_num')::integer`

func recordPingFailure(ctx context.Context, g *group, err error, afterConnect bool) bool {
	if category := transportFailure(err); ctx.Err() != nil || oneOf(category, "TIMEOUT", "CANCELED") {
		g.Checks["connect"] = "TIMEOUT_OR_CANCELED"
		return false
	}
	var pgErr *pgconn.PgError
	isPgError := errors.As(err, &pgErr)
	if (isPgError && pgErr.Code == "57014") || !afterConnect {
		databaseError(g, "connect", err)
		return false
	}
	g.Checks["authentication"] = "PASS"
	if errors.Is(err, db.ErrODAppsSchemaMismatch) {
		g.Checks["connect"] = "PASS"
		g.Checks["after_connect"] = "FAIL_SEARCH_PATH"
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) || (isPgError && strings.HasPrefix(pgErr.Code, "08")) {
		g.Checks["connect"] = "TRANSPORT_ERROR"
		return false
	}
	databaseError(g, "connect", err)
	return false
}

func resultOf(valid bool, failure string) string {
	if valid {
		return "PASS"
	}
	return failure
}

func databaseError(g *group, step string, err error) {
	if key, ok := db.ForbiddenPGEnvName(err); ok {
		g.Checks[step] = "INVALID_CONFIGURATION"
		g.Observations["forbidden_parameter"] = key
		return
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "28P01", "28000":
			g.Checks[step] = "FAIL_AUTHENTICATION"
		case "3D000":
			g.Checks[step] = "FAIL_DATABASE_OR_ROUTE"
		case "42501":
			g.Checks[step] = "FAIL_PRIVILEGES"
		case "42P01", "42703", "3F000":
			g.Checks[step] = "FAIL_SCHEMA"
		case "57014":
			g.Checks[step] = "TIMEOUT_OR_CANCELED"
		case "22008":
			g.Checks[step] = "FAIL_SOURCE_DATA"
		default:
			g.Checks[step] = "POSTGRES_ERROR"
			return
		}
		g.Observations[step+"_sqlstate"] = pgErr.Code
		return
	}
	switch {
	case errors.Is(err, client.ErrSiteNotFound):
		g.Checks[step] = "SITE_NOT_FOUND"
	case errors.Is(err, client.ErrInvalidSourceData):
		g.Checks[step] = "FAIL_SOURCE_DATA"
	default:
		category := transportFailure(err)
		if category == "TRANSPORT_ERROR" && step != "connect" {
			category = "QUERY_OR_DECODE_ERROR"
		}
		g.Checks[step] = category
	}
}

const siteCatalogSQL = `WITH relation AS (
 SELECT c.oid FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname='public' AND c.relname='children' AND c.relkind IN ('r','p')
), columns AS (
 SELECT a.*, r.oid AS relation_oid FROM relation r JOIN pg_catalog.pg_attribute a ON a.attrelid=r.oid
 WHERE a.attnum>0 AND NOT a.attisdropped
)
SELECT EXISTS (SELECT 1 FROM relation),
 COALESCE(pg_catalog.has_schema_privilege((SELECT oid FROM pg_catalog.pg_namespace WHERE nspname='public'),'USAGE'),false),
 COALESCE(pg_catalog.has_schema_privilege((SELECT oid FROM pg_catalog.pg_namespace WHERE nspname='public'),'CREATE'),false),
 (SELECT count(*)=3 FROM columns WHERE (attname='id' AND atttypid='pg_catalog.int8'::regtype)
  OR (attname='title' AND atttypid='pg_catalog.varchar'::regtype)
  OR (attname='birthday' AND atttypid='pg_catalog.timestamp'::regtype)),
 (SELECT count(*)=3 FROM columns WHERE attname IN ('id','title','birthday')
  AND pg_catalog.has_column_privilege(relation_oid,attnum,'SELECT')),
 EXISTS (SELECT 1 FROM relation WHERE pg_catalog.has_table_privilege(oid,'SELECT')),
 EXISTS (SELECT 1 FROM columns WHERE attname NOT IN ('id','title','birthday')
  AND pg_catalog.has_column_privilege(relation_oid,attnum,'SELECT')),
 EXISTS (SELECT 1 FROM relation WHERE pg_catalog.has_table_privilege(oid,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')),
 EXISTS (SELECT 1 FROM columns WHERE pg_catalog.has_column_privilege(relation_oid,attnum,'INSERT,UPDATE,REFERENCES'))`

type sitePrivileges struct {
	exists, usage, create, types, requiredSelect, tableSelect, extraSelect, tableWrite, columnWrite bool
}

func (p sitePrivileges) report(g *group) {
	g.Checks["schema"] = resultOf(p.exists && p.types, "FAIL_SCHEMA")
	g.Checks["schema_usage"] = resultOf(p.usage, "FAIL_PRIVILEGES")
	g.Checks["schema_create_denied"] = resultOf(!p.create, "WARN_EXCESS_PRIVILEGES")
	g.Checks["required_select"] = resultOf(p.requiredSelect, "FAIL_PRIVILEGES")
	g.Checks["extra_select_denied"] = resultOf(!p.tableSelect && !p.extraSelect, "WARN_EXCESS_PRIVILEGES")
	g.Checks["write_privileges_denied"] = resultOf(!p.tableWrite && !p.columnWrite, "WARN_EXCESS_PRIVILEGES")
}

func checkSite(ctx context.Context, pool *pgxpool.Pool, g *group, in diagnosticInput) {
	modeOK := pool.Config().ConnConfig.DefaultQueryExecMode == pgx.QueryExecModeExec
	g.Checks["query_exec_mode"] = resultOf(modeOK, "FAIL_QUERY_EXEC_MODE")
	g.Checks["control_lookup"] = noControl
	g.Checks["pgbouncer"] = siteAttestation(in.Admin.Site, false)
	if in.Admin.Site.Confirmed {
		g.Observations["pool_mode_attested"] = in.Admin.Site.Mode
		g.Observations["pgbouncer_version_attested"] = in.Admin.Site.Version
		if in.Admin.Site.MaxPrepared != nil {
			g.Observations["named_statement_tracking_enabled"] = *in.Admin.Site.MaxPrepared > 0
		}
	}
	var p sitePrivileges
	err := pool.QueryRow(ctx, siteCatalogSQL).Scan(&p.exists, &p.usage, &p.create, &p.types, &p.requiredSelect, &p.tableSelect, &p.extraSelect, &p.tableWrite, &p.columnWrite)
	if err != nil {
		databaseError(g, "catalog", err)
		return
	}
	p.report(g)
	checkSiteControl(ctx, g, in, p.exists && p.types && p.usage && p.requiredSelect && modeOK, sitepg.NewSiteRepo(pool).GetByID)
	g.Checks["pgbouncer"] = siteAttestation(in.Admin.Site, modeOK && g.Checks["control_lookup"] == "PASS")
}

const siteLoggingNotConfirmed = "SKIP_SITE_DB_LOGGING_NOT_CONFIRMED"

func checkSiteControl(ctx context.Context, g *group, in diagnosticInput, ready bool, getByID func(context.Context, int64) (client.SiteClient, error)) {
	id := canonicalID(in.Site.ControlID)
	switch {
	case id == 0:
		g.Checks["control_lookup"] = noControl
	case !in.Admin.SiteDBLogging && !in.Admin.SiteDBLoggingRiskAccepted:
		g.Checks["control_lookup"] = siteLoggingNotConfirmed
	case !ready:
		g.Checks["control_lookup"] = "SKIP_SCHEMA_OR_PRIVILEGES"
	default:
		g.Checks["control_lookup"] = "PASS"
		if !in.Admin.SiteDBLogging {
			g.Observations["site_db_logging_risk_accepted"] = true
		}
		if _, err := getByID(ctx, id); err != nil {
			databaseError(g, "control_lookup", err)
		}
	}
}

func siteAttestation(s siteConfirmation, lookupPassed bool) string {
	if s.Confirmed && s.Mode == "statement" {
		return "FAIL_SITE_POOL_MODE"
	}
	if s.Confirmed && oneOf(s.Mode, "session", "transaction") && versionPattern.MatchString(s.Version) && lookupPassed {
		return "PASS"
	}
	return "PENDING_DBA"
}

const odSchemaSQL = `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname='apps'),
 COALESCE(pg_catalog.has_schema_privilege((SELECT oid FROM pg_catalog.pg_namespace WHERE nspname='apps'),'USAGE'),false),
 COALESCE(pg_catalog.has_schema_privilege((SELECT oid FROM pg_catalog.pg_namespace WHERE nspname='apps'),'CREATE'),false)`

func readODSchema(ctx context.Context, row pgx.Row, g *group) bool {
	var exists, usage, create bool
	if err := row.Scan(&exists, &usage, &create); err != nil {
		databaseError(g, "schema_apps", err)
		return false
	}
	g.Checks["schema_apps"] = resultOf(exists, "FAIL_SCHEMA_MISSING")
	if !exists {
		return false
	}
	g.Checks["usage_privilege"] = resultOf(usage, "FAIL_SCHEMA_PRIVILEGES")
	g.Checks["create_privilege"] = resultOf(create, "FAIL_SCHEMA_PRIVILEGES")
	return usage && create && ctx.Err() == nil
}

func diagnoseODHook(ctx context.Context, cfg config.DBConfig, g *group) {
	owner := &db.ConnectionOwner{}
	owner.SetPhase(ctx)
	pool, err := db.NewDiagnosticPool(ctx, cfg, owner, false)
	if err != nil {
		owner.Close()
		databaseError(g, "schema_apps", err)
		return
	}
	defer func() { owner.Close(); pool.Close() }()
	readODSchema(ctx, pool.QueryRow(ctx, odSchemaSQL), g)
}

const odObjectsSQL = `SELECT
 (SELECT c.relkind::text FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='apps' AND c.relname='client_links'),
 (SELECT c.relkind::text FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='apps' AND c.relname='goose_db_version')`

func tableState(links, goose *string) string {
	switch {
	case links == nil && goose == nil:
		return "EXPECTED_ABSENT"
	case links != nil && goose != nil && *links == "r" && *goose == "r":
		return "EXISTING_SCHEMA"
	default:
		return "PARTIAL_OR_UNEXPECTED_STATE"
	}
}

const odPrerequisitesSQL = `SELECT pg_catalog.has_database_privilege(current_database(),'CONNECT'),
 pg_catalog.has_function_privilege('pg_catalog.now()','EXECUTE')
 AND pg_catalog.has_function_privilege('pg_catalog.btrim(text)','EXECUTE')
 AND pg_catalog.has_function_privilege('pg_catalog.btrim(text,text)','EXECUTE')
 AND pg_catalog.has_function_privilege('pg_catalog.char_length(text)','EXECUTE')
 AND pg_catalog.has_function_privilege('pg_catalog.cardinality(anyarray)','EXECUTE')
 AND pg_catalog.has_function_privilege('pg_catalog.count()','EXECUTE'),
 COALESCE(pg_catalog.has_function_privilege(pg_catalog.to_regprocedure('gen_random_uuid()'),'EXECUTE'),false),
 EXISTS (SELECT 1 FROM pg_catalog.pg_language
  WHERE lanname='plpgsql' AND pg_catalog.has_language_privilege(oid,'USAGE')),
 NOT EXISTS (
  SELECT 1 FROM (VALUES
   ('pg_catalog.<>(text,text)'), ('pg_catalog.=(boolean,boolean)'),
   ('pg_catalog.=(integer,integer)'), ('pg_catalog.>=(integer,integer)'),
   ('pg_catalog.<=(integer,integer)'), ('pg_catalog.>(integer,integer)'),
   ('pg_catalog.<@(anyarray,anyarray)'), ('pg_catalog.!~(text,text)'),
   ('pg_catalog.>(bigint,integer)')
  ) AS required(signature)
  LEFT JOIN pg_catalog.pg_operator AS op ON op.oid=pg_catalog.to_regoperator(required.signature)
  WHERE NOT COALESCE(pg_catalog.has_function_privilege(op.oprcode::oid,'EXECUTE'),false)
 ),
 pg_catalog.has_function_privilege('pg_catalog.pg_try_advisory_lock(bigint)','EXECUTE')
 AND pg_catalog.has_function_privilege('pg_catalog.pg_advisory_unlock(bigint)','EXECUTE'),
 pg_catalog.has_column_privilege('pg_catalog.pg_tables','schemaname','SELECT')
 AND pg_catalog.has_column_privilege('pg_catalog.pg_tables','tablename','SELECT')`
const sessionSQL = `SELECT pg_catalog.pg_backend_pid(), pg_catalog.current_setting('search_path'), current_schema()`

func checkOD(ctx context.Context, pool *pgxpool.Pool, g *group, confirmation odConfirmation) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		databaseError(g, "acquire", err)
		return
	}
	defer conn.Release()
	var pids [2]int32
	var paths, schemas [2]string
	for i := range pids {
		if err := conn.QueryRow(ctx, sessionSQL).Scan(&pids[i], &paths[i], &schemas[i]); err != nil {
			databaseError(g, "session_mode", err)
			return
		}
	}
	samePID := pids[0] == pids[1]
	apps := paths[0] == "apps" && paths[1] == "apps" && schemas[0] == "apps" && schemas[1] == "apps"
	g.Observations["same_backend_observed"] = samePID
	g.Observations["search_path_apps"] = apps
	g.Checks["session_mode"] = odAttestation(confirmation, samePID && apps)
	if !readODSchema(ctx, conn.QueryRow(ctx, odSchemaSQL), g) {
		return
	}
	var links, goose *string
	if err := conn.QueryRow(ctx, odObjectsSQL).Scan(&links, &goose); err != nil {
		databaseError(g, "tables", err)
		return
	}
	state := tableState(links, goose)
	g.Checks["tables"] = state
	if state == "PARTIAL_OR_UNEXPECTED_STATE" {
		return
	}
	if state == "EXISTING_SCHEMA" {
		g.Checks["migration_prerequisites"] = "PENDING_DBA"
		return
	}
	var p odPrerequisites
	if err := conn.QueryRow(ctx, odPrerequisitesSQL).Scan(&p.connect, &p.builtins, &p.uuid, &p.plpgsql, &p.operators, &p.locker, &p.gooseCatalog); err != nil {
		databaseError(g, "migration_prerequisites", err)
		return
	}
	p.report(g, samePID && apps)
}

type odPrerequisites struct {
	connect, builtins, uuid, plpgsql, operators, locker, gooseCatalog bool
}

func (p odPrerequisites) report(g *group, stable bool) {
	g.Checks["connect_privilege"] = resultOf(p.connect, "FAIL_SCHEMA_PRIVILEGES")
	g.Checks["uuid_function"] = resultOf(p.uuid, "FAIL_UUID_FUNCTION")
	g.Checks["migration_builtin_functions"] = resultOf(p.builtins, "FAIL_MIGRATION_FUNCTION_PRIVILEGES")
	g.Checks["plpgsql_usage"] = resultOf(p.plpgsql, "FAIL_PLPGSQL_USAGE")
	g.Checks["migration_operator_functions"] = resultOf(p.operators, "FAIL_MIGRATION_OPERATOR_PRIVILEGES")
	g.Checks["goose_session_locker_functions"] = resultOf(p.locker, "FAIL_GOOSE_LOCK_FUNCTION_PRIVILEGES")
	g.Checks["goose_catalog_access"] = resultOf(p.gooseCatalog, "FAIL_GOOSE_CATALOG_PRIVILEGES")
	if p.connect && p.builtins && p.uuid && p.plpgsql && p.operators && p.locker && p.gooseCatalog && stable {
		g.Checks["migration_prerequisites"] = "PREREQUISITES_PASS"
	} else {
		g.Checks["migration_prerequisites"] = "FAIL_MIGRATION_PREREQUISITES"
	}
}

func odAttestation(c odConfirmation, stable bool) string {
	if !stable {
		return "FAIL_SESSION_COMPATIBILITY"
	}
	if !c.Confirmed {
		return "PENDING_DBA"
	}
	if oneOf(c.Mode, "statement", "transaction") {
		return "FAIL_SESSION_COMPATIBILITY"
	}
	if c.Route == "direct" && oneOf(c.Mode, "", "not_applicable", "unknown") {
		return "DIRECT_ROUTE_CONFIRMED"
	}
	if c.Route == "pgbouncer" && c.Mode == "session" {
		return "SESSION_MODE_CONFIRMED"
	}
	return "PENDING_DBA"
}
