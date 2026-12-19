//go:generate mockgen -destination=generated_mock_test.go -package pgmig github.com/jackc/pgx/v5 Tx,Rows

package pgmig

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/LeKovr/go-kit/config"
	"github.com/golang/mock/gomock"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

type row func(...any) error

func (r row) Scan(dst ...any) error { return r(dst...) }

var noRow = row(func(...any) error { return pgx.ErrNoRows })

func migrator(t *testing.T, root string, embedded fs.FS) (*Migrator, *MockTx) {
	t.Helper()
	cfg, err := config.Defaults(Config{Root: root})
	require.NoError(t, err)
	m := New(slog.Default(), cfg, embedded)
	m.MessageChan = make(chan any, 100)
	tx := NewMockTx(gomock.NewController(t))
	return m, tx
}

func writeFile(t *testing.T, root, name, value string) {
	t.Helper()
	filename := filepath.Join(root, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(filename), 0755))
	require.NoError(t, os.WriteFile(filename, []byte(value), 0644))
}

const (
	before = "SELECT pgmig.pkg_op_before(a_op => $1, a_code => $2, a_version => $3, a_repo => $4)"
	after  = "SELECT pgmig.pkg_op_after(a_op => $1, a_code => $2, a_version => $3, a_repo => $4)"
)

func TestDiskPackage(t *testing.T) {
	ctx := t.Context()
	m, tx := migrator(t, "testdata", nil)
	content := func(file string) string {
		data, err := os.ReadFile("testdata/a/" + file)
		require.NoError(t, err)
		return string(data)
	}
	const version, repo = "v0.35.0-4-g9b647b2", "git@github.com:pgmig/pgmig.git"
	ex := tx.EXPECT()
	gomock.InOrder(
		ex.QueryRow(ctx, SQLPgMigExists, "pgmig", "pkg").Return(row(func(args ...any) error { *args[0].(*bool) = true; return nil })),
		ex.Exec(ctx, sqlTimeout, "1000ms"),
		ex.QueryRow(gomock.Any(), sqlAcquire, []string{"a"}, CmdInit, []byte("[]")).Return(row(func(...any) error { return nil })),
		ex.Exec(ctx, sqlOrder, []string{"a"}, []string{version}, CmdInit),
		ex.QueryRow(ctx, "SELECT pgmig.pkg_version($1)", "a").Return(noRow),
		ex.Exec(ctx, before, pgx.QueryExecModeExec, "init", "a", version, repo),
		ex.Exec(ctx, content("00_init.sql")),
		ex.Exec(ctx, content("01_ddl.sql")),
		ex.Exec(ctx, content("02_ddl.test.sql")),
		ex.QueryRow(ctx, fmt.Sprintf(SQLScriptProtected, "pgmig", "script_protected"), "a", "03.once.sql").Return(noRow),
		ex.Exec(ctx, fmt.Sprintf(SQLScriptProtect, "pgmig", "script_protect"), "a", "03.once.sql", fmt.Sprintf("%x", md5.Sum([]byte(content("03.once.sql"))))),
		ex.Exec(ctx, content("03.once.sql")),
		ex.Exec(ctx, content("04.new.sql")),
		ex.Exec(ctx, after, pgx.QueryExecModeExec, "init", "a", version, repo),
	)
	commit, err := m.Run(ctx, tx, CmdInit, []string{"a"})
	require.NoError(t, err)
	require.True(t, commit)
	close(m.MessageChan)
	var got []any
	for msg := range m.MessageChan {
		got = append(got, msg)
	}
	require.Equal(t, []any{
		&Status{Exists: true}, &Op{Pkg: "a", Op: "init"}, &NewVersion{Version: version, Repo: repo},
		&RunFile{Name: "00_init.sql"}, &RunFile{Name: "01_ddl.sql"}, &RunFile{Name: "02_ddl.test.sql"},
		&RunFile{Name: "03.once.sql"}, &RunFile{Name: "04.new.sql"},
	}, got)
}

