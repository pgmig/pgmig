
### Main Options

| Name | ENV | Type | Default | Description |
|------|-----|------|---------|-------------|
| version              | -                    | bool | `false` | Show version and exit |
| config_gen           | CONFIG_GEN           | ,json,md,mk |  | Generate and print config definition in given format and exit (default: '', means skip) |
| config_dump          | CONFIG_DUMP          | string |  | Dump config dest filename |
| dsn                  | -                    | string |  | PostgreSQL connection string (defaults to PG* variables) |
|                      | -                    | init,test,drop,erase,reinit |  | Migration operation |
|                      | -                    | []string |  | Package paths relative to the SQL root, in installation order |

### Logging Options

| Name | ENV | Type | Default | Description |
|------|-----|------|---------|-------------|
| debug                | DEBUG                | bool | `false` | Show debug info |
| format               | FORMAT               | ,text,json |  | Output format (default: '', means use text if DEBUG) |
| time_format          | TIME_FORMAT          | string | `2006-01-02 15:04:05.000` | Time format for text output |
| dest                 | DEST                 | string |  | Log destination (default: '', means STDERR) |

### Migrator Options {#mig}

| Name | ENV | Type | Default | Description |
|------|-----|------|---------|-------------|
| mig.var              | -                    | map[string]string |  | Transaction variable(s) |
| mig.var_prefix       | -                    | string | `pgmig.var.` | Transaction variable(s) prefix |
| mig.nocommit         | -                    | bool | `false` | Do not commit work |
| mig.listonly         | -                    | bool | `false` | Show file list and exit |
| mig.lock-attempts    | -                    | int | `5` | Maximum preflight attempts |
| mig.lock-delay       | -                    | time.Duration | `100ms` | Pause after a lock conflict |
| mig.lock-budget      | -                    | time.Duration | `5s` | Total time allowed for preflight locks |
| mig.lock-timeout     | -                    | time.Duration | `1s` | PostgreSQL timeout for individual lock waits |
| mig.lock             | -                    | []string |  | Prelock a schema-qualified table in ACCESS EXCLUSIVE mode (repeatable) |
| mig.save-plan        | -                    | string |  | Record observed table locks on a rehearsal database in a new JSON file |
| mig.use-plan         | -                    | string |  | Validate and prelock tables from a rehearsal JSON file |
| mig.nohooks          | -                    | bool | `false` | Do not call before/after hooks |
| mig.hook_before      | -                    | string | `pkg_op_before` | Function called before a package operation |
| mig.hook_after       | -                    | string | `pkg_op_after` | Function called after each package operation |
| mig.pkg_version      | -                    | string | `pkg_version` | Func for fetching installed package version |
| mig.script_protected | -                    | string | `script_protected` | Func for fetching md5 of protected script |
| mig.script_protect   | -                    | string | `script_protect` | Func for saving md5 of protected script |
| mig.init             | -                    | []string | `*.sql` | File masks for init command |
| mig.test             | -                    | []string | `*.test.sql` | File masks for test command |
| mig.new              | -                    | []string | `*.new.sql` | File masks loaded on init if package is new |
| mig.once             | -                    | []string | `*.once.sql` | File masks loaded once on init |
| mig.root             | -                    | string | `sql` | Directory containing SQL packages |
| mig.info-file        | -                    | string | `gitinfo.json` | Package metadata filename |
| mig.gitbin           | -                    | string | `git` | Git executable for packages without metadata |
