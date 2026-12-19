#!/usr/bin/env bash
# Usage: bash btrfs.sh /private/btrfs/directory ./pgmig
# Only the throwaway cluster created below is snapshotted.
set -euo pipefail
bin=$(realpath "${2:-./pgmig}")
src=$(cd "$(dirname "$0")" && pwd)
lab=$(mktemp -d "$(realpath "${1:?Btrfs directory required}")/pgmig.XXXXXXXX")
cd "$lab"
export PGPORT=5432 PGUSER=postgres PGDATABASE=postgres PGSSLMODE=disable
containers=()
cleanup() {
    cd /
    for id in "${containers[@]}"; do docker stop -t 10 "$id" >/dev/null; done
    for name in clone live; do
        if [[ -d "$lab/$name" ]]; then btrfs subvolume delete "$lab/$name"; fi
    done
    rm -rf -- "$lab"
}
trap cleanup EXIT
printf 'postgres:x:%s:%s:postgres:/tmp:/bin/sh\n' "$(id -u)" "$(id -g)" > passwd
start() {
    local id
    export PGHOST="$lab/$1-sock"
    mkdir "$PGHOST"
    id=$(docker run --rm -d --pull=never --network none --cap-drop ALL --user "$(id -u):$(id -g)" \
      --env PGDATA=/cluster/data --mount type=bind,src="$lab/$1",dst=/cluster \
      --mount type=bind,src="$PGHOST",dst=/socket \
      --mount type=bind,src="$lab/passwd",dst=/etc/passwd,readonly \
      --entrypoint sh postgres:17-alpine -ec '
        if [ ! -e "$PGDATA/PG_VERSION" ]; then initdb -U postgres --locale=C -E UTF8 >/dev/null; fi
        exec postgres -D "$PGDATA" -c listen_addresses="" -k /socket
      ')
    containers+=("$id")
    for i in {1..100}; do
        if pg_isready -q; then return; fi
        sleep .1
    done
    docker logs "$id"
    exit 1
}
sql() { psql -XqAt -v ON_ERROR_STOP=1 -c "$1"; }
btrfs subvolume create live
mkdir live/space
start live
"$bin" init pgmig >core.log
"$bin" --mig.root="$src/v1" init orders consumer >install.log
sql "CREATE TABLESPACE extra LOCATION '/cluster/space'"
sql "CREATE TABLE public.marker(i int) TABLESPACE extra"
sql 'CHECKPOINT'
sql "INSERT INTO public.marker VALUES(42); INSERT INTO pers.orders(id,label,qty) VALUES (1,'before',3)"
# WAL, PGDATA and the tablespace share one atomic snapshot. The absolute
# symlink inside each isolated container resolves to its own storage.
test ! -L live/data/pg_wal
test "$(readlink live/data/pg_tblspc/*)" = /cluster/space
coproc WRITER { psql -XAtq -v ON_ERROR_STOP=1; }
wpid=$WRITER_PID
echo "BEGIN; INSERT INTO pers.orders(id,label,qty) VALUES (2,'active',4); SELECT 'ready';" >&"${WRITER[1]}"
read -r msg <&"${WRITER[0]}"
test "$msg" = ready
btrfs subvolume snapshot live clone
echo 'COMMIT;' >&"${WRITER[1]}"
echo '\q' >&"${WRITER[1]}"
wait "$wpid"
mv clone/data/postmaster.pid clone/data/stale.pid
start clone
test "$(sql 'TABLE public.marker')" = 42
test "$(sql 'SELECT array_agg(id) FROM pers.orders')" = '{1}'
"$bin" --mig.root="$src/v2" --mig.save-plan=clone.json init orders consumer >clone.log
test "$(sql 'SELECT amount FROM pers.orders WHERE id=1')" = 6
export PGHOST="$lab/live-sock"
test "$(sql 'SELECT count(*) FROM pers.orders')" = 2
"$bin" --mig.root="$src/v2" --mig.save-plan=live.json --mig.nocommit init orders consumer >live.log
diff -u clone.json live.json
"$bin" --mig.root="$src/v2" --mig.use-plan=clone.json init orders consumer >apply.log
test "$(sql 'SELECT sum(amount) FROM pers.orders')" = 14
echo 'PASS: WAL recovery, open transaction, matching lock observations, live upgrade'
