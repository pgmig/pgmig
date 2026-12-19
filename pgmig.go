// Package pgmig loads PostgreSQL migration packages from disk and embedded files.
package pgmig

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mattn/go-isatty"

	"github.com/pgmig/gitinfo"
)

// Config holds all config vars
type Config struct {
	Vars       map[string]string `long:"var" description:"Transaction variable(s)"`
	VarsPrefix string            `long:"var_prefix" default:"pgmig.var." description:"Transaction variable(s) prefix"`
	NoCommit   bool              `long:"nocommit" description:"Do not commit work"`
	ListOnly   bool              `long:"listonly" description:"Show file list and exit"`

	LockAttempts int           `long:"lock-attempts" default:"5" description:"Maximum preflight attempts"`
	LockDelay    time.Duration `long:"lock-delay" default:"100ms" description:"Pause after a lock conflict"`
	LockBudget   time.Duration `long:"lock-budget" default:"5s" description:"Total time allowed for preflight locks"`
	LockTimeout  time.Duration `long:"lock-timeout" default:"1s" description:"PostgreSQL timeout for individual lock waits"`
	LockTables   []string      `long:"lock" description:"Prelock a schema-qualified table in ACCESS EXCLUSIVE mode (repeatable)"`
	SavePlan     string        `long:"save-plan" description:"Record observed table locks on a rehearsal database in a new JSON file"`
	UsePlan      string        `long:"use-plan" description:"Validate and prelock tables from a rehearsal JSON file"`

	NoHooks    bool   `long:"nohooks" description:"Do not call before/after hooks"`
	HookBefore string `long:"hook_before" default:"pkg_op_before" description:"Function called before a package operation"`
	HookAfter  string `long:"hook_after" default:"pkg_op_after" description:"Function called after each package operation"`

	PkgVersion string `long:"pkg_version" default:"pkg_version" description:"Func for fetching installed package version"`

	ScriptProtected string `long:"script_protected" default:"script_protected" description:"Func for fetching md5 of protected script"`
	ScriptProtect   string `long:"script_protect" default:"script_protect" description:"Func for saving md5 of protected script"`

	InitIncludes []string `long:"init" default:"*.sql" description:"File masks for init command"`
	TestIncludes []string `long:"test" default:"*.test.sql" description:"File masks for test command"`
	NewIncludes  []string `long:"new" default:"*.new.sql" description:"File masks loaded on init if package is new"`
	OnceIncludes []string `long:"once" default:"*.once.sql" description:"File masks loaded once on init"`

	Root     string `long:"root" default:"sql" description:"Directory containing SQL packages"`
	InfoFile string `long:"info-file" default:"gitinfo.json" description:"Package metadata filename"`
	GitBin   string `long:"gitbin" default:"git" description:"Git executable for packages without metadata"`
}

// Migrator holds service data
type Migrator struct {
	Config      *Config
	sources     sources
	observation *observation
	Log         *slog.Logger

	IsTerminal  bool
	doRollback  bool
	installed   bool
	commitLock  sync.RWMutex
	cur         int
	cnt         int
	MessageChan chan any
}

const (
	// CmdInit holds name of init command
	CmdInit = "init"
	// CmdTest holds name of test command
	CmdTest = "test"
	// CmdDrop  holds name of drop command
	CmdDrop = "drop"
	// CmdErase holds name of erase command
	CmdErase = "erase"
	// CmdReInit holds name of reinit (drop+init) command
	CmdReInit = "reinit"

	// CorePackage is the name of pgmig core package
	CorePackage = "pgmig"
	// CoreTable is the name of table inside core package(scheme) which must exist if pgmig is installed already
	CoreTable = "pkg"
	// CorePrefix is the name of var which holds PG variable names prefix
	CorePrefix = "pgmig.prefix"

	pgStatusTestCount = "01998"
	pgStatusTestOk    = "01999"
	pgStatusTestFail  = "02999"

	// SQLPgMigExists is a query to check pgmig.pkg table presence
	SQLPgMigExists = "SELECT true FROM information_schema.tables WHERE table_schema = $1 AND table_name = $2"
	// SQLPgMigVar gets Pg config var
	SQLPgMigVar = "SELECT current_setting($1, true)"
	// SQLSetVar sets Pg config var
	SQLSetVar = "SELECT set_config($1 || $2, $3, true)"
	// SQLPkgVersion is a query for installed package version
	SQLPkgVersion = "SELECT %s.%s($1)"
	// SQLPkgOp called before and after running an op
	SQLPkgOp = "SELECT %s.%s(a_op => $1, a_code => $2, a_version => $3, a_repo => $4)"
	// SQLLogExternalFiles records the paths for the current installation.
	SQLLogExternalFiles = "SELECT pgmig.pkg_log_external_files($1, $2)"
	// SQLScriptProtected checks if file registered in db
	SQLScriptProtected = "SELECT %s.%s(a_pkg => $1, a_file => $2)"
	// SQLScriptProtect registers file in db
	SQLScriptProtect = "SELECT %s.%s(a_pkg => $1, a_file => $2, a_md5 => $3)"
)