func TestExternalFiles(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	base := fstest.MapFS{
		"p/gitinfo.json": {Data: []byte(`{"package":"p","version":"v1"}`)},
		"p/01.sql":       {Data: []byte("base")},
		"p/02.sql":       {Data: []byte("same")},
	}
	for file, data := range map[string]string{
		"p/02.sql": "same", "p/03.new.sql": "skip new", "p/04.once.sql": "skip once",
		"p/custom/01.sql": "added", "p/gitinfo.json": `{"package":"p","version":"v2"}`,
	} {
		writeFile(t, root, file, data)
	}
	require.NoError(t, os.Mkdir(filepath.Join(root, "p", "empty"), 0755))
	m, tx := migrator(t, root, base)
	ex := tx.EXPECT()
	gomock.InOrder(
		ex.QueryRow(ctx, SQLPgMigExists, "pgmig", "pkg").Return(row(func(args ...any) error { *args[0].(*bool) = true; return nil })),
		ex.Exec(ctx, sqlTimeout, "1000ms"),
		ex.QueryRow(gomock.Any(), sqlAcquire, gomock.Any(), gomock.Any(), gomock.Any()).Return(row(func(...any) error { return nil })),
		ex.Exec(ctx, sqlOrder, gomock.Any(), gomock.Any(), gomock.Any()),
		ex.QueryRow(ctx, "SELECT pgmig.pkg_version($1)", "p").Return(row(func(args ...any) error { *args[0].(*string) = "v1"; return nil })),
		ex.Exec(ctx, before, pgx.QueryExecModeExec, "init", "p", "v2", ""),
		ex.Exec(ctx, "base"), ex.Exec(ctx, "same"),
		ex.QueryRow(ctx, fmt.Sprintf(SQLScriptProtected, "pgmig", "script_protected"), "p", "04.once.sql").Return(row(func(args ...any) error {
			*args[0].(**string) = new(fmt.Sprintf("%x", md5.Sum([]byte("skip once"))))
			return nil
		})),
		ex.Exec(ctx, "added"),
		ex.Exec(ctx, after, pgx.QueryExecModeExec, "init", "p", "v2", ""),
		ex.Exec(ctx, SQLLogExternalFiles, "p", []string{"02.sql", "custom/01.sql"}),
	)
	commit, err := m.Run(ctx, tx, CmdInit, []string{"p"})
	require.NoError(t, err)
	require.True(t, commit)
}

func TestMetadata(t *testing.T) {
	root := t.TempDir()
	base := fstest.MapFS{
		"p/gitinfo.json": {Data: []byte(`{"package":"p","version":"embedded"}`)},
		"missing/01.sql": {},
	}
	s := newSources(Config{Root: root, GitBin: "no-such-git"}, base)
	ctx := t.Context()
	info, embedded, err := s.metadata(ctx, "p")
	require.NoError(t, err)
	require.True(t, embedded)
	require.Equal(t, "embedded", info.Version)
	for _, bad := range []string{"{", `{"package":"q","version":"v1"}`} {
		writeFile(t, root, "p/gitinfo.json", bad)
		_, _, err = s.metadata(ctx, "p")
		require.Error(t, err)
	}
	_, _, err = s.metadata(ctx, "missing")
	require.ErrorIs(t, err, fs.ErrNotExist)
	writeFile(t, root, "disk/gitinfo.json", `{"package":"disk","version":"v3"}`)
	info, embedded, err = s.metadata(ctx, "disk")
	require.NoError(t, err)
	require.False(t, embedded)
	require.Equal(t, "v3", info.Version)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, _, err = s.metadata(canceled, "p")
	require.ErrorIs(t, err, context.Canceled)
}

func TestParentGit(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-qm", "test"}, {"tag", "v1.2"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	root := filepath.Join(dir, "sql")
	writeFile(t, root, "p/01.sql", "select 1")
	s := newSources(Config{Root: root}, nil)
	info, embedded, err := s.metadata(t.Context(), "p")
	require.NoError(t, err)
	require.False(t, embedded)
	require.Equal(t, "p", info.Package)
	require.Equal(t, "v1.2", info.Version)
	require.NoFileExists(t, filepath.Join(root, "p", "gitinfo.json"))
}

func TestExecutionErrorStopsPackage(t *testing.T) {
	ctx := t.Context()
	for _, failure := range []error{errors.New("failed"), &pgconn.PgError{Message: "bad SQL", Position: 1000}} {
		m, tx := migrator(t, t.TempDir(), fstest.MapFS{"p/01.sql": {Data: []byte("bad")}, "p/02.sql": {}})
		m.Config.NoHooks = true
		tx.EXPECT().QueryRow(ctx, SQLPgMigExists, "pgmig", "pkg").Return(noRow)
		tx.EXPECT().Exec(ctx, "bad").Return(pgconn.CommandTag{}, failure)
		commit, err := m.Run(ctx, tx, CmdInit, []string{"p"})
		require.ErrorIs(t, err, failure)
		require.ErrorContains(t, err, "01.sql")
		require.False(t, commit)
	}
}

