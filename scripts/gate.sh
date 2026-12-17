#!/usr/bin/env bash
# Validation gate: build, vet, tests, lint, frontend, and a regression check of
# what the analysis reads from real repos (edges, C4 relations, deployables,
# entries and flows) against a stored baseline.
#
#   scripts/gate.sh            run everything; fail on any change of the baseline
#   scripts/gate.sh --accept   store the current result as the new baseline
#   scripts/gate.sh --audit    only the regression check
#
# The public repos of testdata/audit/repos.txt are cloned at their pinned
# commit into $GATE_CACHE (default .gate/pub); their baseline is committed.
# GATE_LOCAL may name a file with one local directory per line (private
# repos): their baseline stays in $GATE_CACHE and is never committed.
set -u
R="$(cd "$(dirname "$0")/.." && pwd)"
cd "$R" || exit 1
C="${GATE_CACHE:-$R/.gate}"
mkdir -p "$C/pub" "$C/nuget"
mode="${1:-}"
fail=0
step() { echo "== $1"; }

if [ "$mode" != "--audit" ]; then
  step build; go build ./... || fail=1
  if command -v dotnet >/dev/null 2>&1; then
    step csindex
    (cd tools/csindex && DOTNET_CLI_TELEMETRY_OPTOUT=1 dotnet publish -c Release -o ../../bin/csindex --nologo -v quiet >"$C/csindex.out" 2>&1) || { tail -8 "$C/csindex.out"; fail=1; }
  fi
  if command -v node >/dev/null 2>&1; then
    step tsindex
    (cd tools/tsindex && npm ci --omit=dev --no-audit --no-fund --ignore-scripts >"$C/tsindex.out" 2>&1) || { tail -8 "$C/tsindex.out"; fail=1; }
  fi
  step vet; go vet ./... || fail=1
  step gotest; go test ./... >"$C/gotest.out" 2>&1 || { grep -v "^ok\|no test files" "$C/gotest.out" | head -60; fail=1; }
  if [ -z "${GATE_SKIP_LINT:-}" ]; then
    step lint; make lint >"$C/lint.out" 2>&1 || { tail -20 "$C/lint.out"; fail=1; }
  fi
  step vitest; (cd web && npx vitest run >"$C/vitest.out" 2>&1) || { tail -30 "$C/vitest.out"; fail=1; }
  grep -E "Tests +[0-9]+ passed" "$C/vitest.out"
  step webbuild; (cd web && npm run build >"$C/webbuild.out" 2>&1) || { tail -20 "$C/webbuild.out"; fail=1; }
fi

step audit
go test -c -o "$C/pipe.test" ./internal/analysis/pipeline || { echo "GATE: FAIL"; exit 1; }
CS=""
[ -x "$R/bin/csindex/repoatlas-csindex" ] && CS="$R/bin/csindex/repoatlas-csindex"

# audit <dir> <name> <out>: the normalized result of one repo, appended to out.
audit() {
  (cd internal/analysis/pipeline && CSINDEX_NUGET=on NUGET_CACHE_DIR="$C/nuget" CSINDEX_BIN="$CS" RA_DIR="$1" RA_AUDIT=1 "$C/pipe.test" -test.run 'TestLocalDir$' -test.v 2>&1) >"$C/audit.one"
  if grep -q "^--- FAIL\|^panic" "$C/audit.one"; then
    echo "AUDIT FAIL $2"; grep -m3 "panic\|FAIL" "$C/audit.one"; fail=1
  fi
  grep -E "^AUD-EDGE" "$C/audit.one" | sed -E 's/ @ .*//; s/\] .*/]/' | LC_ALL=C sort -u | sed "s|^|$2 |" >>"$3"
  grep -E "^AUD-C4|^AUD-UNIT" "$C/audit.one" | LC_ALL=C sort -u | sed "s|^|$2 |" >>"$3"
  grep -E "^AUD-FLOWS|^AUD-E " "$C/audit.one" | sed "s|^|$2 |" >>"$3"
}

# compare <current> <baseline> <label>
compare() {
  if [ "$mode" = "--accept" ] || [ ! -f "$2" ]; then
    cp "$1" "$2"; echo "$3: baseline stored ($(wc -l <"$2" | tr -d ' ') lines)"
  elif ! diff "$2" "$1" >"$C/audit.diff"; then
    echo "!! $3: the analysis changed (< baseline, > now); review and run with --accept if it is right"
    head -80 "$C/audit.diff"; fail=1
  else
    echo "$3: no change"
  fi
}

: >"$C/public.cur"
while read -r name url sha; do
  case "$name" in ''|\#*) continue ;; esac
  d="$C/pub/$name"
  if [ "$(git -C "$d" rev-parse HEAD 2>/dev/null)" != "$sha" ]; then
    rm -rf "$d"; mkdir -p "$d"
    (cd "$d" && git init -q && git remote add origin "$url" && git fetch -q --depth 1 origin "$sha" && git checkout -q FETCH_HEAD) || { echo "could not clone $name"; fail=1; continue; }
  fi
  audit "$d" "$name" "$C/public.cur"
done <testdata/audit/repos.txt
if [ -n "$CS" ]; then
  compare "$C/public.cur" testdata/audit/baseline.txt "public repos"
else
  echo "public repos: csindex is not built (make csindex): comparison skipped"; fail=1
fi

if [ -n "${GATE_LOCAL:-}" ] && [ -f "$GATE_LOCAL" ]; then
  : >"$C/local.cur"
  while read -r d; do
    case "$d" in ''|\#*) continue ;; esac
    [ -d "$d" ] && audit "$d" "$(basename "$d")" "$C/local.cur"
  done <"$GATE_LOCAL"
  compare "$C/local.cur" "$C/local.base" "local repos"
fi

[ $fail -eq 0 ] && echo "GATE: PASS" || echo "GATE: FAIL"
exit $fail