// New overlays the packages under cfg.Root on embedded. Pass nil for disk only.
func New(log *slog.Logger, cfg Config, embedded fs.FS) *Migrator {
	return &Migrator{
		Config: &cfg, Log: log, sources: newSources(cfg, embedded),
		IsTerminal:  isatty.IsTerminal(os.Stdout.Fd()),
		MessageChan: make(chan any),
	}
}

type fileDef struct {
	Name      string
	IfNewPkg  bool
	IfNewFile bool
	data      []byte
	disk      bool
}

type pkgDef struct {
	Name     string
	Op       string
	Files    []fileDef
	info     gitinfo.Info
	embedded bool
}

// Run executes packages in tx and reports whether the caller should commit.
// ListOnly needs no transaction. Consume MessageChan while Run is active.
func (mig *Migrator) Run(ctx context.Context, tx pgx.Tx, command string, packages []string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	cfg := mig.Config
	mig.observation = nil
	var ops []pkgDef
	switch command {
	case CmdInit, CmdTest, CmdDrop, CmdErase, CmdReInit:
	default:
		return false, fmt.Errorf("unknown command %q", command)
	}
	seen := make(map[string]bool)
	for _, name := range packages {
		if len(name) > 63 || name == "pers" || name == "public" || strings.HasPrefix(name, "pg_") {
			return false, fmt.Errorf("invalid or reserved package name %q", name)
		}
		if name == CorePackage && command == CmdReInit {
			return false, errors.New("cannot reinit the core, use init pgmig")
		}
		if seen[name] {
			return false, fmt.Errorf("duplicate package %q", name)
		}
		seen[name] = true
		if name == "." || !fs.ValidPath(name) || strings.Contains(name, `\`) {
			return false, fmt.Errorf("invalid package path %q", name)
		}
	}
	if command == CmdDrop || command == CmdErase || command == CmdReInit {
		if cfg.NoHooks {
			return false, fmt.Errorf("%s requires package hooks", command)
		}
		op := command
		if command == CmdReInit {
			op = CmdDrop
		}
		for _, name := range slices.Backward(packages) {
			ops = append(ops, pkgDef{Name: name, Op: op})
		}
	}
	if command == CmdInit || command == CmdReInit || command == CmdTest {
		for _, name := range packages {
			pkg, err := mig.lookupFiles(name, command == CmdTest)
			if err != nil {
				return false, err
			}
			if len(pkg.Files) == 0 {
				if command != CmdTest {
					return false, fmt.Errorf("no init files for %s", name)
				}
				mig.Log.Info("No files found", "package", name)
				continue
			}
			ops = append(ops, pkg)
		}
	}
	if cfg.ListOnly {
		for _, pkg := range ops {
			fmt.Println(pkg.Op, pkg.Name)
			for _, file := range pkg.Files {
				fmt.Println(path.Join(pkg.Name, file.Name))
			}
		}
		return false, nil
	}
	if len(ops) == 0 {
		return false, nil
	}
	mig.setNoCommit(false)
	mig.installed = false
	if err := queryValue(ctx, tx, &mig.installed, SQLPgMigExists, CorePackage, CoreTable); err != nil {
		return false, fmt.Errorf("check pgmig: %w", err)
	}
	mig.MessageChan <- &Status{Exists: mig.installed}
	if err := mig.prepare(ctx, tx, command, packages, ops); err != nil {
		return false, err
	}
	if len(cfg.Vars) > 0 {
		if err := mig.setVars(ctx, tx); err != nil {
			return false, err
		}
	}
	for _, pkg := range ops {
		if err := mig.execPackage(ctx, tx, pkg); err != nil {
			return false, fmt.Errorf("%s %s: %w", pkg.Op, pkg.Name, err)
		}
	}
	if mig.noCommit() {
		return false, errors.New("SQL assertions failed")
	}
	// A newly introduced pkg_require can refer to the old version of a
	// provider scheduled later. Check these new edges before committing.
	if !cfg.NoHooks && len(packages) > 1 && (command == CmdInit || command == CmdReInit) {
		if _, err := tx.Exec(ctx, sqlOrder, packages, []string{}, CmdInit); err != nil {
			return false, err
		}
	}
	if err := mig.observe(ctx, tx); err != nil {
		return false, err
	}
	if cfg.SavePlan != "" {
		if err := mig.observation.save(cfg.SavePlan); err != nil {
			return false, err
		}
	}
	return !cfg.NoCommit && command != CmdTest, nil
}

func (mig *Migrator) execPackage(ctx context.Context, tx pgx.Tx, pkg pkgDef) error {
	mig.MessageChan <- &Op{Pkg: pkg.Name, Op: pkg.Op}
	var version string
	cfg := mig.Config
	if mig.installed {
		if err := queryValue(ctx, tx, &version, fmt.Sprintf(SQLPkgVersion, CorePackage, cfg.PkgVersion), pkg.Name); err != nil {
			return err
		}
		if version != "" {
			mig.MessageChan <- &Version{Version: version}
		}
	}

	hooks := !cfg.NoHooks && pkg.Op != CmdTest
	info := pkg.info
	// The enum argument gets a new OID when the core is installed again
	// on this connection. A cached statement would still bind the old OID.
	hook := func(name string) error {
		_, err := tx.Exec(ctx, fmt.Sprintf(SQLPkgOp, CorePackage, name), pgx.QueryExecModeExec, pkg.Op, pkg.Name, info.Version, info.Repository)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}
	if hooks && pkg.Op == CmdInit {
		mig.MessageChan <- &NewVersion{Version: info.Version, Repo: info.Repository}
	}
	bootstrap := pkg.Op == CmdInit && pkg.Name == CorePackage && version == ""
	if hooks && !bootstrap {
		if err := hook(cfg.HookBefore); err != nil {
			return err
		}
	}

	var external []string
	for _, file := range pkg.Files {
		if file.IfNewPkg && version != "" {
			continue
		}
		fromDisk, err := mig.execFile(ctx, tx, pkg.Name, file)
		if err != nil {
			return fmt.Errorf("%s: %w", file.Name, err)
		}
		if err := mig.observe(ctx, tx); err != nil {
			return err
		}
		if pkg.embedded && fromDisk {
			external = append(external, file.Name)
		}
	}
	if !hooks {
		return nil
	}
	if err := hook(cfg.HookAfter); err != nil {
		return err
	}
	if pkg.Name == CorePackage {
		mig.installed = pkg.Op == CmdInit
	}
	// The first core installation creates the log row in the after hook.
	if len(external) > 0 {
		if _, err := tx.Exec(ctx, SQLLogExternalFiles, pkg.Name, external); err != nil {
			return fmt.Errorf("record external files: %w", err)
		}
	}
	return nil
}

func (mig *Migrator) loadFile(pkg string, file *fileDef) error {
	fh, err := mig.sources.Open(path.Join(pkg, file.Name))
	if err != nil {
		return err
	}
	file.data, err = io.ReadAll(fh)
	_, file.disk = fh.(externalFile)
	return errors.Join(err, fh.Close())
}

// execFile reports a disk override only after the SQL ran successfully.
func (mig *Migrator) execFile(ctx context.Context, tx pgx.Tx, pkg string, file fileDef) (bool, error) {
	if file.data == nil {
		if err := mig.loadFile(pkg, &file); err != nil {
			return false, err
		}
	}
	data := file.data
	if file.IfNewFile {
		var old *string
		cfg := mig.Config
		if err := queryValue(ctx, tx, &old, fmt.Sprintf(SQLScriptProtected, CorePackage, cfg.ScriptProtected), pkg, file.Name); err != nil {
			return false, fmt.Errorf("check protected script: %w", err)
		}
		sum := fmt.Sprintf("%x", md5.Sum(data))
		if old != nil {
			if *old != sum {
				return false, errors.New("protected script changed, add a new once script")
			}
			return false, nil
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(SQLScriptProtect, CorePackage, cfg.ScriptProtect), pkg, file.Name, sum); err != nil {
			return false, fmt.Errorf("protect script: %w", err)
		}
	}
	mig.MessageChan <- &RunFile{Name: file.Name}
	query := string(data)
	if _, err := tx.Exec(ctx, query); err != nil {
		if e, ok := errors.AsType[*pgconn.PgError](err); ok {
			e.File = file.Name
			pos := max(0, int(e.Position)-1)
			chars := []rune(query)
			e.Line = int32(strings.Count(string(chars[:min(pos, len(chars))]), "\n") + 1)
			mig.MessageChan <- e
		}
		return false, err
	}
	return file.disk, nil
}

func matches(masks []string, name string) (bool, error) {
	matched := false
	for _, mask := range masks {
		pattern, exclude := strings.CutPrefix(mask, "!")
		ok, err := path.Match(pattern, name)
		if err != nil {
			return false, err
		}
		if ok && exclude {
			return false, nil
		}
		matched = matched || ok
	}
	return matched, nil
}

func (mig *Migrator) lookupFiles(name string, test bool) (pkgDef, error) {
	pkg := pkgDef{Name: name, Op: CmdInit}
	cfg := mig.Config
	masks := cfg.InitIncludes
	if test {
		masks, pkg.Op = cfg.TestIncludes, CmdTest
	}
	err := fs.WalkDir(mig.sources.FS, name, func(filename string, d fs.DirEntry, err error) error {
		if err != nil {
			// unionfs v0.1.0 returns the other layer's ErrNotExist for an empty directory.
			if d != nil && d.IsDir() && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		matched, err := matches(masks, d.Name())
		if err != nil || !matched {
			return err
		}
		file := fileDef{Name: strings.TrimPrefix(filename, name+"/")}
		if !test {
			file.IfNewPkg, err = matches(cfg.NewIncludes, d.Name())
			if err != nil {
				return err
			}
			file.IfNewFile, err = matches(cfg.OnceIncludes, d.Name())
			if err != nil {
				return err
			}
		}
		pkg.Files = append(pkg.Files, file)
		return nil
	})
	slices.SortFunc(pkg.Files, func(a, b fileDef) int { return strings.Compare(a.Name, b.Name) })
	return pkg, err
}

// ProcessNotice decodes notices from PostgreSQL and the SQL test helpers.
func (mig *Migrator) ProcessNotice(code, message, detail string) {
	if mig.MessageChan == nil {
		return
	}
	switch code {
	case pgStatusTestCount:
		mig.cnt, _ = strconv.Atoi(message)
		mig.cur = 0
		mig.MessageChan <- &TestCount{Count: mig.cnt}
	case pgStatusTestOk:
		mig.cur++
		mig.MessageChan <- &TestOk{Current: mig.cur, Message: message}
	case pgStatusTestFail:
		mig.cur++
		mig.MessageChan <- &TestFail{Current: mig.cur, Message: message, Detail: detail}
		mig.setNoCommit(true)
	default:
		mig.Log.Debug("Result", "code", code, "message", message)
	}
	if mig.cur > mig.cnt && (code == pgStatusTestOk || code == pgStatusTestFail) {
		mig.Log.Info("Wrong tests count", "got", mig.cur, "want", mig.cnt)
	}
}

// setNoCommit sets commit status
func (mig *Migrator) setNoCommit(doRollback bool) {
	mig.commitLock.Lock()
	defer mig.commitLock.Unlock()
	mig.doRollback = doRollback
}

// noCommit returns commit status
func (mig *Migrator) noCommit() bool {
	mig.commitLock.RLock()
	defer mig.commitLock.RUnlock()
	return mig.doRollback
}

func (mig *Migrator) setVars(ctx context.Context, tx pgx.Tx) error {
	mig.Log.Debug("Setting vars", "count", len(mig.Config.Vars))
	var varPrefix *string
	err := queryValue(ctx, tx, &varPrefix, SQLPgMigVar, CorePrefix)
	if err != nil {
		return fmt.Errorf("get variable prefix: %w", err)
	}
	if varPrefix == nil {
		varPrefix = &mig.Config.VarsPrefix
		_, err := tx.Exec(ctx, SQLSetVar, CorePrefix, "", *varPrefix)
		if err != nil {
			return fmt.Errorf("set_config: %w", err)
		}
	}
	for k, v := range mig.Config.Vars {
		if v == "" {
			continue
		}
		mig.Log.Debug("Set var", "name", k)
		_, err := tx.Exec(ctx, SQLSetVar, varPrefix, k, v)
		if err != nil {
			return fmt.Errorf("set_config: %w", err)
		}
	}
	return nil
}

// queryValue leaves dst unchanged when no row exists.
func queryValue(ctx context.Context, tx pgx.Tx, dst any, query string, args ...any) error {
	err := tx.QueryRow(ctx, query, args...).Scan(dst)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}
