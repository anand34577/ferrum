// Package storetest opens throwaway databases for tests.
package storetest

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pvecenter/internal/config"
	"pvecenter/internal/store"
)

// Open returns a freshly migrated and seeded database that disappears with
// the test: a SQLite file, or — with PVECENTER_TEST_POSTGRES_DSN set — a schema
// of its own in that Postgres database. Going through one helper is what lets
// CI run every test that touches the database against both.
func Open(t *testing.T) *store.DB {
	t.Helper()
	cfg := config.DBConfig{Driver: "sqlite", Path: filepath.Join(t.TempDir(), "pvecenter.db")}
	if dsn := os.Getenv("PVECENTER_TEST_POSTGRES_DSN"); dsn != "" {
		cfg = config.DBConfig{Driver: "postgres", DSN: postgresSchema(t, dsn)}
	}
	db, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func postgresSchema(t *testing.T, dsn string) string {
	t.Helper()
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("opening postgres: %v", err)
	}
	schema := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		admin.Close()
		t.Fatalf("creating schema: %v", err)
	}
	t.Cleanup(func() { // runs after the test's own connections are closed
		_, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		admin.Close()
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("PVECENTER_TEST_POSTGRES_DSN must be a postgres:// URL: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}
