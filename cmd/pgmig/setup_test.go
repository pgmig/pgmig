package main_test

import (
	"testing"

	"github.com/LeKovr/go-kit/config"
	"github.com/stretchr/testify/require"

	cmd "github.com/pgmig/pgmig/cmd/pgmig"
)

func TestConfigOpen(t *testing.T) {
	var cfg cmd.Config
	err := config.Open(&cfg, "--debug", "--dsn", "postgres://jack:secret@localhost/mydb", "init", "a", "b")
	require.NoError(t, err)
	require.True(t, cfg.Logger.Debug)
	require.Equal(t, "postgres://jack:secret@localhost/mydb", cfg.DSN)
	require.Equal(t, "init", cfg.Args.Command)
	require.Equal(t, []string{"a", "b"}, cfg.Args.Packages)
	// defaults from go-flags tags
	require.Equal(t, "pgmig.var.", cfg.Mig.VarsPrefix)
	require.Equal(t, []string{"*.sql"}, cfg.Mig.InitIncludes)
	require.Equal(t, "gitinfo.json", cfg.Mig.InfoFile)
}
