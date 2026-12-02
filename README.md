# First Good File

A supplier onboarding analyst drops in a stock spreadsheet and gets back an accepted inventory
feed, plus a stated reason for every row that was rejected. The file never leaves the browser: a
Rust engine compiled to WebAssembly judges every row in the tab, a small Go server turns plain
instructions into a versioned JSON recipe, and the review is rendered from a validated
[json-render](https://json-render.dev) spec.

- **Any three columns.** Bind any CSV headers to SKU, cases and units per case.
- **Plain instructions.** `strip SKU- from SKU`, `multiply cases by units per case`,
  `reject duplicate SKUs`, `show rejected rows first`. Anything else explains what is supported.
- **Every row explained.** Row number, original and normalized values, and every reason.
- **Fix and see it move.** Edit a row and watch it move to its new disposition.
- **Recipes.** Download, edit and reapply the recipe; export `accepted.csv` and `rejected.csv`.
- **No model key needed.** The public demo uses the deterministic grammar. Private installations
  can add free-form instructions through the Anthropic Go SDK, previewed before they apply.

## 60-second demo

1. Open the app. The seeded demo (`stock.csv`, six rows) is already loaded; **Load demo** resets
   it at any time.
2. Read the summary: **Accepted 3**, **Rejected 3**, **Total units 32**. Rejected rows come first,
   each with its row number, original → normalized values and its reason: rows 5 and 6 both become
   SKU `2001` once `SKU-` is stripped (`duplicate SKU 2001 (rows 5, 6)`), and row 7 has no pack
   size (`units per case is missing`).
3. On **Row 2** click **Edit**, set **Cases** to `3`, click **Apply edit**. Total units becomes
   **38** (3 × 6 = 18 for row 2); the row stays accepted and is marked *Edited*, showing the file's
   value.
4. On **Row 7** click **Edit**, set **Units per case** to `8`, click **Apply edit**. The row
   slides into *Accepted rows*: 4 accepted, 2 rejected, 70 units.
5. In the instruction bar add a line `sort by colour` and click **Apply**. The error names line 5
   and lists the supported instructions with examples; the current result is kept. Remove the line.
6. Click **Download recipe** (`first-good-file.recipe.json`). Reload the page, replace the
   instructions with `multiply cases by units per case` and click **Apply** (5 accepted, 1
   rejected, 74 units). Click **Upload recipe** and pick the downloaded file: back to 3 accepted,
   32 units and the same three reasons.
7. Click **accepted.csv** and **rejected.csv** to download the feed and the explained rejections.
8. With your own file: **Upload CSV**, then choose the SKU, Cases and Units per case columns.

## Quick start (Docker)

```sh
docker build -t first-good-file .
docker run --rm -p 8080:8080 first-good-file
# open http://localhost:8080
bash scripts/smoke.sh http://localhost:8080   # prints "smoke: ok ..."
```

The image serves on `PORT` (default 8080), has a `HEALTHCHECK` (`firstgoodfile healthcheck`), runs
as the non-root user 10001 and answers `GET /healthz` with `{"status":"ok"}`.

## Recipe format

The recipe is the reusable, downloadable form of the instructions:

```json
{
  "version": "first-good-file.recipe.v1",
  "bindings": { "sku": "Item Code", "cases": "Cases", "units_per_case": "Pack Size" },
  "instructions": [
    "strip SKU- from SKU",
    "multiply cases by units per case",
    "reject duplicate SKUs",
    "show rejected rows first"
  ],
  "steps": [
    { "op": "strip_prefix", "field": "sku", "prefix": "SKU-" },
    { "op": "multiply", "left": "cases", "right": "units_per_case", "into": "units" },
    { "op": "reject_duplicates", "field": "sku" },
    { "op": "order", "rejected": "first" }
  ]
}
```

The Go server validates every recipe (and the engine re-checks it):

- `version` is exactly `first-good-file.recipe.v1`; unknown fields are errors.
- `bindings`: three distinct, non-empty header names of at most 128 characters. When the file's
  headers are known, each binding must name one of them.
- `steps`: 1 to 16, using only `strip_prefix` (field `sku`, prefix of 1 to 32 printable
  characters), `multiply` (cases × units per case into units, at most once), `reject_duplicates`
  (field `sku`, at most once) and `order` (`rejected`: `first` or `last`, at most once, last).
- `instructions`: at most 16 lines of at most 200 characters. They are the human form of the steps
  and must parse back to the same steps, so a hand-edited recipe stays consistent; otherwise the
  error names the line.

## Instruction grammar

One instruction per line. Case does not matter, extra spaces are ignored, a final period is
allowed and empty lines are skipped.

| Instruction | Step |
|---|---|
| `strip <prefix> from SKU` | `strip_prefix` with that prefix (its case is kept) |
| `multiply cases by units per case` (or `… by pack size`) | `multiply` |
| `reject duplicate SKUs` | `reject_duplicates` |
| `show rejected rows first` / `show rejected rows last` | `order` (must be the last instruction) |

Any other line is rejected with HTTP 422: the error names the line and lists the supported forms
with an example of each, and the app shows them under the instruction bar.

## How rows are judged

Rows keep their spreadsheet numbers: the header is row 1, data starts at row 2. For each row the
engine takes the three bound cells (after any edit) and:

1. **SKU**: trims it, then applies each `strip <prefix>` in order where the SKU starts with that
   prefix (case-sensitive). An empty result is `SKU is missing`.
2. **Cases** must be a whole number of 0 or more written as plain digits (surrounding spaces
   allowed; no sign, decimal point or separators): otherwise
   `cases must be a whole number of 0 or more` (or `cases is too large` beyond 64 bits).
3. **Units per case** must be a whole number of 1 or more: an empty cell is
   `units per case is missing`, anything else invalid is
   `units per case must be a whole number of 1 or more` (or `units per case is too large`).
4. **multiply** computes units = cases × units per case with checked arithmetic
   (`units overflow` instead of wrapping).
5. **reject duplicate SKUs** groups all rows by normalized SKU; every row of a group of two or
   more is rejected with `duplicate SKU <sku> (rows a, b, …)`. All matching rows fail, not just
   the later ones.

A row is accepted when it has no reasons; a row can carry several. Total units is the checked sum
over accepted rows (shown as overflow if it does not fit in 64 bits). Rows are listed by the
`order` step, rejected first or last and otherwise in file order. Edits override a row's cell text
for review and export only; the uploaded file is never changed. Exports list rows in file order:
`accepted.csv` has `sku,cases,units_per_case,units` (normalized) and `rejected.csv` has
`row,sku,cases,units_per_case,reason` (original text, reasons joined with `; `).

## Free-form instructions (private installation)

A private installation can accept one free-form sentence ("drop the SKU- prefix, work out units
and flag repeats") and turn it into a plan with the official Anthropic Go SDK. It is enabled only
when **both** variables are set; otherwise the AI box is hidden, `GET /api/capabilities` reports
`"ai": false` and `POST /api/instructions/ai` answers 404 `ai_disabled`.

| Variable | Meaning |
|---|---|
| `ANTHROPIC_API_KEY` | API key used by the server only (never sent to the browser) |
| `FIRST_GOOD_FILE_MODEL` | Model ID to use for plans |

```sh
docker run --rm -p 8080:8080 \
  -e ANTHROPIC_API_KEY=... -e FIRST_GOOD_FILE_MODEL=... first-good-file
# on Fly.io: fly secrets set ANTHROPIC_API_KEY=... FIRST_GOOD_FILE_MODEL=...
```

**Exactly what is sent.** One Messages API request per preview, with a fixed system prompt that
describes the task and the answer format, and one user message: a JSON object with the operator's
`instruction`, the file's `columns` (header names only; the app skips names longer than 128
characters) and the `allowed_operations` (the four step types with an example and their rules).
No rows, cell values, file name or recipe are sent.

**Preview, then apply.** The server parses the model's JSON plan, validates it with the same rules
as any recipe and returns canonical instruction lines plus steps. The app shows that preview;
nothing changes until the analyst clicks **Apply plan**, which runs the canonical lines through
the normal grammar (`POST /api/instructions`) and the engine. **Discard** drops it. Invalid plans
are reported (422 `ai_invalid_plan`) with the supported forms. The public demo stays on the
deterministic grammar.

## API

All errors are `{"error":{"code":"…","message":"…"}}` (plus `line`, `instruction`, `supported`,
`path` or `header` where useful). Request bodies are JSON objects of at most 64 KiB (413
`too_large`); unknown fields are rejected (400 `invalid_json`); cross-site browser POSTs are
refused (403 `cross_origin`). Every response has `X-Content-Type-Options: nosniff`,
`Referrer-Policy: no-referrer` and `X-Frame-Options: DENY`; `/api/*` and `/healthz` are
`Cache-Control: no-store`.

| Method and path | Request | Response |
|---|---|---|
| `GET /healthz` | | `{"status":"ok"}` |
| `GET /api/capabilities` | | `{"grammar":[{"form","example","description"}],"ai":false,"recipe_version":"first-good-file.recipe.v1"}` |
| `GET /api/demo` | | `{"filename":"stock.csv","csv":"…","recipe":{…}}` |
| `POST /api/instructions` | `{"instructions":[…],"bindings":{…},"headers":[…]}` | 200 `{"recipe":{…}}`; 422 `unknown_instruction` (with `line`, `instruction`, `supported`), `invalid_instruction`, `invalid_bindings`, `unknown_header` |
| `POST /api/recipes/validate` | `{"recipe":{…},"headers":[…]}` | 200 `{"recipe":{…normalized}}`; 422 `invalid_recipe`, `invalid_bindings`, `unknown_header`, `instructions_mismatch` |
| `POST /api/instructions/ai` | `{"instruction":"…","columns":[…]}` | 200 `{"preview":{"instructions":[…],"steps":[…]}}`; 404 `ai_disabled`; 422 `ai_invalid_plan`; 502 `ai_unavailable` |

`headers` is optional; when present each binding must name one of them. Everything else (`/`,
`/assets/*`) is the single-page app from `STATIC_DIR`.

The engine's WebAssembly exports, used by the app, take and return JSON text:
`inspect(csv)`, `process(csv, recipe, edits)` and `export_csv(csv, recipe, edits, which)`. Edits
are `{"<row>":{"sku"|"cases"|"units_per_case":"text"}}`. Failures come back as
`{"ok":false,"error":{"code","message"}}` with `invalid_csv`, `invalid_recipe`, `unknown_header`,
`too_large`, `invalid_edits`, `invalid_request` or `internal`; the engine never panics across the
boundary.

## Limits

| What | Limit |
|---|---|
| CSV file | 5 MiB, 50,000 data rows, 256 columns, 1,000 characters per cell |
| Recipe | 16 steps, 16 instructions of 200 characters, bindings of 128 characters, prefixes of 1 to 32 characters |
| API request body | 64 KiB |
| Free-form instruction | 1,000 characters |
| Duplicate reason | lists up to 20 row numbers, then "and N more" |
| Review page | first 100 rows per section, with "Show 100 more"; exports always contain every row |

## Architecture

```
Browser tab                                              Go server (net/http)
+------------------------------------------------+      +---------------------------------+
| React 19 + TypeScript                          | JSON | POST /api/instructions  grammar |
|  bindings, instruction bar, recipe panel  -----+----->| POST /api/recipes/validate      |
|                                           <----+------|   versioned recipe rules        |
|  CSV file --> Rust engine (WASM)               |      | GET  /api/capabilities, /demo   |
|               inspect / process / export_csv   |      | POST /api/instructions/ai (opt) |
|  result --> json-render spec --> validate      |      | static app, /healthz            |
|         --> <Renderer> (catalog + registry)    |      +---------------------------------+
+------------------------------------------------+
```

- `engine/`: Rust crate `first-good-file-engine` (csv, serde, wasm-bindgen). Parsing, judging,
  exports and limits; native tests in `engine/tests`.
- `server/`: Go module (`cmd/firstgoodfile`, `internal/{api,grammar,recipe,planner,demo}`). It
  owns the grammar, validates recipes, serves the demo (embedded copies of `demo/`, compared by a
  test) and the static app, and holds the optional planner behind an interface tested with a fake.
- `web/`: Vite, React 19, TypeScript, `@json-render/core` and `@json-render/react` with Zod 4.
  - `src/engine/engine.ts` wraps the wasm-bindgen module (`--target web`, generated into the
    gitignored `src/engine/pkg/`) and parses its JSON envelopes into typed results;
    `src/engine/pkg.d.ts` types it so `tsc` works without the generated files.
  - `src/review/catalog.ts` is the Zod-backed catalog (`defineCatalog(schema, { components,
    actions })`), `src/review/registry.tsx` the React registry (`defineRegistry`), as in the
    json-render catalog and registry docs.
  - `src/review/spec.ts` builds the review spec (`{ root, elements }`) from the engine result and
    validates it before rendering: the catalog's spec schema (`catalog.validate`), json-render's
    structural check (`validateSpec`), and every element's props against its component's strict
    Zod schema, with known component types and actions only. A spec that fails is not rendered.
  - Row edits are a catalog action (`edit_row`) fed by `$bindState` drafts; the app re-runs the
    engine and animates the row from its old position to its new one (FLIP with the Web
    Animations API, keyed by row number; with `prefers-reduced-motion` only a highlight).
- `demo/`: the seeded `stock.csv` and its `recipe.json`.

## Local development

Requirements: Rust 1.95.0 with the `wasm32-unknown-unknown` target, wasm-bindgen-cli 0.2.130
(`cargo install wasm-bindgen-cli --version 0.2.130 --locked`), Node 24 and Go 1.27.4.

```sh
bash scripts/build.sh                     # wasm + JS glue, web/dist, bin/firstgoodfile
STATIC_DIR=web/dist PORT=8080 bin/firstgoodfile
```

For a faster loop run the server and Vite side by side (after `scripts/build.sh` has generated
`web/src/engine/pkg/`):

```sh
cd server && go run ./cmd/firstgoodfile   # API on :8080 (STATIC_DIR defaults to ../web/dist)
cd web && npm run dev                     # http://localhost:5173, proxies /api to :8080
```

## Tests

```sh
cd engine && cargo test --locked          # engine rules, demo, exports, limits, bindings
cd server && go test ./...                # grammar, recipes, handlers, demo copies, AI planner (fake)
cd web && npm run typecheck && npm run build
bash scripts/smoke.sh http://localhost:8080   # API smoke test (bash + curl)
cd web && BASE_URL=http://localhost:8080 npx --no-install playwright test
```

The browser smoke test (`web/tests/smoke.spec.js`) checks that the demo yields three accepted
rows, 32 units and three traceable rejections (rows 5, 6 and 7 with their reasons, rejected
first); that a downloaded recipe, reapplied after a reload, restores the same counts, units and
reasons; that changing the first case count to 3 gives 38 units with the row still accepted; that
fixing row 7 moves it, animated, to the accepted rows; that an unknown instruction lists the
supported forms; that both exports download with three data rows each; that binding works with
renamed headers; that the page fits a phone-width screen; and, with the model endpoint mocked in
the browser, that a free-form plan sends only the instruction and column names and changes
nothing until it is applied. Screenshots are written to
`web/test-results/`. Install a browser once with `npx --no-install playwright install chromium`,
or set `PW_CHANNEL=msedge` (or `chrome`) to use an installed one.

## CI

`.github/workflows/ci.yml` runs on pushes to `main` and on pull requests:

- **engine**: Rust 1.95.0 with rustfmt and clippy; `cargo fmt --check`,
  `cargo clippy -D warnings`, native tests, then the wasm build and `wasm-bindgen`, uploading
  `web/src/engine/pkg` as an artifact.
- **server**: `gofmt`, `go vet`, `go test`, and a check that the embedded demo files equal `demo/`.
- **web**: downloads the engine package, `npm ci`, typecheck, build.
- **acceptance**: builds the Docker image, runs it on port 9090, waits for `/healthz`, runs
  `scripts/smoke.sh` and the Playwright suite in Chromium, and uploads the screenshots (always)
  and the HTML report (on failure).

## Deploy (Fly.io)

Set `app` in `fly.toml` to a name you own (first time: `fly apps create <name>`), then:

```sh
fly deploy
```

Post-deploy smoke test:

```sh
bash scripts/smoke.sh https://<name>.fly.dev
# optional, in a browser too:
cd web && BASE_URL=https://<name>.fly.dev npx --no-install playwright test
```

The public demo has no `ANTHROPIC_API_KEY`, so the smoke test expects `"ai": false`. For a private
installation set the secrets shown above and run `EXPECT_AI=true bash scripts/smoke.sh <url>`.

## References

- json-render catalog: <https://json-render.dev/docs/catalog>
- json-render registry: <https://json-render.dev/docs/registry>

## Build and test results

This section lists the commands run to build and test this release, with their outcomes.

### Local (Windows 11, 2026-12-02)

| Command | Outcome |
|---|---|
| `cd engine && cargo fmt --check` / `cargo clippy --locked --all-targets -- -D warnings` | Pass |
| `cargo test --locked` | 79 passed: the demo gives rows 2 to 4 accepted with 32 units and rows 5, 6 and 7 rejected with their reasons, also after a recipe round trip; editing row 2 cases to 3 gives 38 |
| `cargo build --release --locked --target wasm32-unknown-unknown` | Pass (274 KB before wasm-bindgen) |
| `cd server && gofmt -l .` / `go vet ./...` / `go test ./...` | Clean / pass / all 6 packages pass |
| `cd web && npm ci && npm run typecheck` | Pass |
| `firstgoodfile serve` with a temporary engine stub, then `bash scripts/smoke.sh` and Playwright in Edge | `smoke: ok`; 9 browser tests passed |

The `wasm-bindgen` CLI cannot be built on that Windows machine, so the real engine glue, the Docker
image and the browser test against the real engine run in CI.

## License

MIT. See [LICENSE](LICENSE).
