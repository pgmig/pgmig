#!/usr/bin/env bash
# Run on a disposable PostgreSQL cluster as a user with CREATEDB.
set -euo pipefail
bin=$(realpath "${1:-./pgmig}")
src=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
cd "$work"
dbs=()
cleanup() {
    for db in "${dbs[@]}"; do dropdb "$db"; done
    rm -rf -- "$work"
}
trap cleanup EXIT
create() {
    export PGDATABASE="pgmig_test_${1}_$$"
    createdb "$PGDATABASE"
    dbs+=("$PGDATABASE")
    if [[ $1 != legacy ]]; then "$bin" init pgmig > core.log; fi
}
sql() { psql -qXAt -v ON_ERROR_STOP=1 "$@"; }
fail() {
    local pattern=$1; shift
    if "$bin" "$@" > failure 2>&1 || ! grep -Fq "$pattern" failure; then
        cat failure; echo "expected error: $pattern" >&2; exit 1
    fi
}
dump() {
    # CI uses the server's matching client for schema comparisons.
    if [[ -n ${PG_SERVICE_ID:-} ]]; then
        docker exec -e PGDATABASE -e PGUSER "$PG_SERVICE_ID" pg_dump "$@"
    else
        pg_dump "$@"
    fi
}
schema() {
    dump --schema-only -n pers -n orders -n consumer |
      sed -E '/^\\(un)?restrict /d; /^--/d; /^$/d'
}
state() {
    schema
    sql <<'SQL'
SELECT * FROM pers.orders ORDER BY id;
SELECT * FROM pgmig.pkg ORDER BY code;
SELECT * FROM pgmig.pkg_log ORDER BY id;
SELECT * FROM pgmig.pkg_required_by ORDER BY code,required_by;
SELECT * FROM pgmig.pkg_script_protected ORDER BY pkg,file;
SQL
}
compare() {
    schema > actual
    diff -u expected actual
    sql <<'SQL'
DO $$ BEGIN
 IF orders.calc(3::bigint)<>5 OR orders.calc('ok'::text)<>'ok'
    OR orders.retained()<>7 OR consumer.result()<>2
    OR to_regprocedure('orders.calc(integer)') IS NOT NULL
    OR to_regprocedure('orders.obsolete()') IS NOT NULL
 THEN RAISE EXCEPTION 'unexpected objects after upgrade'; END IF;
END $$;
BEGIN;
INSERT INTO pers.orders(id,label,qty) VALUES (22,' Check ',3);
DO $$ BEGIN
 IF NOT EXISTS (SELECT FROM pers.orders WHERE id=22 AND label='Check' AND status=2)
 THEN RAISE EXCEPTION 'default or trigger lost'; END IF;
END $$;
ROLLBACK;
SQL
}
create fresh
"$bin" test pgmig >core-test.log
fail 'requires orders' --mig.root="$src/v2" init consumer orders
"$bin" --mig.root="$src/v2" init orders consumer
schema > expected
compare
# Both packages can already exist without a declared edge. A new
# requirement must also reject reversed order against an old provider.
sql -c 'DELETE FROM pgmig.pkg_required_by'
state > before
fail 'must precede' --mig.root="$src/v2" init consumer orders
diff -u before <(state)
create upgrade
"$bin" --mig.root="$src/v1" init orders consumer
sql -c "INSERT INTO pers.orders(id,label,qty) VALUES (1,' Old ',5)"
state > before
"$bin" --mig.root="$src/v2" --mig.nocommit init orders consumer
diff -u before <(state)
cp -R "$src/v2" bad
echo 'SELECT 1/0;' > bad/consumer/99.sql
fail 'division by zero' --mig.root=bad init orders consumer
diff -u before <(state)
echo "SELECT pgmig.assert_eq('bad',1,2);" > bad/consumer/99.sql
fail 'SQL assertions failed' --mig.root=bad init orders consumer
diff -u before <(state)
echo '-- changed' >> bad/orders/10.once.sql
fail 'protected script changed' --mig.root=bad init orders consumer
diff -u before <(state)
"$bin" --mig.root="$src/v2" init orders consumer
compare
test "$(sql -c 'TABLE pers.orders')" = '1|1|Old|5|10'
sql -c 'UPDATE pers.orders SET amount=99'
"$bin" --mig.root="$src/v2" init orders consumer
compare
test "$(sql -c 'TABLE pers.orders')" = '1|1|Old|5|99'
echo 'PASS: fresh, upgrade, repeat, SQL/assertion/checksum rollback, nocommit'

