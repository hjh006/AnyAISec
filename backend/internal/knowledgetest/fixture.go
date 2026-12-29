// Package knowledgetest creates a synthetic knowledge source in an empty,
// local PostgreSQL test database. Imported only by integration tests.
package knowledgetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

type Fixture struct {
	Token, TokenPath, KeyPath, Log, AdminPath, ReaderPath string
	Run                                                   func(string)
}

func New(t *testing.T, workspace, schema string) Fixture {
	t.Helper()
	dsn := os.Getenv("PLUME_KNOWLEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("dedicated empty PostgreSQL knowledge fixture not configured")
	}
	u, e := url.Parse(dsn)
	if e != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Path == "" || u.Path == "/" || u.Path == "/postgres" || u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" {
		t.Fatal("requires a disposable local database")
	}
	for param := range u.Query() {
		switch param {
		case "sslmode", "sslrootcert", "sslkey", "sslcert":
		default:
			t.Fatal("unexpected knowledge fixture connection parameter")
		}
	}
	cfg, e := pgx.ParseConfig(dsn)
	if e != nil || cfg.Host != u.Hostname() || "/"+cfg.Database != u.Path || len(cfg.Fallbacks) > 0 {
		t.Fatal("knowledge fixture must name a single, local test database")
	}
	ctx := t.Context()
	db, e := pgx.ConnectConfig(ctx, cfg)
	if e != nil {
		t.Fatal("cannot connect to knowledge test database")
	}
	t.Cleanup(func() { _ = db.Close(context.Background()) })
	run := func(sql string) {
		t.Helper()
		if _, err := db.Exec(ctx, sql); err != nil {
			var coded interface{ SQLState() string }
			if errors.As(err, &coded) {
				t.Fatalf("knowledge fixture SQLSTATE %s", coded.SQLState())
			}
			t.Fatal("knowledge fixture unavailable")
		}
	}
	testSQL, e := os.ReadFile(schema)
	if e != nil {
		t.Fatal(e)
	}
	// CREATE SCHEMA, with no IF NOT EXISTS. Do not touch pre-existing objects.
	run(string(testSQL))
	t.Cleanup(func() {
		if _, err := db.Exec(context.Background(), "DROP SCHEMA scarlet_kb CASCADE"); err != nil {
			t.Error("fixture cleanup")
		}
	})
	rnd := make([]byte, 24)
	if _, e = rand.Read(rnd); e != nil {
		t.Fatal(e)
	}
	name := "kb_reader_" + hex.EncodeToString(rnd[:6])
	password := hex.EncodeToString(rnd[6:])
	run("CREATE ROLE " + name + " LOGIN PASSWORD '" + password + "'")
	t.Cleanup(func() {
		if _, err := db.Exec(context.Background(), "DROP OWNED BY "+name+"; DROP ROLE "+name); err != nil {
			t.Error("reader cleanup")
		}
	})
	run("GRANT USAGE ON SCHEMA scarlet_kb TO " + name + "; GRANT SELECT ON ALL TABLES IN SCHEMA scarlet_kb TO " + name)
	if workspace != "pilot" {
		for _, table := range []string{"snapshots", "identities", "memberships", "documents", "permissions"} {
			if _, err := db.Exec(ctx, "UPDATE scarlet_kb."+table+" SET workspace=$1 WHERE workspace='pilot'", workspace); err != nil {
				t.Fatal("bind isolated test workspace")
			}
		}
	}
	dir := t.TempDir()
	if e = os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	write := func(name, v string) string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	token := "knowledge-pilot-bearer-for-synthetic-scope"
	auth, proof, log := write("bearer", token), write("proof", strings.Repeat("b", 64)), filepath.Join(dir, "events")
	if u.Hostname() == "localhost" {
		u.Host = "127.0.0.1:" + u.Port()
	}
	admin := write("admin-dsn", u.String())
	u.User = url.UserPassword(name, password)
	return Fixture{Token: token, TokenPath: auth, KeyPath: proof, Log: log, AdminPath: admin, ReaderPath: write("reader-dsn", u.String()), Run: run}
}
