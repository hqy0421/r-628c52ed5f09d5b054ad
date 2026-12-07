#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

scratch=$(mktemp -d)
pid=
cleanup() {
    if [[ -n $pid ]]; then
        kill "$pid" 2>/dev/null || true
        wait "$pid" 2>/dev/null || true
    fi
    rm -r -- "$scratch"
}
trap cleanup EXIT

go version
go test ./...
go vet ./...
go build -o "$scratch/relayclock" ./cmd/relayclock

port=${RELAYCLOCK_VERIFY_PORT:-18142}
base="http://127.0.0.1:$port"
trial="$base/trials/dock-practice"

open_service() {
    "$scratch/relayclock" -listen "127.0.0.1:$port" -data "$scratch/data" >"$scratch/server.log" 2>&1 &
    pid=$!
    for ((i=0; i<60; i++)); do
        if kill -0 "$pid" 2>/dev/null && curl -fsS "$base/" >"$scratch/help.json" 2>/dev/null; then
            return
        fi
        sleep 0.1
    done
    cat "$scratch/server.log" >&2
    return 1
}
submit() {
    local method=$1 url=$2 file=$3 expected=$4 actual
    actual=$(curl -sS -o "$scratch/response.json" -w '%{http_code}' \
        -X "$method" -H 'Content-Type: application/json' --data-binary "@$file" "$url")
    if [[ $actual != "$expected" ]]; then
        cat "$scratch/response.json" >&2
        echo "$method $url returned $actual, expected $expected" >&2
        return 1
    fi
    printf '%s %s %s\n' "$method" "$url" "$actual"
}

open_service
submit POST "$base/trials" examples/dock.json 201
curl -fsS "$trial/replay" >"$scratch/replay-r1.json"
curl -fsS "$trial/splits.csv" >"$scratch/r1.csv"
grep -Fx 'dock-practice,1,L4,1,exchange,bounded,38,122,observed,l4-touch1,observed,l4-leave' "$scratch/r1.csv"
grep -Fx 'dock-practice,1,L5,1,exchange,unresolved,,,ambiguous,,missing,' "$scratch/r1.csv"
submit PUT "$trial/marks" examples/camera-shift.json 200
submit PUT "$trial/marks" examples/camera-shift.json 409
submit POST "$trial/signals" examples/late-frame.json 200
kill "$pid"
wait "$pid" || true
pid=
open_service
curl -fsS "$trial/replay" >"$scratch/replay-r3.json"
curl -fsS "$trial/splits.csv" >"$scratch/r3.csv"
diff -u examples/dock-r3.csv "$scratch/r3.csv"
cat "$scratch/r3.csv"

# Video-only touch brackets: two frames define an inferred range inside the
# existing lane segments; a later pad backfill either corroborates the bracket
# (pad becomes the touch evidence) or marks the handover interval conflict.
bracket="$base/trials/bracket-practice"
submit POST "$base/trials" examples/bracket-practice.json 201
curl -fsS "$bracket/replay" >"$scratch/bracket-r1-replay.json"
curl -fsS "$bracket/splits.csv" >"$scratch/bracket-r1.csv"
diff -u examples/bracket-r1.csv "$scratch/bracket-r1.csv"
grep -Fq '"status":"inferred"' "$scratch/bracket-r1-replay.json"
grep -Fq '"before_signal":"l1-frame-before"' "$scratch/bracket-r1-replay.json"
grep -Fq '"after_signal":"l1-frame-after"' "$scratch/bracket-r1-replay.json"
grep -Fx 'bracket-practice,1,L1,1,swim,bounded,29950,29975,observed,horn,inferred,' "$scratch/bracket-r1.csv"
submit POST "$bracket/signals" examples/pad-backfill.json 200
submit POST "$bracket/signals" examples/pad-backfill.json 409
curl -fsS "$bracket/replay" >"$scratch/bracket-r2-replay.json"
curl -fsS "$bracket/splits.csv" >"$scratch/bracket-r2.csv"
diff -u examples/bracket-r2.csv "$scratch/bracket-r2.csv"
grep -Fq '"signal":"l1-touch1-pad"' "$scratch/bracket-r2-replay.json"
grep -Fq '"status":"evidence_conflict"' "$scratch/bracket-r2-replay.json"
grep -Fq '"pad_signal":"l2-touch1-pad"' "$scratch/bracket-r2-replay.json"
grep -Fx 'bracket-practice,2,L2,1,exchange,evidence_conflict,-200,-200,observed,l2-touch1-pad,observed,l2-leave' "$scratch/bracket-r2.csv"
echo "bracket evidence flow PASS"
