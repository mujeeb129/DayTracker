#!/usr/bin/env bash
# Smoke-test the daytrack API end to end against a running server.
#
#   BASE=http://localhost:8080 USER=radon PASS=supersecret123 ./scripts/smoke.sh
#
# Creates a template, generates today, checks entries off, and reads analytics.
set -euo pipefail

BASE="${BASE:-http://localhost:8080}"
USER="${USER:-admin}"
PASS="${PASS:?set PASS to the account password}"
JAR="$(mktemp)"
trap 'rm -f "$JAR"' EXIT

req() { # method path [body]
  local method="$1" path="$2" body="${3:-}"
  if [ -n "$body" ]; then
    curl -sS -b "$JAR" -c "$JAR" -X "$method" -H 'Content-Type: application/json' \
      -d "$body" "$BASE$path"
  else
    curl -sS -b "$JAR" -c "$JAR" -X "$method" "$BASE$path"
  fi
}

j() { python3 -c 'import sys,json;d=json.load(sys.stdin);print(eval(sys.argv[1],{"d":d}))' "$1"; }

step() { printf '\n\033[1;36m▸ %s\033[0m\n' "$1"; }

step "health"
curl -sS "$BASE/healthz" | python3 -m json.tool

step "login as $USER"
req POST /api/v1/auth/login "{\"username\":\"$USER\",\"password\":\"$PASS\"}" >/dev/null
req GET /api/v1/auth/me | python3 -m json.tool

step "categories"
CAT=$(req GET /api/v1/categories | j 'd[0]["id"]')
echo "using category id $CAT"

step "create + activate a template"
TPL=$(req POST /api/v1/templates '{"name":"Smoke test '"$RANDOM"'","activate":true}' | j 'd["id"]')
echo "template $TPL"

step "add blocks"
req POST "/api/v1/templates/$TPL/blocks" "{
  \"title\":\"Morning workout\",\"category_id\":$CAT,
  \"start_time\":\"06:30\",\"end_time\":\"07:15\",
  \"days\":[0,1,2,3,4,5,6],\"tags\":[\"health\"]}" >/dev/null
req POST "/api/v1/templates/$TPL/blocks" "{
  \"title\":\"Deep work\",\"category_id\":$CAT,
  \"start_time\":\"09:30\",\"end_time\":\"12:00\",
  \"days\":[0,1,2,3,4,5,6],\"tags\":[\"focus\"]}" >/dev/null
req POST "/api/v1/templates/$TPL/blocks" "{
  \"title\":\"Reading\",\"start_time\":\"22:00\",\"end_time\":\"23:00\",
  \"days\":[0,1,2,3,4,5,6],\"is_required\":false}" >/dev/null
echo "3 blocks added"

step "today's generated timetable"
TODAY=$(curl -sS "$BASE/healthz" | j 'd["time"][:10]')
req POST "/api/v1/days/$TODAY/regenerate" >/dev/null
req GET "/api/v1/days/$TODAY" | python3 -c '
import sys, json
d = json.load(sys.stdin)
for e in d["entries"]:
    print("  {}-{}  {:<20} {}".format(e["start_time"], e["end_time"], e["title"], e["status"]))
print("  stats:", json.dumps(d["stats"]))'

step "check the first entry off, mark the second partial"
IDS=$(req GET "/api/v1/days/$TODAY" | python3 -c 'import sys,json;print(" ".join(str(e["id"]) for e in json.load(sys.stdin)["entries"]))')
set -- $IDS
req PATCH "/api/v1/entries/$1" '{"status":"done","actual_minutes":50,"mood":4,"energy":4,"note":"felt good"}' >/dev/null
req PATCH "/api/v1/entries/$2" '{"status":"partial","actual_minutes":90,"mood":3}' >/dev/null
req GET "/api/v1/days/$TODAY" | j 'd["stats"]'

step "ad-hoc entry"
req POST /api/v1/entries "{\"day\":\"$TODAY\",\"title\":\"Unplanned call\",\"start_time\":\"16:00\",\"end_time\":\"16:30\",\"tags\":[\"interrupt\"]}" | j 'd["title"]'

step "day note + mood"
req PATCH "/api/v1/days/$TODAY" '{"note":"solid day","mood":4,"energy":3}' | j 'd["note"]'

step "analytics (last 30 days)"
req GET '/api/v1/analytics?days=30' | python3 -c '
import sys,json
d=json.load(sys.stdin)
print("  summary:", json.dumps(d["summary"], indent=2)[:600])
print("  streaks:", json.dumps(d["streaks"]))
print("  categories:", [(c["label"], round(c["completion_rate"],2)) for c in d["categories"]])
print("  hours:", [(h["label"], round(h["completion_rate"],2)) for h in d["hours"]])'

step "heatmap"
req GET '/api/v1/analytics/heatmap?days=30' | j 'd["days"]'

step "csv export (first 3 lines)"
req GET "/api/v1/export.csv?from=$TODAY&to=$TODAY" | head -3

step "all good ✅"
