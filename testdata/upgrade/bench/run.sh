#!/usr/bin/env bash
# Disposable experiment only. This bypasses the normal guard in variant C.
set -euo pipefail
bin=$(realpath "${1:-./pgmig}")
src=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
dbs=()
cleanup() {
    for db in "${dbs[@]}"; do dropdb "$db"; done
    rm -rf -- "$work"
}
trap cleanup EXIT
cd "$work"
sql() { psql -XAtq -v ON_ERROR_STOP=1 "$@"; }
for n in 1000 100000; do
for v in A B C; do
export PGDATABASE="bench_$$_${n}_${v,,}"
createdb "$PGDATABASE"
dbs+=("$PGDATABASE")
"$bin" init pgmig >/dev/null
"$bin" --mig.root="$src/v1" init orders consumer >/dev/null
sql -c "INSERT INTO pers.orders(id,label,qty) SELECT i,'r'||i,i FROM generate_series(1,$n) g(i); CREATE FUNCTION orders.outsider() RETURNS int LANGUAGE SQL RETURN 12;"
dir="$work/$PGDATABASE"
cp -R "$src/v2" "$dir"
cat > "$dir/orders/01.sql" <<'SQL'
SET LOCAL search_path=pg_catalog,pg_temp;
CREATE TEMP TABLE timing(k text,v timestamptz);
CREATE TEMP TABLE oldobj AS SELECT oid FROM pg_proc WHERE pronamespace='orders'::regnamespace;
SQL
if [ "$v" != A ]; then
cat "$src/bench/links.sql" >> "$dir/orders/01.sql"
filter=true
[ "$v" = B ] && filter="kind='DEFAULT'"
echo "CREATE TEMP TABLE todo AS SELECT * FROM plan WHERE $filter;" >> "$dir/orders/01.sql"
fi
cat >> "$dir/orders/01.sql" <<'SQL'
INSERT INTO timing VALUES('wait',clock_timestamp());
LOCK TABLE orders.states,pers.orders IN ACCESS EXCLUSIVE MODE;
INSERT INTO timing VALUES('locked',clock_timestamp());
SET LOCAL search_path=orders,public;
SQL
if [ "$v" != A ]; then
cat >> "$dir/orders/01.sql" <<'SQL'
DO $$ DECLARE r record; BEGIN FOR r IN TABLE todo LOOP EXECUTE r.remove_sql; END LOOP; END $$;
SQL
if [ "$v" = B ]; then echo 'DROP FUNCTION orders.start_code() RESTRICT;' >> "$dir/orders/01.sql"
else echo "SELECT pgmig.pkg_drop_schema('orders'); CREATE SCHEMA orders;" >> "$dir/orders/01.sql"; fi
cat > "$dir/orders/55.sql" <<'SQL'
DO $$ DECLARE r record; BEGIN FOR r IN TABLE todo LOOP
IF r.kind='INDEX' THEN INSERT INTO timing VALUES('idx',clock_timestamp()); END IF;
EXECUTE r.create_sql;
IF r.kind='INDEX' THEN INSERT INTO timing VALUES('indexed',clock_timestamp()); END IF;
IF r.extra_sql IS NOT NULL THEN EXECUTE r.extra_sql; END IF;
IF r.comment_sql IS NOT NULL THEN EXECUTE r.comment_sql; END IF;
END LOOP; END $$;
SQL
fi
cat > "$dir/consumer/99.sql" <<'SQL'
INSERT INTO timing VALUES('end',clock_timestamp());
CREATE TABLE public.metrics AS SELECT * FROM timing;
CREATE TABLE public.unchanged AS SELECT count(*) FROM oldobj JOIN pg_proc USING(oid);
SQL
echo "$v $n"
python3 "$src/bench/client.py" reader >reader.log & rpid=$!
python3 "$src/bench/client.py" writer >writer.log & wpid=$!
sleep .2
"$bin" --mig.root="$dir" init orders consumer >run.log 2>&1 || { tail run.log; exit 1; }
wait "$rpid"
wait "$wpid"
sql <<'SQL'
SELECT round(1000*extract(epoch FROM max(v) FILTER(WHERE k='locked')-min(v)),2) AS wait_ms,
       round(1000*extract(epoch FROM max(v)-max(v) FILTER(WHERE k='locked')),2) AS held_ms,
       round(1000*extract(epoch FROM max(v) FILTER(WHERE k='indexed')-max(v) FILTER(WHERE k='idx')),2) AS index_ms
  FROM public.metrics;
TABLE public.unchanged;
SELECT to_regprocedure('orders.outsider()'),to_regclass('pers.labels'),count(*),sum(amount) FROM pers.orders;
SQL
cat reader.log writer.log
pg_dump -s -n pers -n orders -n consumer |
    sed -E '/^\\(un)?restrict /d; /^--/d; /^$/d' >"$v.dump"
done
diff -u A.dump B.dump
diff -u <(sed '/^CREATE FUNCTION orders.outsider()/,/^ALTER FUNCTION orders.outsider()/d' A.dump) C.dump
done
