# pgmig

[![Go Reference](https://pkg.go.dev/badge/github.com/pgmig/pgmig.svg)](https://pkg.go.dev/github.com/pgmig/pgmig)
[![GoTest](https://github.com/pgmig/pgmig/actions/workflows/go-test.yml/badge.svg)](https://github.com/pgmig/pgmig/actions/workflows/go-test.yml)

`pgmig` installs PostgreSQL packages from SQL files. The CLI bundles the
[pgmig SQL core](https://github.com/pgmig-sql/pgmig/tree/v0.34).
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

Run `pgmig init pgmig` to update an existing core to v0.34 before loading
local overrides. Check that an older `sql/pgmig` directory is not shadowing
the bundled core.

| Command | Effect |
| --- | --- |
| `init` | Install or update packages in argument order. |
| `test` | Run `*.test.sql` and roll back. |
| `drop` | Remove packages in reverse order using their cleanup hooks. |
| `erase` | Also remove persistent data handled by package cleanup. |
| `reinit` | Run `drop` followed by `init` in one transaction. |

Pass flags before the command. `--mig.root=DIR` changes the disk root.
`--mig.listonly` lists scripts without connecting to PostgreSQL.
`--mig.nocommit` runs the operation and rolls it back. See the
[option reference](config.md) or run `pgmig --help`.

By default `init` matches `*.sql`, including tests. Use
`--mig.init='*.sql' --mig.init='!*.test.sql'` to exclude tests.
Scripts run in lexical order of their package-relative paths.
`*.new.sql` runs on first installation. `*.once.sql` runs once per
registered path. An SQL error stops the operation and rolls back the transaction.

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

[Apache License 2.0](LICENSE)
