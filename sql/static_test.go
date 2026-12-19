package sql_test

import (
	"io/fs"
	"testing"

	"github.com/pgmig/gitinfo"
	"github.com/pgmig/pgmig/sql"
	"github.com/stretchr/testify/require"
)

func TestEmbedded(t *testing.T) {
	files := sql.New()
	info, err := (gitinfo.Config{}).Read(files, "pgmig")
	require.NoError(t, err, "generate the submodule manifest with make gen-sql")
	require.Equal(t, "v0.35", info.Version)
	ddl, err := fs.ReadFile(files, "pgmig/50_pkg.sql")
	require.NoError(t, err)
	require.Contains(t, string(ddl), "FUNCTION pkg_log_external_files(")
}