# Refuse destructive operations before dropping consumer or erasing history.
state > before
fail 'pers.orders' --mig.root="$src/v2" reinit orders consumer
fail 'must precede' --mig.root="$src/v2" init consumer orders
echo '{"package":"orders","version":"v0.1"}' >bad/orders/gitinfo.json
fail 'needs orders version' --mig.root=bad init orders
diff -u before <(state)

# A new once file can retire all five links. No automatic recreation.
cp -R "$src/v2" retire
cat >retire/orders/70.once.sql <<'SQL'
ALTER TABLE pers.orders DROP CONSTRAINT status_fk, DROP CONSTRAINT quantity,
 ALTER COLUMN status DROP DEFAULT;
DROP TRIGGER stamp ON pers.orders;
DROP INDEX pers.labels;
SQL
for i in 1 2; do "$bin" --mig.root=retire init orders consumer >retire.log; done
schema > retired
create retired
"$bin" --mig.root=retire init orders consumer >retire.log
diff -u retired <(schema)

# A historical script still needs its helper on a fresh install.
create history
cp -R "$src/v2" history
echo 'SELECT orders.obsolete();' >history/orders/27.once.sql
fail 'orders.obsolete()' --mig.root=history init orders consumer
test "$(sql -c "SELECT count(*) FROM pgmig.pkg_script_protected")" = 0
cp "$src/v1/orders/31.sql" history/orders/26.once.sql
"$bin" --mig.root=history init orders consumer >history.log
compare

# Original OIDs are captured before scripts. A lock released inside a file
# cannot be seen at the next sample. A data-dependent branch may differ.
sql -c 'CREATE TABLE pers.a(i int); CREATE TABLE pers.b(i int); CREATE TABLE pers.c(i int); INSERT INTO pers.b VALUES (1)'
mkdir probe
echo '{"package":"probe","version":"v1.0"}' >probe/gitinfo.json
cat >probe/10.sql <<'SQL'
SAVEPOINT ephemeral;
LOCK TABLE pers.c IN ACCESS EXCLUSIVE MODE;
ROLLBACK TO ephemeral;
DO $$ BEGIN
 IF EXISTS (TABLE pers.b) THEN EXECUTE 'LOCK TABLE pers.a IN SHARE MODE';
 ELSE EXECUTE 'LOCK TABLE pers.c IN SHARE MODE'; END IF;
END $$;
SQL
args=(--mig.root=. --mig.nocommit --mig.var=token:secret-string)
"$bin" "${args[@]}" --mig.save-plan=forecast init probe >save.log
grep -q 'pers.a' forecast
grep -q 'pers.b' forecast
if grep -Eq 'pers.c|secret-string' forecast; then exit 1; fi
fail 'stale lock plan' --mig.root=. --mig.use-plan=forecast init probe
cp probe/10.sql orig
echo '-- changed' >>probe/10.sql
fail 'stale lock plan' "${args[@]}" --mig.use-plan=forecast init probe
mv orig probe/10.sql
sql -c 'DELETE FROM pers.b'
"$bin" "${args[@]}" --mig.use-plan=forecast init probe >apply.log
"$bin" "${args[@]}" --mig.save-plan=changed init probe >changed.log
grep -q 'pers.c' changed
sql -c 'ALTER TABLE pers.a ADD label text'
fail 'stale lock plan' "${args[@]}" --mig.use-plan=forecast init probe
echo 'PASS: explicit removal, historical helper, lock observations, stale forecasts'

