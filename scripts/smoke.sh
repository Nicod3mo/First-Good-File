#!/usr/bin/env bash
# Smoke test for a running First Good File server (local, Docker or deployed).
#
#   scripts/smoke.sh https://first-good-file.fly.dev
#   scripts/smoke.sh http://localhost:9090
#
# Needs only bash and curl. Checks health, capabilities (AI off on the public
# demo; set EXPECT_AI=true for a private installation), the seeded demo, the
# instruction grammar, recipe validation and the app shell. Prints
# "smoke: ok ..." and exits 0 when everything passes.
set -euo pipefail

base="${1:-${BASE_URL:-http://localhost:8080}}"
base="${base%/}"
expect_ai="${EXPECT_AI:-false}"
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
body="$tmp/body"
head="$tmp/head"

fail() {
  echo "smoke: FAIL $*" >&2
  if [ -s "$body" ]; then
    echo "--- response body ---" >&2
    head -c 2000 "$body" >&2
    echo >&2
  fi
  exit 1
}

# request METHOD PATH [JSON]: writes the body and headers, prints the status.
request() {
  local method="$1" path="$2" data="${3:-}"
  local args=(-sS --max-time 30 -o "$body" -D "$head" -w '%{http_code}' -X "$method")
  if [ -n "$data" ]; then
    args+=(-H 'Content-Type: application/json' --data-binary "$data")
  fi
  curl "${args[@]}" "$base$path" || fail "$method $path: request failed (is the server up at $base?)"
}

expect_status() {
  local got="$1" want="$2" what="$3"
  [ "$got" = "$want" ] || fail "$what: HTTP $got, expected $want"
}

# has TEXT WHAT: the last body contains TEXT literally.
has() {
  grep -qF -- "$1" "$body" || fail "$2: response lacks $1"
}

# has_pair KEY VALUE WHAT: the last body has "KEY": VALUE (JSON, any spacing).
has_pair() {
  grep -Eq "\"$1\"[[:space:]]*:[[:space:]]*$2" "$body" || fail "$3: expected \"$1\": $2"
}

has_header() {
  grep -qiE "^$1:[[:space:]]*$2" "$head" || fail "$3: missing header $1: $2"
}

bindings='{"sku":"Item Code","cases":"Cases","units_per_case":"Pack Size"}'
headers='["Item Code","Description","Cases","Pack Size","Warehouse"]'

# 1. Health
status="$(request GET /healthz)"
expect_status "$status" 200 "GET /healthz"
has_pair status '"ok"' "GET /healthz"
has_header Cache-Control no-store "GET /healthz"

# 2. Capabilities
status="$(request GET /api/capabilities)"
expect_status "$status" 200 "GET /api/capabilities"
has_pair ai "$expect_ai" "GET /api/capabilities"
has_pair recipe_version '"first-good-file.recipe.v1"' "GET /api/capabilities"
for form in "strip <prefix> from SKU" "multiply cases by units per case" "reject duplicate SKUs" "show rejected rows"; do
  has "$form" "GET /api/capabilities grammar"
done
has_header X-Content-Type-Options nosniff "GET /api/capabilities"
has_header Cache-Control no-store "GET /api/capabilities"

# 3. Seeded demo: the six rows
status="$(request GET /api/demo)"
expect_status "$status" 200 "GET /api/demo"
has_pair filename '"stock.csv"' "GET /api/demo"
has "Item Code,Description,Cases,Pack Size,Warehouse" "GET /api/demo"
for row in \
  "SKU-1001,Oat milk 1L,2,6,North" \
  "SKU-1002,Almond butter 340g,3,4,North" \
  "SKU-1003,Sparkling water 12-pack,1,8,South" \
  "SKU-2001,Granola 500g,5,6,South" \
  "2001,Granola 500g (re-listed),2,6,South" \
  "SKU-3001,Olive oil 750ml,4,,North"; do
  has "$row" "GET /api/demo csv"
done

# 4. The default instructions compile to a four-step recipe
status="$(request POST /api/instructions "{\"instructions\":[\"strip SKU- from SKU\",\"multiply cases by units per case\",\"reject duplicate SKUs\",\"show rejected rows first\"],\"bindings\":$bindings,\"headers\":$headers}")"
expect_status "$status" 200 "POST /api/instructions"
has_pair version '"first-good-file.recipe.v1"' "POST /api/instructions"
steps="$(grep -o '"op"' "$body" | wc -l | tr -d '[:space:]')"
[ "$steps" = "4" ] || fail "POST /api/instructions: recipe has $steps steps, expected 4"
for op in strip_prefix multiply reject_duplicates order; do
  has_pair op "\"$op\"" "POST /api/instructions"
done

# 5. An unknown instruction is rejected with the supported forms
status="$(request POST /api/instructions "{\"instructions\":[\"strip SKU- from SKU\",\"sort by colour\"],\"bindings\":$bindings,\"headers\":$headers}")"
expect_status "$status" 422 "POST /api/instructions (unknown instruction)"
has_pair code '"unknown_instruction"' "POST /api/instructions (unknown instruction)"
has_pair line 2 "POST /api/instructions (unknown instruction)"
has '"supported"' "POST /api/instructions (unknown instruction)"
for form in "strip <prefix> from SKU" "multiply cases by units per case" "reject duplicate SKUs" "show rejected rows"; do
  has "$form" "POST /api/instructions (unknown instruction) supported list"
done

# 6. The demo recipe validates against the demo headers
recipe_file="$script_dir/../demo/recipe.json"
if [ -f "$recipe_file" ]; then
  recipe="$(cat "$recipe_file")"
else
  recipe="{\"version\":\"first-good-file.recipe.v1\",\"bindings\":$bindings,\"instructions\":[\"strip SKU- from SKU\",\"multiply cases by units per case\",\"reject duplicate SKUs\",\"show rejected rows first\"],\"steps\":[{\"op\":\"strip_prefix\",\"field\":\"sku\",\"prefix\":\"SKU-\"},{\"op\":\"multiply\",\"left\":\"cases\",\"right\":\"units_per_case\",\"into\":\"units\"},{\"op\":\"reject_duplicates\",\"field\":\"sku\"},{\"op\":\"order\",\"rejected\":\"first\"}]}"
fi
status="$(request POST /api/recipes/validate "{\"recipe\":$recipe,\"headers\":$headers}")"
expect_status "$status" 200 "POST /api/recipes/validate"
has_pair version '"first-good-file.recipe.v1"' "POST /api/recipes/validate"

# 7. The app shell is served
status="$(request GET /)"
expect_status "$status" 200 "GET /"
has '<div id="root">' "GET /"
has_header X-Content-Type-Options nosniff "GET /"
has_header Content-Security-Policy "default-src 'self'; script-src 'self' 'wasm-unsafe-eval';" "GET /"

echo "smoke: ok $base (healthz, capabilities ai=$expect_ai, demo 6 rows, instructions 4 steps, unknown instruction 422 with supported forms, recipe validation, app shell with CSP)"
