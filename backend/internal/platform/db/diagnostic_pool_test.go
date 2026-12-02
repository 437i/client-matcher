//go:build integrationdiagnostic

package db

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/platform/config"
	"github.com/jackc/pgx/v5"
)

func TestDiagnosticPoolConfig(t *testing.T) {
	for _, key := range pgEnvironment {
		if _, exists := os.LookupEnv(key); exists {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	cfg := config.DBConfig{Host: "127.0.0.1", Port: "1", Name: "synthetic", User: "synthetic", Password: "synthetic", SSLMode: "disable"}
	for _, od := range []bool{false, true} {
		owner := &ConnectionOwner{}
		pool, err := NewDiagnosticPool(context.Background(), cfg, owner, od)
		if err != nil {
			t.Fatal("pool configuration failed")
		}
		got := pool.Config()
		owner.Close()
		pool.Close()
		if got.MinConns != 0 || got.MaxConns != 1 || got.ConnConfig.TLSConfig != nil || len(got.ConnConfig.Fallbacks) != 0 || got.ConnConfig.ConnectTimeout != 5*time.Second {
			t.Fatal("wrong diagnostic pool settings")
		}
		if (got.AfterConnect != nil) != od || (!od && got.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeExec) || (od && got.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeCacheStatement) {
			t.Fatal("wrong query mode or hook")
		}
	}
	t.Setenv("PGHOST", "")
	owner := &ConnectionOwner{}
	defer owner.Close()
	_, err := NewDiagnosticPool(context.Background(), cfg, owner, false)
	if name, ok := ForbiddenPGEnvName(err); !ok || name != "PGHOST" {
		t.Fatal("PG environment restriction lost")
	}
}
