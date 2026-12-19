package pgmig

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/LeKovr/go-kit/config"
	"github.com/LeKovr/unionfs"
	"github.com/stretchr/testify/require"

	"github.com/pgmig/pgmig/sql"
)

// Exercise the real SQL hooks. All schema and data changes are rolled back.
func TestPackageLog(t *testing.T) {
	dsn := os.Getenv("TEST_DSN_PG")
	if dsn == "" {
		t.Skip("set TEST_DSN_PG to an empty PostgreSQL database")
	}
	ctx := t.Context()
	root := t.TempDir()
	cfg, err := config.Defaults(Config{Root: root, GitBin: "no-such-git"})
	require.NoError(t, err)
	base := fstest.MapFS{
		"demo/gitinfo.json": {Data: []byte(`{"package":"demo","version":"v1.0"}`)},
	}
	for i := 1; i <= 10; i++ {
		base[fmt.Sprintf("demo/%02d.sql", i)] = &fstest.MapFile{Data: []byte(fmt.Sprintf("INSERT INTO ran VALUES (%d)", i))}
	}
	m := New(slog.Default(), cfg, unionfs.FS{sql.New(), base})
	m.MessageChan = make(chan any, 500)
	conn, err := m.Connect(ctx, dsn)
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close(ctx)) }()
	tx, err := conn.Begin(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, tx.Rollback(ctx)) }()
	_, err = tx.Exec(ctx, "CREATE TEMP TABLE ran (n int)")
	require.NoError(t, err)
	initPkgs := func(pkgs ...string) {
		t.Helper()
		commit, err := m.Run(ctx, tx, CmdInit, pkgs)
		require.NoError(t, err)
		require.True(t, commit)
	}
	writeFile(t, root, "pgmig/90_extra.sql", "SELECT 1")
	initPkgs("pgmig", "demo")
	var files []string
	require.NoError(t, tx.QueryRow(ctx, "SELECT external_files FROM pgmig.pkg_log WHERE code='pgmig' ORDER BY id DESC LIMIT 1").Scan(&files))
	require.Equal(t, []string{"90_extra.sql"}, files)
	_, err = tx.Exec(ctx, "TRUNCATE ran")
	require.NoError(t, err)
	writeFile(t, root, "demo/10.sql", "INSERT INTO ran VALUES (100)")
	initPkgs("demo")
	var ran []int
	require.NoError(t, tx.QueryRow(ctx, "SELECT array_agg(n ORDER BY n) FROM ran").Scan(&ran))
	require.Equal(t, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 100}, ran)
	writeFile(t, root, "demo/custom/90_patch.sql", "SELECT 1")
	initPkgs("demo")
	require.NoError(t, os.Remove(filepath.Join(root, "demo", "10.sql")))
	require.NoError(t, os.Remove(filepath.Join(root, "demo", "custom", "90_patch.sql")))
	initPkgs("demo")
	writeFile(t, root, "demo/10.sql", "SELECT 1/0")
	_, err = tx.Exec(ctx, "SAVEPOINT bad_script")
	require.NoError(t, err)
	commit, err := m.Run(ctx, tx, CmdInit, []string{"demo"})
	require.ErrorContains(t, err, "10.sql")
	require.False(t, commit)
	_, err = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT bad_script")
	require.NoError(t, err)
	var history [][]string
	require.NoError(t, tx.QueryRow(ctx, `SELECT jsonb_agg(external_files ORDER BY id)
	    FROM pgmig.pkg_log WHERE code='demo' AND version='v1.0'`).Scan(&history))
	require.Equal(t, [][]string{{}, {"10.sql"}, {"10.sql", "custom/90_patch.sql"}, {}}, history)

	writeFile(t, root, "demo/10.sql", "SELECT 1")
	commit, err = m.Run(ctx, tx, CmdReInit, []string{"demo"})
	require.NoError(t, err)
	require.True(t, commit)
	require.NoError(t, tx.QueryRow(ctx, "SELECT external_files FROM pgmig.pkg_log WHERE code='demo' ORDER BY id DESC LIMIT 1").Scan(&files))
	require.Equal(t, []string{"10.sql"}, files)
	commit, err = m.Run(ctx, tx, CmdTest, []string{"pgmig"})
	require.NoError(t, err)
	require.False(t, commit)
}

