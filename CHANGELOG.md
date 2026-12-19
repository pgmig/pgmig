# Changelog

## Unreleased

- Bundle pgmig-sql v0.35. Update older SQL cores with `init pgmig`.
- Use `init` for upgrades. Validate package order, dependencies and once
  checksums. Check removal hooks and reject `reinit pgmig` and destructive
  commands with disabled hooks.
- Plan and retry preflight locks, limit unexpected waits and support explicit
  tables and optional rehearsal files with `--mig.save-plan` and `--mig.use-plan`.
- Exercise upgrades, rollback and concurrent clients in the PostgreSQL 17 job.

## [v0.36.0](https://github.com/pgmig/pgmig/compare/v0.35.2...v0.36.0) — 2026-12-19

- Bundled pgmig-sql v0.34. Each installation of an embedded package records
  scripts loaded from disk in `pgmig.pkg_log.external_files`. Run
  `pgmig init pgmig` to update the SQL core.
- Adopted gitinfo v0.13.0. Manifests require a relative `package` and a
  `version`. Disk manifests override embedded ones. Disk-only packages can
  also obtain their version from Git without writing a manifest.
- Preserved nested SQL paths and stopped execution on file or SQL errors.
  The CLI returns a failure status for SQL errors and failed assertions.
- Changed the Go API to `New(logger, cfg, embedded)` and
  `Run(ctx, tx, command, packages) (bool, error)`. Use `--mig.root`,
  `--mig.info-file` and `--mig.gitbin` for source configuration.
- Moved to Go 1.26, go-kit/config v0.9.0, go-kit/slogger v0.18.0 and pgx v5.
  Added PostgreSQL integration tests and the `make build-all` target.

## [v0.35.2](https://github.com/pgmig/pgmig/compare/v0.35.1...v0.35.2) — 2025-12-10

- Updated dependencies and simplified CI checks.

## [v0.35.1](https://github.com/pgmig/pgmig/compare/v0.35.0...v0.35.1) — 2023-07-08

- Moved CI from Drone to GitHub Actions and updated Go dependencies.

## [v0.35.0](https://github.com/pgmig/pgmig/compare/v0.34.0...v0.35.0) — 2019-12-29

- Added embedded files and channel-based migration messages.

## [v0.34.0](https://github.com/pgmig/pgmig/compare/v0.33...v0.34.0) — 2019-12-24

- Added saved Git metadata for tests.

## [v0.33](https://github.com/pgmig/pgmig/compare/v0.32...v0.33) — 2019-12-20

- Switched drop and erase operations to package cleanup functions.

## [v0.32](https://github.com/pgmig/pgmig/compare/v0.31...v0.32) — 2019-12-18

- Added a test role and support for TAP output.

## [v0.31](https://github.com/pgmig/pgmig/compare/v0.30...v0.31) — 2019-12-12

- Added support for package version changes.

## [v0.30](https://github.com/pgmig/pgmig/compare/v0.20...v0.30) — 2019-12-08

- Added Git tags, repository information and database hooks.

## [v0.20](https://github.com/pgmig/pgmig/compare/v0.10...v0.20) — 2019-08-09

- Revised the migration model.

## [v0.10](https://github.com/pgmig/pgmig/tree/v0.10) — 2019-06-30

- Initial release.
