package testkit

import (
	"context"
	"crypto/rand"
	"database/sql"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/store/admin"
)

// TempDatabase isolates fixtures that use fixed schemas such as fsm.
func TempDatabase(t *testing.T) (*sql.DB, string) {
	t.Helper()
	ctx := t.Context()
	parent, err := sql.Open("pgx", DSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeDatabase(t, parent) })
	var owner string
	if err := parent.QueryRowContext(ctx, "SELECT current_user").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	name := "test_db_" + strings.ToLower(rand.Text())
	if err := admin.EnsureDatabase(ctx, parent, name, owner); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// PostgreSQL can wait for a checkpoint before dropping a database.
		clean, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := parent.ExecContext(clean, "DROP DATABASE "+name); err != nil {
			t.Error(err)
		}
	})
	dsn, err := url.Parse(DSN())
	if err != nil {
		t.Fatal(err)
	}
	dsn.Path, dsn.RawPath = "/"+name, ""
	query := dsn.Query()
	query.Del("database")
	query.Del("dbname")
	dsn.RawQuery = query.Encode()
	db, err := sql.Open("pgx", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeDatabase(t, db) })
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	return db, name
}

func closeDatabase(t *testing.T, db *sql.DB) {
	t.Helper()
	if err := db.Close(); err != nil {
		t.Error(err)
	}
}