func TestDropHooks(t *testing.T) {
	for _, op := range []string{CmdDrop, CmdErase} {
		t.Run(op, func(t *testing.T) {
			ctx := t.Context()
			m, tx := migrator(t, t.TempDir(), nil)
			ex := tx.EXPECT()
			gomock.InOrder(
				ex.QueryRow(ctx, SQLPgMigExists, "pgmig", "pkg").Return(row(func(args ...any) error { *args[0].(*bool) = true; return nil })),
				ex.Exec(ctx, sqlTimeout, "1000ms"),
				ex.QueryRow(gomock.Any(), sqlAcquire, gomock.Any(), gomock.Any(), gomock.Any()).Return(row(func(...any) error { return nil })),
				ex.Exec(ctx, sqlOrder, gomock.Any(), gomock.Any(), gomock.Any()),
				ex.QueryRow(ctx, "SELECT pgmig.pkg_version($1)", "gone").Return(row(func(args ...any) error { *args[0].(*string) = "v1"; return nil })),
				ex.Exec(ctx, before, pgx.QueryExecModeExec, op, "gone", "", ""),
				ex.Exec(ctx, after, pgx.QueryExecModeExec, op, "gone", "", ""),
			)
			commit, err := m.Run(ctx, tx, op, []string{"gone"})
			require.NoError(t, err)
			require.True(t, commit)
			m.Config.NoHooks = true
			_, err = m.Run(ctx, tx, op, []string{"gone"})
			require.ErrorContains(t, err, "requires package hooks")
		})
	}
}

func TestChangedOverride(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	writeFile(t, root, "p/10.once.sql", "changed")
	m, tx := migrator(t, root, fstest.MapFS{"p/10.once.sql": {Data: []byte("original")}})
	tx.EXPECT().QueryRow(ctx, "SELECT pgmig.script_protected(a_pkg => $1, a_file => $2)", "p", "10.once.sql").Return(row(func(args ...any) error {
		*args[0].(**string) = new(fmt.Sprintf("%x", md5.Sum([]byte("original"))))
		return nil
	}))
	_, err := m.execFile(ctx, tx, "p", fileDef{Name: "10.once.sql", IfNewFile: true})
	require.ErrorContains(t, err, "protected script changed")
}

func TestLockPause(t *testing.T) {
	for _, cancelled := range []bool{true, false} {
		m, tx := migrator(t, t.TempDir(), nil)
		ctx, cancel := context.WithCancel(t.Context())
		m.Config.LockDelay = time.Minute
		m.Config.LockBudget = 30 * time.Millisecond
		want := context.DeadlineExceeded
		if cancelled {
			want = context.Canceled
			m.Config.LockBudget = time.Second
		}
		tx.EXPECT().QueryRow(gomock.Any(), sqlBootstrap).Return(row(func(args ...any) error {
			*args[0].(**string) = new("conflict")
			if cancelled {
				time.AfterFunc(time.Millisecond, cancel)
			}
			return nil
		}))
		err := m.acquire(ctx, tx, sqlBootstrap)
		cancel()
		require.ErrorIs(t, err, want)
	}
}

func TestPlanInputs(t *testing.T) {
	root := t.TempDir()
	m, _ := migrator(t, root, fstest.MapFS{"p/a.sql": {Data: []byte("SELECT 1")}})
	ops := []pkgDef{{Name: "p", Op: CmdInit, Files: []fileDef{{Name: "a.sql"}}}}
	embedded, err := m.inputDigest(ops)
	require.NoError(t, err)
	writeFile(t, root, "p/a.sql", "SELECT 1")
	disk, err := m.inputDigest(ops)
	require.NoError(t, err)
	require.NotEqual(t, embedded, disk)
	writeFile(t, root, "p/a.sql", "SELECT 2")
	require.Equal(t, "SELECT 1", string(ops[0].Files[0].data))
	changed, err := m.inputDigest(ops)
	require.NoError(t, err)
	require.NotEqual(t, disk, changed)
}
