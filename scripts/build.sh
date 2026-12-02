#!/usr/bin/env bash
# Builds First Good File from source: the Rust engine to WebAssembly, the
# wasm-bindgen JavaScript glue, the web app and the Go server binary.
#
# Needs: rustup with Rust 1.95.0 and the wasm32-unknown-unknown target,
# wasm-bindgen-cli 0.2.130 (cargo install wasm-bindgen-cli --version 0.2.130 --locked),
# Node 24 with npm, and Go 1.27.4 (or GOTOOLCHAIN=auto).
#
# Output: web/dist (the app) and bin/firstgoodfile (the server). Run it with
#   STATIC_DIR=web/dist bin/firstgoodfile
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

wasm_bindgen_version="0.2.130"
wasm="engine/target/wasm32-unknown-unknown/release/first_good_file_engine.wasm"
pkg="web/src/engine/pkg"

step() { printf '\n==> %s\n' "$*"; }

for tool in cargo wasm-bindgen npm go; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "build: '$tool' is not on PATH" >&2
    exit 1
  fi
done

found="$(wasm-bindgen --version | awk '{print $2}')"
if [ "$found" != "$wasm_bindgen_version" ]; then
  echo "build: wasm-bindgen $found found; the engine pins wasm-bindgen $wasm_bindgen_version." >&2
  echo "       cargo install wasm-bindgen-cli --version $wasm_bindgen_version --locked" >&2
  exit 1
fi

step "engine: cargo build (wasm32-unknown-unknown, release)"
(cd engine && cargo build --release --locked --target wasm32-unknown-unknown)

step "engine: wasm-bindgen --target web -> $pkg"
rm -rf "$pkg"
wasm-bindgen --target web --out-dir "$pkg" "$wasm"

step "web: npm ci && npm run typecheck && npm run build"
(cd web && npm ci --no-audit --no-fund && npm run typecheck && npm run build)

exe="$(cd server && go env GOEXE)"
step "server: go build -> bin/firstgoodfile$exe"
mkdir -p bin
(cd server && CGO_ENABLED=0 go build -trimpath -o "../bin/firstgoodfile$exe" ./cmd/firstgoodfile)

printf '\nbuild: ok (web/dist, bin/firstgoodfile%s)\n' "$exe"
printf 'run:   STATIC_DIR=web/dist PORT=8080 bin/firstgoodfile%s\n' "$exe"
