package main

import (
	"context"
	"os"
	"testing"

	"github.com/LeKovr/go-kit/config"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func TestRun(t *testing.T) {
	original := os.Args
	t.Cleanup(func() { os.Args = original })
	for _, tt := range []struct {
		name string
		args []string
		code int
	}{
		{"help", []string{"-h"}, config.ExitHelp},
		{"version", []string{"--version"}, config.ExitNormal},
		{"bad option", []string{"-0"}, config.ExitBadArgs},
		{"no command", nil, config.ExitError},
		{"missing packages", []string{"init"}, config.ExitError},
		{"no DB for list", []string{"--dsn=bad", "--mig.listonly", "init", "pgmig"}, config.ExitNormal},
		{"invalid path", []string{"--mig.listonly", "init", "../pgmig"}, config.ExitError},
		{"invalid DSN", []string{"--dsn=bad", "init", "pgmig"}, config.ExitError},
		{"logger error", []string{"--dest=" + t.TempDir(), "init", "pgmig"}, config.ExitError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			os.Args = append([]string{"pgmig"}, tt.args...)
			var codes []int
			Run(t.Context(), func(code int) { codes = append(codes, code) })
			require.Equal(t, []int{tt.code}, codes)
		})
	}
}

func TestCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, run(ctx, []string{"--mig.listonly", "init", "pgmig"}), context.Canceled)
}

func TestRunPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DSN_PG")
	if dsn == "" {
		t.Skip("set TEST_DSN_PG for PostgreSQL tests")
	}
	root := t.TempDir()
	require.NoError(t, os.Mkdir(root+"/p", 0755))
	args := []string{"--dsn=" + dsn, "--mig.nohooks", "--mig.root=" + root, "init", "p"}
	require.NoError(t, os.WriteFile(root+"/p/01.sql", []byte("SELECT 1"), 0644))
	require.NoError(t, run(t.Context(), args))
	require.NoError(t, run(t.Context(), append([]string{"--mig.nocommit"}, args...)))
	require.NoError(t, os.WriteFile(root+"/p/01.sql", []byte("SELECT 1/0"), 0644))
	require.ErrorContains(t, run(t.Context(), args), "01.sql")

	// A connection closed before BEGIN must fail before executing any SQL.
	db, err := pgx.Connect(t.Context(), dsn)
	require.NoError(t, err)
	require.NoError(t, db.Close(t.Context()))
	require.Error(t, migrate(t.Context(), db, nil, "init", []string{"p"}))
}
