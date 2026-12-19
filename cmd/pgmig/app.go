package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"

	"github.com/LeKovr/go-kit/config"
	"github.com/LeKovr/go-kit/slogger"
	"github.com/jackc/pgx/v5"

	"github.com/pgmig/pgmig"
	"github.com/pgmig/pgmig/sql"
)

// Config holds the command line options.
type Config struct {
	config.EnableShowVersion
	config.EnableConfigDefGen
	config.EnableConfigDump

	Logger slogger.Config `group:"Logging Options"`
	DSN    string         `long:"dsn" description:"PostgreSQL connection string (defaults to PG* variables)"`
	Args   struct {
		//nolint:staticcheck // go-flags accepts repeated choice tags.
		Command  string   `choice:"init" choice:"test" choice:"drop" choice:"erase" choice:"reinit" description:"Migration operation"`
		Packages []string `description:"Package paths relative to the SQL root, in installation order"`
	} `positional-args:"yes"`
	Mig pgmig.Config `group:"Migrator Options" namespace:"mig"`
}

// Set by make build.
var version = "0.0-dev"

// Run releases all resources before passing the exit code to exitFunc.
func Run(ctx context.Context, exitFunc func(int)) {
	config.Close(run(ctx, os.Args[1:]), exitFunc)
}

func run(ctx context.Context, args []string) (err error) {
	config.SetApplicationVersion("pgmig", version)
	var cfg Config
	if err := config.Open(&cfg, args...); err != nil {
		return err
	}
	if cfg.Args.Command == "" || len(cfg.Args.Packages) == 0 {
		return errors.New("specify an operation and at least one package")
	}
	if err := slogger.Setup(cfg.Logger, nil); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, slogger.Close()) }()

	mig := pgmig.New(slog.Default(), cfg.Mig, sql.New())
	if cfg.Mig.ListOnly {
		_, err := mig.Run(ctx, nil, cfg.Args.Command, cfg.Args.Packages)
		return err
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go mig.PrintMessages(&wg)
	defer func() {
		close(mig.MessageChan)
		wg.Wait()
	}()

	db, err := mig.Connect(ctx, cfg.DSN)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close(context.WithoutCancel(ctx))) }()
	return migrate(ctx, db, mig, cfg.Args.Command, cfg.Args.Packages)
}

func migrate(ctx context.Context, db *pgx.Conn, mig *pgmig.Migrator, command string, packages []string) (err error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if e := tx.Rollback(context.WithoutCancel(ctx)); !errors.Is(e, pgx.ErrTxClosed) {
			err = errors.Join(err, e)
		}
	}()

	commit, err := mig.Run(ctx, tx, command, packages)
	if err != nil || !commit {
		return err
	}
	return tx.Commit(ctx)
}
