package pgmig

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Connect makes connect to DB and returns ins handle
func (mig *Migrator) Connect(ctx context.Context, dsn string) (*pgx.Conn, error) {
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	//	config.Logger = logrusadapter.NewLogger(l)
	config.OnNotice = func(c *pgconn.PgConn, n *pgconn.Notice) {
		mig.ProcessNotice(n.Code, n.Message, n.Detail)
	}

	// pgx v5 has no statement cache for a single connection, so `reinit pgmig` works as expected
	return pgx.ConnectConfig(ctx, config)
}
