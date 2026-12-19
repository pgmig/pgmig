package pgmig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	sqlTimeout = "SELECT set_config('lock_timeout',$1,true)"
	sqlAcquire = "SELECT pgmig.pkg_acquire($1,$2,$3)"
	sqlOrder   = "SELECT pgmig.pkg_check_order($1,$2,$3)"
	// Also serialise first installation and upgrades from cores without pkg_acquire.
	sqlBootstrap = "SELECT CASE WHEN NOT pg_try_advisory_xact_lock(1885826409,1) THEN 'target=pgmig mode=advisory' END"
)

func (mig *Migrator) prepare(ctx context.Context, tx pgx.Tx, command string, names []string, ops []pkgDef) error {
	cfg := mig.Config
	forecast := cfg.SavePlan != "" || cfg.UsePlan != ""
	manual := len(cfg.LockTables) > 0
	if cfg.SavePlan != "" && cfg.UsePlan != "" {
		return errors.New("choose either save-plan or use-plan")
	}
	if command == CmdTest || cfg.NoHooks {
		if forecast || manual {
			return errors.New("lock plans require package operations with hooks")
		}
		return nil
	}
	var versions []string
	for i := range ops {
		pkg := &ops[i]
		if pkg.Op != CmdInit {
			continue
		}
		info, embedded, err := mig.sources.metadata(ctx, pkg.Name)
		if err != nil {
			return fmt.Errorf("metadata for %s: %w", pkg.Name, err)
		}
		pkg.info, pkg.embedded = info, embedded
		versions = append(versions, info.Version)
	}
	bootstrap := command == CmdInit && names[0] == CorePackage && (!mig.installed || len(names) == 1)
	if bootstrap || !mig.installed {
		if forecast || manual {
			return errors.New("install the core separately before using a lock plan")
		}
		if !bootstrap {
			return errors.New("install the SQL core first with init pgmig")
		}
	}
	if cfg.LockAttempts < 1 || cfg.LockDelay < 0 || cfg.LockBudget <= 0 || cfg.LockTimeout < time.Millisecond {
		return errors.New("invalid lock settings: require positive attempts and budget, nonnegative delay and timeout >= 1ms")
	}
	if _, err := tx.Exec(ctx, sqlTimeout, fmt.Sprintf("%dms", cfg.LockTimeout.Milliseconds())); err != nil {
		return err
	}
	if bootstrap {
		return mig.acquire(ctx, tx, sqlBootstrap)
	}
	extra := []tableLock{}
	for _, name := range cfg.LockTables {
		var l tableLock
		err := tx.QueryRow(ctx, `SELECT c.oid,format('%I.%I',n.nspname,c.relname)
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE c.oid=to_regclass($1) AND c.relkind IN ('r','p') AND cardinality(parse_ident($1))=2`, name).Scan(&l.ID, &l.Name)
		if err != nil {
			return fmt.Errorf("lock table %q: %w", name, err)
		}
		l.Mode = "ACCESS EXCLUSIVE"
		extra = append(extra, l)
	}
	if forecast {
		locks, err := mig.preparePlan(ctx, tx, ops)
		if err != nil {
			return err
		}
		extra = append(extra, locks...)
	}
	data, err := json.Marshal(extra)
	if err != nil {
		return err
	}
	if err = mig.acquire(ctx, tx, sqlAcquire, names, command, data); err != nil {
		return err
	}
	if forecast {
		state, err := schemaDigest(ctx, tx)
		if err != nil {
			return err
		}
		if state != mig.observation.Schema {
			return errors.New("schema changed during preflight")
		}
	}
	_, err = tx.Exec(ctx, sqlOrder, names, versions, command)
	return err
}

func (mig *Migrator) acquire(ctx context.Context, tx pgx.Tx, query string, args ...any) error {
	cfg := mig.Config
	ctx, cancel := context.WithTimeout(ctx, cfg.LockBudget)
	defer cancel()
	for attempt := 1; ; attempt++ {
		var conflict *string
		if err := tx.QueryRow(ctx, query, args...).Scan(&conflict); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == "42883" {
				return fmt.Errorf("update the SQL core with init pgmig: %w", err)
			}
			return err
		}
		if conflict == nil {
			return nil
		}
		mig.Log.Warn("Lock conflict", "attempt", attempt, "sqlstate", "55P03", "detail", *conflict)
		if attempt >= cfg.LockAttempts {
			return fmt.Errorf("lock attempts exhausted: %s (55P03)", *conflict)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(cfg.LockDelay):
		}
	}
}
