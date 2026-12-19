"""Run one low-frequency reader or writer against the benchmark database."""

import subprocess
import sys
import time

query, expected = {
    "reader": ("SELECT id FROM pers.orders WHERE id=1", "1"),
    "writer": ("UPDATE pers.orders SET qty=qty WHERE id=2 RETURNING id", "2"),
}[sys.argv[1]]
with subprocess.Popen(
    ["psql", "-XqAt", "-v", "ON_ERROR_STOP=1"],
    stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True
) as db:
    durations = []
    end = time.monotonic() + 2
    while time.monotonic() < end:
        start = time.monotonic()
        db.stdin.write(query + ";\n")
        db.stdin.flush()
        if db.stdout.readline().strip() != expected:
            raise RuntimeError("query failed")
        durations.append(time.monotonic() - start)
        time.sleep(0.006)
    db.stdin.close()
    if db.wait() != 0:
        raise RuntimeError("psql failed")
    print(f"{sys.argv[1]} n={len(durations)} max_ms={1000*max(durations[1:]):.2f}")
