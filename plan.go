package pgmig

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

type tableLock struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	Mode string `json:"mode"`
}

type lockPlan struct {
	Inputs string      `json:"inputs_sha256"`
	Schema string      `json:"schema_sha256"`
	Locks  []tableLock `json:"locks"`
}

type observation struct {
	lockPlan
	tables map[uint32]string
	seen   map[tableLock]bool
}

func schemaDigest(ctx context.Context, tx pgx.Tx) (string, error) {
	var result string
	err := tx.QueryRow(ctx, "SELECT pgmig.pkg_schema_digest()").Scan(&result)
	return result, err
}

// Freeze selected bytes before comparing them with the rehearsal. No paths
// outside the package, script contents, credentials or variables enter JSON.
func (mig *Migrator) inputDigest(ops []pkgDef) (string, error) {
	h := sha256.New()
	enc := json.NewEncoder(h)
	cfg := *mig.Config
	cfg.Root, cfg.GitBin, cfg.SavePlan, cfg.UsePlan, cfg.NoCommit = "", "", "", "", false
	if err := enc.Encode(cfg); err != nil {
		return "", err
	}
	for _, pkg := range ops {
		if err := enc.Encode([]string{pkg.Op, pkg.Name, pkg.info.Version, pkg.info.Repository}); err != nil {
			return "", err
		}
		for i := range pkg.Files {
			file := &pkg.Files[i]
			if err := mig.loadFile(pkg.Name, file); err != nil {
				return "", fmt.Errorf("%s/%s: %w", pkg.Name, file.Name, err)
			}
			if err := enc.Encode([]any{file.Name, file.disk, file.IfNewPkg, file.IfNewFile, sha256.Sum256(file.data)}); err != nil {
				return "", err
			}
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (mig *Migrator) preparePlan(ctx context.Context, tx pgx.Tx, ops []pkgDef) ([]tableLock, error) {
	inputs, err := mig.inputDigest(ops)
	if err != nil {
		return nil, err
	}
	state, err := schemaDigest(ctx, tx)
	if err != nil {
		return nil, err
	}
	o := &observation{lockPlan: lockPlan{Inputs: inputs, Schema: state, Locks: []tableLock{}}}
	mig.observation = o
	if name := mig.Config.UsePlan; name != "" {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var plan lockPlan
		if err = json.Unmarshal(data, &plan); err != nil {
			return nil, err
		}
		if inputs != plan.Inputs || state != plan.Schema || plan.Locks == nil {
			return nil, errors.New("stale lock plan: migration inputs or schema differ")
		}
		return plan.Locks, nil
	}
	o.tables = map[uint32]string{}
	o.seen = map[tableLock]bool{}
	rows, err := tx.Query(ctx, `SELECT c.oid,format('%I.%I',n.nspname,c.relname)
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE c.relkind IN ('r','p') AND n.nspname !~ '^pg_' AND n.nspname<>'information_schema'`)
	if err != nil {
		return nil, err
	}
	var id uint32
	var name string
	_, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error { o.tables[id] = name; return nil })
	return nil, err
}

func (mig *Migrator) observe(ctx context.Context, tx pgx.Tx) error {
	o := mig.observation
	if o == nil || o.tables == nil {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT relation,upper(regexp_replace(replace(mode,'Lock',''),'([a-z])([A-Z])','\1 \2','g'))
 FROM pg_catalog.pg_locks WHERE pid=pg_backend_pid() AND granted AND locktype='relation'
 AND database=(SELECT oid FROM pg_catalog.pg_database WHERE datname=current_database())`)
	if err != nil {
		return err
	}
	var l tableLock
	_, err = pgx.ForEachRow(rows, []any{&l.ID, &l.Mode}, func() error {
		if l.Name = o.tables[l.ID]; l.Name != "" && !o.seen[l] {
			o.seen[l] = true
			o.Locks = append(o.Locks, l)
		}
		return nil
	})
	return err
}

func (o *observation) save(name string) error {
	slices.SortFunc(o.Locks, func(a, b tableLock) int {
		if a.ID == b.ID {
			return strings.Compare(a.Mode, b.Mode)
		}
		if a.ID < b.ID {
			return -1
		}
		return 1
	})
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	return errors.Join(enc.Encode(o.lockPlan), f.Close())
}