func TestProtectPackages(t *testing.T) {
	dsn := os.Getenv("TEST_DSN_PG")
	if dsn == "" {
		t.Skip("set TEST_DSN_PG to an empty PostgreSQL database")
	}
	ctx := t.Context()
	cfg, err := config.Defaults(Config{Root: t.TempDir()})
	require.NoError(t, err)
	m := New(slog.Default(), cfg, sql.New())
	m.MessageChan = make(chan any, 1000)
	conn, err := m.Connect(ctx, dsn)
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close(ctx)) }()
	tx, err := conn.Begin(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, tx.Rollback(ctx)) }()
	for _, p := range []string{"orders", "consumer"} {
		writeFile(t, cfg.Root, p+"/gitinfo.json", fmt.Sprintf(`{"package":"%s","version":"v1.0"}`, p))
	}
	writeFile(t, cfg.Root, "orders/00.once.sql", "CREATE TABLE pers.orders(i int); INSERT INTO pers.orders VALUES(42)")
	writeFile(t, cfg.Root, "consumer/00.sql", "SELECT pgmig.pkg_require('orders',1.0)")
	run := func(cmd string, names ...string) {
		t.Helper()
		ok, e := m.Run(ctx, tx, cmd, names)
		require.NoError(t, e)
		require.True(t, ok)
	}
	run("init", "pgmig", "orders", "consumer")
	snapshot := func() string {
		t.Helper()
		var state string
		require.NoError(t, tx.QueryRow(ctx, `SELECT jsonb_build_array(
 (SELECT jsonb_agg(p ORDER BY code) FROM pgmig.pkg p),
 (SELECT jsonb_agg(l ORDER BY id) FROM pgmig.pkg_log l),
 (SELECT jsonb_agg(d ORDER BY code) FROM pgmig.pkg_required_by d),
 (SELECT jsonb_agg(s ORDER BY file) FROM pgmig.pkg_script_protected s),
 (SELECT jsonb_agg(i) FROM pers.orders),to_regnamespace('orders')::oid,
 to_regnamespace('consumer')::oid,to_regnamespace('pgmig')::oid)::text`).Scan(&state))
		return state
	}
	reject := func(cmd, p, reason string) {
		t.Helper()
		state := snapshot()
		_, e := tx.Exec(ctx, "SAVEPOINT attempt")
		require.NoError(t, e)
		ok, e := m.Run(ctx, tx, cmd, []string{p})
		require.ErrorContains(t, e, reason, cmd+" "+p)
		require.False(t, ok)
		_, e = tx.Exec(ctx, "ROLLBACK TO attempt")
		require.NoError(t, e)
		require.Equal(t, state, snapshot())
	}
	reject("drop", "pgmig", "required")
	reject("erase", "pgmig", "required")
	reject("reinit", "pgmig", "init pgmig")
	reject("drop", "orders", "consumer")
	reject("erase", "orders", "consumer")
	run("drop", "orders", "consumer")
	reject("drop", "pgmig", "history")
	run("init", "pgmig", "orders")

	sqlExec := func(q string) {
		t.Helper()
		_, e := tx.Exec(ctx, q)
		require.NoError(t, e)
	}
	sqlExec("CREATE TYPE orders.color AS ENUM ('red'); ALTER TABLE pers.orders ADD color orders.color DEFAULT 'red'; ALTER TABLE pers.orders ALTER color DROP DEFAULT")
	reject("drop", "orders", "pers.orders")
	sqlExec("ALTER TABLE pers.orders DROP color; CREATE TABLE orders.states(id int PRIMARY KEY); INSERT INTO orders.states VALUES(42); ALTER TABLE pers.orders ADD FOREIGN KEY(i) REFERENCES orders.states")
	reject("erase", "orders", "pers.orders")
	sqlExec("ALTER TABLE pers.orders DROP CONSTRAINT orders_i_fkey; CREATE VIEW pers.v AS SELECT * FROM orders.states; CREATE VIEW pers.v2 AS TABLE pers.v")
	reject("drop", "orders", "pers.v")
	sqlExec("DROP VIEW pers.v2,pers.v; CREATE TABLE orders.docs(id serial primary key, info text); CREATE VIEW orders.d AS SELECT * FROM orders.docs")
	run("drop", "orders")
	run("init", "orders")
	sqlExec("CREATE FUNCTION orders.cleanup(b boolean) RETURNS void LANGUAGE plpgsql AS $$ BEGIN IF b THEN DROP TABLE pers.orders; END IF; DROP SCHEMA orders CASCADE; END $$; CREATE TABLE pers.other(id int)")
	run("drop", "orders")
	require.Contains(t, snapshot(), "42")
	run("init", "orders")
	sqlExec("CREATE FUNCTION orders.cleanup(b boolean) RETURNS void LANGUAGE plpgsql AS $$ BEGIN IF b THEN DROP TABLE pers.orders; END IF; DROP SCHEMA orders CASCADE; END $$")
	run("erase", "orders")
	sqlExec("SELECT * FROM pers.other")
	var gone bool
	require.NoError(t, tx.QueryRow(ctx, "SELECT to_regclass('pers.orders') IS NULL AND NOT EXISTS(SELECT FROM pgmig.pkg_script_protected)").Scan(&gone))
	require.True(t, gone)
	run("drop", "pgmig")
	sqlExec("SELECT * FROM pers.other")
	run("init", "pgmig")
	sqlExec("CREATE TABLE pers.orders(i int); CREATE VIEW public.other_check AS TABLE pers.other")
	reject("erase", "pgmig", "other_check")
	sqlExec("DROP VIEW public.other_check")
	run("erase", "pgmig")
	require.NoError(t, tx.QueryRow(ctx, "SELECT to_regnamespace('pers') IS NULL AND to_regnamespace('pgmig') IS NULL").Scan(&gone))
	require.True(t, gone)
}