# Keep a second backend open and synchronise on each statement.
coproc BLOCKER { psql -XAtq -v ON_ERROR_STOP=1; }
blockpid=$BLOCKER_PID
block() {
    echo "$1; SELECT 'ready';" >&"${BLOCKER[1]}"
    local msg
    read -r msg <&"${BLOCKER[0]}"
    test "$msg" = ready
}
locks=(--mig.root=. --mig.lock=pers.b --mig.lock=pers.a --mig.lock-delay=300ms)
state > before
block "BEGIN; UPDATE pers.b SET i=42"
fail 'lock attempts exhausted' "${locks[@]}" --mig.lock-attempts=3 init probe
test "$(grep -c '55P03.*target=pers.b mode=ACCESS EXCLUSIVE holders=\[pid=.*RowExclusiveLock' failure)" = 3
diff -u before <(state)
block "ROLLBACK; BEGIN; LOCK TABLE pers.b IN ACCESS SHARE MODE"
"$bin" "${locks[@]}" init probe >reader.log 2>&1 &
runner=$!
for i in {1..100}; do
    if grep -q 'AccessShareLock' reader.log; then break; fi
    sleep .02
done
grep -q 'AccessShareLock' reader.log
sql -c 'BEGIN; LOCK TABLE pers.a IN ACCESS EXCLUSIVE MODE NOWAIT; ROLLBACK'
block "ROLLBACK"
wait "$runner"
# Two simultaneous updates. The first waits inside its SQL on a table, the
# second must fail at the advisory lock before running a script.
block "BEGIN; INSERT INTO pers.b VALUES(5); LOCK TABLE pers.b IN ACCESS EXCLUSIVE MODE"
fail 'lock timeout' --mig.root=. --mig.lock-timeout=50ms init probe
if grep -q 'Lock conflict' failure; then exit 1; fi
"$bin" --mig.root=. --mig.lock-timeout=5s init probe >first.log 2>&1 &
runner=$!
for i in {1..100}; do
    if test "$(sql -c "SELECT count(*) FROM pg_locks WHERE relation='pers.b'::regclass AND NOT granted")" = 1; then break; fi
    sleep .02
done
fail 'mode=advisory' --mig.root=. --mig.lock-attempts=1 init probe
block "ROLLBACK"
wait "$runner"
echo '\q' >&"${BLOCKER[1]}"
wait "$blockpid"
test "$(sql -c "SELECT count(*) FROM pgmig.pkg_log WHERE code='probe'")" = 2
echo 'PASS: writer, reader, release between retries, simultaneous updates'

# Load v0.34 without overlaying the new embedded files.
create legacy
mkdir old
git -C "$src/../../sql/pgmig" archive v0.34 -- '*.sql' | tar -x -C old
{
    for file in old/*.sql; do cat "$file"; echo; done
    echo "SELECT pgmig.pkg_op_after('init','pgmig','v0.34','');"
} | PGOPTIONS='-c client_min_messages=warning' sql -1 -f - >legacy.log
sql <<'SQL'
CREATE SCHEMA wsd;
CREATE TABLE wsd.orders(id int DEFAULT 17);
INSERT INTO pgmig.pkg_default_protected(pkg,wsd_rel,wsd_col,func,is_active)
 VALUES ('orders','orders','id','start_code()',true),('orders','missing','x','old()',false);
INSERT INTO pgmig.pkg_fkey_protected(pkg,wsd_rel,wsd_col,rel,is_active)
 VALUES ('orders','orders','id','states',true),('orders','missing','id','old',false);
INSERT INTO pgmig.pkg_fkey_required_by VALUES ('orders','states','consumer');
SQL
legacy() {
    sql <<'SQL'
SELECT * FROM pgmig.pkg_default_protected ORDER BY wsd_rel;
SELECT * FROM pgmig.pkg_fkey_protected ORDER BY wsd_rel;
TABLE pgmig.pkg_fkey_required_by;
SELECT column_default FROM information_schema.columns WHERE table_schema='wsd' AND table_name='orders';
SQL
}
legacy >old-records
fail 'init pgmig' --mig.root="$src/v1" init orders
"$bin" init pgmig >updated.log
"$bin" test pgmig >tested.log
mkdir orders
cp "$src/v1/orders/gitinfo.json" orders/
echo "SELECT 1;" > orders/00.sql
"$bin" --mig.root=. init orders >orders.log
fail 'legacy reference records' drop orders
diff -u old-records <(legacy)
echo 'PASS: v0.34 upgrade with active and inactive FK and DEFAULT records'
