# pgmig

[![Go Reference](https://pkg.go.dev/badge/github.com/pgmig/pgmig.svg)](https://pkg.go.dev/github.com/pgmig/pgmig)
[![GoTest](https://github.com/pgmig/pgmig/actions/workflows/go-test.yml/badge.svg)](https://github.com/pgmig/pgmig/actions/workflows/go-test.yml)

`pgmig` installs PostgreSQL packages from SQL files. The CLI bundles the
[pgmig SQL core v0.35](https://github.com/pgmig-sql/pgmig/tree/v0.35).
You can replace individual scripts or add new ones on disk while keeping
the rest of the package in the binary.

## Build

Use Go 1.26 or newer and Git. Build from a checkout with the SQL submodule.

```sh
git clone --recurse-submodules https://github.com/pgmig/pgmig.git
cd pgmig
make build
./pgmig --version
```

After switching revisions, run `git submodule update --init` before building.
The build generates `sql/pgmig/gitinfo.json` from the submodule and embeds the
package recursively. The CLI version and the SQL package version are independent.

## Install a package

Set the PostgreSQL connection with `PGHOST`, `PGPORT`, `PGUSER`, `PGDATABASE`
and other pgx connection variables, or pass `--dsn`. Start in a project
directory with the built `pgmig` on your PATH. The default SQL root is
`./sql`. Running from the source checkout will also pick up the local copy
of the SQL core.

```sh
pgmig init pgmig
mkdir -p sql/demo
printf '%s\n' 'CREATE TABLE IF NOT EXISTS items (id integer PRIMARY KEY)' > sql/demo/10_items.sql
printf '%s\n' '{"package":"demo","version":"v1.0"}' > sql/demo/gitinfo.json
pgmig --mig.listonly init demo
pgmig init demo
```

To upgrade the SQL core from v0.34 to v0.35, run `pgmig init pgmig` separately
before using the new CLI on application packages. Check for older files
in `sql/pgmig` that may shadow the embedded core.

| Command | Effect |
| --- | --- |
| `init` | Install or update packages in argument order. |
| `test` | Run `*.test.sql` and roll back. |
| `drop` | Remove packages in reverse order using their cleanup hooks. |
| `erase` | Also remove persistent data handled by package cleanup. |
| `reinit` | Explicitly rebuild isolated package schemas in one transaction. |

Pass flags before the command. `--mig.root=DIR` changes the disk root.
`--mig.listonly` lists scripts without connecting to PostgreSQL.
`--mig.nocommit` runs the operation and rolls it back. See the
[option reference](config.md) or run `pgmig --help`.

By default `init` matches `*.sql`, including tests. Use
`--mig.init='*.sql' --mig.init='!*.test.sql'` to exclude tests.
Scripts run in lexical order of their package-relative paths.
`*.new.sql` runs on first installation. `*.once.sql` runs once per
registered path. An SQL error stops the operation and rolls back the transaction.

## Updating packages

Use `init` for upgrades. List providers before consumers, including for
removal. The migrator checks the existing `pkg_require` declarations and
minimum versions for the batch. A requirement introduced by a script is
checked when it executes. The CLI commits the whole batch after its last
successful test. A failed statement or assertion rolls back the batch.

The [orders example](testdata/upgrade) uses the following sequence.

```sh
pgmig --mig.root=testdata/upgrade/v1 init orders consumer
pgmig --mig.root=testdata/upgrade/v2 init orders consumer
pgmig --mig.root=testdata/upgrade/v2 init orders consumer
```

Keep repeatable code in ordinary SQL files with `CREATE OR REPLACE`.
Use a **new** `*.once.sql` for each permanent change to `pers`, including
data, types, constraints, defaults, triggers and indexes. This is a package
authoring rule. The migrator does not parse or sandbox arbitrary SQL.
For example, [28.once.sql](testdata/upgrade/v2/orders/28.once.sql) drops
the old integer overload and dependent view with `RESTRICT`, adds a column
and backfills it. A later file installs the bigint function and view.
The text overload survives. Deleting a file leaves existing objects intact.
Retain any helper needed by a historical migration until a fresh install
has run that migration.

The path and checksum of a successful once script survive `drop`. Changing
its bytes, even via a local override, aborts the operation. A renamed script
has a new identity. A `*.new.sql` script runs whenever the package has no
installed version, including after `drop` and during `reinit`.

### Removal

* `drop` checks consumers and catalog dependencies before cleanup. The
  default path drops schema objects with `RESTRICT`, then the empty schema.
  For example, a foreign key from `pers.orders` to `orders.states` blocks
  removal. Retire it explicitly in a new migration before removing the provider.
* `reinit` is a maintenance command for disposable, isolated schemas.
  It removes **all** objects in those schemas, including unrelated ones.
  There is no automatic fallback to this command. Use `init pgmig` for the core.
* `erase` clears the package's once history and passes true to its
  `cleanup(boolean)` hook. Without that hook, application data in `pers`
  stays in place. `drop` passes false. Custom SQL can change unrelated
  objects or have external effects. Review it before running either command.
  Destructive operations require hooks.
* `drop pgmig` refuses to discard once history. **`erase pgmig` removes the
  entire pers schema**, including data remaining after previous drops.
  Remove dependent packages first. The v0.34 manual FK and default records
  are retained for inspection and block removal until explicitly reconciled.
  The hooks no longer execute their SQL against `wsd`.

## Locks and rehearsals

For hooked migrations, pgmig serializes attempts with a transaction advisory
lock. For removal the core also plans table locks, including referenced FK
tables. To cover additional tables touched by custom SQL, repeat
`--mig.lock=pers.orders` with schema-qualified names. Each adds
`ACCESS EXCLUSIVE`. An ordinary function update takes no blanket lock on
`pers`. The core merges modes, acquires tables in OID order with `NOWAIT`
and rechecks the plan. A failed attempt releases the locks it acquired.
Logs include the attempt, target, requested mode, SQLSTATE and visible holders.

Defaults allow five attempts spaced 100 ms apart, with a five-second
acquisition budget. An unexpected lock wait during SQL execution times out
after one second. Only preflight conflicts are retried. See [config.md](config.md)
for the four settings. Successful locks last until the caller ends the transaction.

For arbitrary SQL, first create an isolated physical copy including WAL
and all tablespaces. Use the same database name, role, server version,
variables, package order and SQL sources on both servers.

```sh
PGHOST=/path/to/clone pgmig --mig.save-plan=orders.json init orders consumer
PGHOST=/path/to/live  pgmig --mig.use-plan=orders.json init orders consumer
```

Saving creates a private file before the caller commits. Use a new filename
and keep it only after a successful rehearsal. Treat the file as trusted input.
The JSON contains table OIDs, names, observed modes and hashes of selected
inputs and schema metadata. It contains no SQL text, DSN or variable values.
Use rejects changed inputs, schema fingerprints or table identities.
Observations cover existing ordinary and partitioned tables after each file
and at the end. Branches dependent on data, transient locks released within
a file, new tables and locks on other object kinds can escape the forecast.
Preflight checks and the per-wait timeout still apply.

## Local overrides and history

For a bundled package, the file at `sql/<package>/<path>` takes precedence
over the same path in the binary. Extra scripts also run. For example, to try
a new script against the bundled core in a development database:

```sh
mkdir -p sql/pgmig/custom
printf '%s\n' 'SELECT 1' > sql/pgmig/custom/90_patch.sql
pgmig init pgmig
```

Inspect the history with the following query.

```sql
SELECT id, code, version, external_files
FROM pgmig.pkg_log
WHERE code = 'pgmig' AND op = 'init'
ORDER BY id;
```

The latest row includes `{custom/90_patch.sql}`. Remove the local file and
run `init` again to get a new row with `{}`. Earlier rows keep their lists.
The log records the source of executed SQL files, including byte-identical
replacements. Skipped scripts, metadata files and packages available only on
disk contribute no paths. `--mig.nohooks` skips package logging.

## Package identity

[gitinfo](https://github.com/pgmig/gitinfo/tree/v0.13.0) reads the disk
manifest first, then the embedded manifest. Only disk-only packages without
a manifest use Git at runtime. Git may find a repository above the SQL root.
Outside a Git repository or without Git, supply a valid `gitinfo.json`.
The `package` must match the relative package path and `version` must be
nonempty. Invalid metadata stops installation. Runtime lookup writes no files.

## Go API

Use `config.Defaults(pgmig.Config{Root: "sql"})` from
`github.com/LeKovr/go-kit/config` to populate the default masks and hook names.
Pass the resulting configuration to `pgmig.New(logger, cfg, embedded)`.
The `fs.FS` starts at the directory containing the packages. Pass `nil`
for disk-only operation. Drain `MessageChan` while the migrator runs.
Call `mig.Run(ctx, tx, command, packages)` and commit only if the returned
boolean is true and the error is nil. The caller owns the transaction.

## Checks

`make build-all` generates the SQL manifest, runs vet, golint, golangci-lint,
race-enabled tests and builds the CLI. Set `TEST_DSN_PG` to a disposable
PostgreSQL database to include integration tests. See [AGENTS.md](AGENTS.md)
for tool versions and [CHANGELOG.md](CHANGELOG.md) for release history.

Run `bash testdata/upgrade/run.sh ./pgmig` with PostgreSQL 17 client tools,
a disposable server and a role allowed to create databases. It compares
schema dumps, tests concurrent sessions and upgrades the v0.34 Git tag.
The [benchmark](testdata/upgrade/bench/run.sh) also needs Python 3.
The optional [clone test](testdata/upgrade/btrfs.sh) requires Linux, a
private Btrfs directory, Docker and a local `postgres:17-alpine` image.

[Apache License 2.0](LICENSE)
