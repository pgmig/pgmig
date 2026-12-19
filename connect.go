package pgmig

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Connect opens a PostgreSQL connection with the migration notice handler.
func (mig *Migrator) Connect(ctx context.Context, dsn string) (*pgx.Conn, error) {
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	config.OnNotice = func(c *pgconn.PgConn, n *pgconn.Notice) {
		mig.ProcessNotice(n.Code, n.Message, n.Detail)
	}

	return pgx.ConnectConfig(ctx, config)
}
