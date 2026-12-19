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
