# First Good File

A supplier onboarding analyst drops in a stock spreadsheet and gets back an accepted inventory
feed, plus a stated reason for every row that was rejected. The file never leaves the browser: a
Rust engine compiled to WebAssembly judges every row in the tab, a small Go server turns plain
instructions into a versioned JSON recipe, and the review is rendered from a validated
[json-render](https://json-render.dev) spec.

- **Any three columns.** Bind any CSV headers to SKU, cases and units per case.
- **Files as they come.** Comma, semicolon or tab separators; UTF-8, UTF-16 or Windows-1252
  text. Workbooks and binary files are refused with a hint instead of turning into garbage.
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
   slides into *Accepted rows*: 4 accepted, 2 rejected, 70 units. **Revert** on an edited row
   drops its edits and moves it back.
5. In the instruction bar add a line `sort by colour` and click **Apply**. The error names line 5
   and lists the supported instructions with examples; the current result is kept. Remove the line.
6. Click **Download recipe** (`first-good-file.recipe.json`). Reload the page, replace the
   instructions with `multiply cases by units per case` and click **Apply** (5 accepted, 1
   rejected, 74 units). Click **Upload recipe** and pick the downloaded file: back to 3 accepted,
   32 units and the same three reasons.
7. Click **accepted.csv** and **rejected.csv** to download the feed and the explained rejections.
8. With your own file: **Upload CSV** (or drop it anywhere on the page; a dropped `.json` is
   applied as a recipe), then choose the SKU, Cases and Units per case columns. Picking a column
   that another field already uses swaps the two.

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
  headers are known, each binding must name exactly one of them: a name that heads two columns is
  refused, since the recipe could not say which one it means.
- `steps`: 1 to 16, using only `strip_prefix` (field `sku`; a prefix of 1 to 32 printable
  characters in any script, with no spaces and not wrapped in quotes, such as `SKU-` or `品番-`),
  `multiply` (cases × units per case into units, at most once), `reject_duplicates` (field `sku`,
  at most once) and `order` (`rejected`: `first` or `last`, at most once, last).
- `instructions`: at most 16 lines of at most 200 characters. They are the human form of the steps
  and must parse back to the same steps, so a hand-edited recipe stays consistent; otherwise the
  error names the line.

## Instruction grammar

One instruction per line. Case does not matter, extra spaces are ignored, a final period is
allowed and empty lines are skipped.

| Instruction | Step |
|---|---|
| `strip <prefix> from SKU` | `strip_prefix` with that prefix: one word, its case kept, quotes around it optional |
| `multiply cases by units per case` (or `… by pack size`) | `multiply` |
| `reject duplicate SKUs` | `reject_duplicates` |
| `show rejected rows first` / `show rejected rows last` | `order` (must be the last instruction) |

Any other line is rejected with HTTP 422: the error names the line and lists the supported forms
with an example of each, and the app shows them under the instruction bar.

## Files the app reads

- **CSV text** (`.csv`, `.tsv`, `.tab`, `.txt` or another plain-text file) of up to 5 MiB, with
  commas, semicolons or tabs between cells (see below).
- **Encodings**: UTF-8 (with or without a byte order mark), UTF-16 with a byte order mark, and
  otherwise Windows-1252, which Excel's plain "CSV (Comma delimited)" uses on Windows set to a
  Western language. A Windows-1252 file is named as such in the Stock file panel, with a hint to
  save it as "CSV UTF-8" if accents look wrong.
- **Refused with a hint**, leaving the current review in place: spreadsheet workbooks (`.xlsx`,
  `.xls`, `.ods`, `.numbers` and the like, including an `.xlsx` renamed to `.csv`, recognized by
  its first bytes) with a hint to save as "CSV UTF-8", and files that are not text (a NUL byte in
  the first 8 KiB: images, PDFs, archives).
- **Dropping**: drop one file anywhere on the page; a `.json` is applied as a recipe. Several files
  dropped at once are refused rather than guessed at, and so is a file dropped while another one
  is still loading. Until it has loaded, the controls that would compile a recipe against the old
  headers wait.
- **Columns**: picking a column that another field already uses swaps the two. A header name that
  heads two or more columns cannot be bound (a recipe names columns by header), so it is listed as
  disabled and marked "name repeated", and the server refuses a binding to it.

## How rows are judged

**Reading the file.** The cell separator is read from the header row (the first line that is not
empty): a comma, unless that row holds more semicolons or more tabs than commas. So a "CSV" saved
by a spreadsheet set to a European locale (semicolons) or a tab-separated export works as it is.
Separators inside quotes do not count. Rows keep the numbers a spreadsheet shows: with the header
on row 1, data starts on row 2, empty lines count as rows and a line break inside a quoted cell
does not start a new one. Rows whose cells are all blank (common at the end of spreadsheet
exports) are skipped, and the app says how many. A quoted cell that is never closed would swallow
the rest of the file, so the whole file is refused with the row where that cell opens.

For each row the engine takes the three bound cells (after any edit) and checks:

1. **Shape**: a row with fewer cells than the header row, or with text past the last column (from
   an unquoted separator inside a value, say), does not line up with the headers. It is rejected
   with `the row has 2 cells but the header row has 3 cells`, alongside anything else that is
   wrong. Extra cells that are blank, such as a trailing separator, are ignored. Editing the row
   clears this reason, since the analyst has then checked its values in the editor.
2. **SKU**: trims it, then applies each `strip <prefix>` in order where the SKU starts with that
   prefix (case-sensitive). An empty result is `SKU is missing`. A SKU that a spreadsheet would
   run as a formula (it starts with `=`, `+`, `-` or `@` and is not a plain number such as `-1`)
   is rejected with `SKU starts with "=", which spreadsheets run as a formula`: the feed carries
   every SKU exactly, so it is never rewritten. A `strip` step or an edit fixes it.
3. **Cases** must be a whole number of 0 or more written as plain digits (surrounding spaces
   allowed; no sign, decimal point or separators): otherwise
   `cases must be a whole number of 0 or more`, or `cases is too large` above
   9,007,199,254,740,991 (2^53 − 1, the largest whole number a browser holds exactly, so the
   review and the exports always show the same digits).
4. **Units per case** must be a whole number of 1 or more: an empty cell is
   `units per case is missing`, anything else invalid is
   `units per case must be a whole number of 1 or more` (or `units per case is too large`).
5. **multiply** computes units = cases × units per case: `units overflow` when the result is above
   that same ceiling.
6. **reject duplicate SKUs** groups all rows by normalized SKU; every row of a group of two or
   more is rejected with `duplicate SKU <sku> (rows a, b, …)`. All matching rows fail, not just
   the later ones.

A row is accepted when it has no reasons; a row can carry several. Total units is the sum over
accepted rows (shown as overflow above the same ceiling). Rows are listed by the `order` step,
rejected first or last and otherwise in file order. Edits override a row's cell text for review
and export only; the uploaded file is never changed.

**Exports** list rows in file order and are always comma-separated, whatever the upload used:

- `accepted.csv` is the feed: `sku,cases,units_per_case,units`, normalized and written exactly
  (formula-like SKUs never get this far).
- `rejected.csv` is for people: `row,sku,cases,units_per_case,reason`, the original text with the
  reasons joined by `; `. It starts with a UTF-8 byte order mark so Excel keeps accents, and a cell
  that a spreadsheet would run as a formula (it starts with `=`, `+`, `-` or `@`, or with a tab or
  carriage return) gets a leading apostrophe so it opens as text. Plain numbers such as `-1` are
  written unchanged.

## Free-form instructions (private installation)

A private installation can accept one free-form sentence ("drop the SKU- prefix, work out units
and flag repeats") and turn it into a plan with the official Anthropic Go SDK. It is enabled only
when **both** variables are set; otherwise the AI box is hidden, `GET /api/capabilities` reports
`"ai": false` and `POST /api/instructions/ai` answers 404 `ai_disabled`.

| Variable | Meaning |
|---|---|
| `ANTHROPIC_API_KEY` | API key used by the server only (never sent to the browser) |
| `FIRST_GOOD_FILE_MODEL` | Model ID to use for plans |
| `FIRST_GOOD_FILE_AI_PLANS_PER_HOUR` | Optional: plans started per hour across the whole server, 1 to 3600 (default 60) |

```sh
docker run --rm -p 8080:8080 \
  -e ANTHROPIC_API_KEY=... -e FIRST_GOOD_FILE_MODEL=... first-good-file
# on Fly.io: fly secrets set ANTHROPIC_API_KEY=... FIRST_GOOD_FILE_MODEL=...
```

**Keep it private.** Every preview is a paid API call and the endpoint has no sign-in of its own,
so put a private installation behind your own access control (an authenticating proxy, a VPN or a
private network). The server also caps what it spends: at most 2 plans run at once (429
`ai_busy`), and at most `FIRST_GOOD_FILE_AI_PLANS_PER_HOUR` start per hour, in bursts of up to 10
(429 `ai_rate_limited`). Both answers carry `Retry-After`, and their message says when to try
again.

**Exactly what is sent.** One Messages API request per preview (non-streaming, `max_tokens` 8192
so any thinking fits, 90-second timeout), with a fixed system prompt that describes the task and
the answer format, and one user message: a JSON object with the operator's `instruction`, the
file's `columns` (header names only; the app skips names longer than 128 characters) and the
`allowed_operations` (the four step types with an example and their rules). No rows, cell values,
file name or recipe are sent.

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
refused (403 `cross_origin`). `/api/*` and `/healthz` are `Cache-Control: no-store`.

Every response has `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`,
`X-Frame-Options: DENY` and this `Content-Security-Policy`: `default-src 'self'; script-src 'self'
'wasm-unsafe-eval'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors
'none'; base-uri 'none'; form-action 'none'; object-src 'none'`. No inline script or style and no
`eval` (the app runs Zod in its jitless mode), and the page talks only to its own origin. Over
HTTPS, directly or behind a proxy that sets `X-Forwarded-Proto: https`, responses also carry
`Strict-Transport-Security: max-age=31536000`.

| Method and path | Request | Response |
|---|---|---|
| `GET /healthz` | | `{"status":"ok"}` |
| `GET /api/capabilities` | | `{"grammar":[{"form","example","description"}],"ai":false,"recipe_version":"first-good-file.recipe.v1"}` |
| `GET /api/demo` | | `{"filename":"stock.csv","csv":"…","recipe":{…}}` |
| `POST /api/instructions` | `{"instructions":[…],"bindings":{…},"headers":[…]}` | 200 `{"recipe":{…}}`; 422 `unknown_instruction` (with `line`, `instruction`, `supported`), `invalid_instruction`, `invalid_bindings`, `unknown_header` |
| `POST /api/recipes/validate` | `{"recipe":{…},"headers":[…]}` | 200 `{"recipe":{…normalized}}`; 422 `invalid_recipe`, `invalid_bindings`, `unknown_header`, `instructions_mismatch` |
| `POST /api/instructions/ai` | `{"instruction":"…","columns":[…]}` | 200 `{"preview":{"instructions":[…],"steps":[…]}}`; 404 `ai_disabled`; 422 `invalid_request`, `ai_invalid_plan`; 429 `ai_busy`, `ai_rate_limited` (with `Retry-After`); 502 `ai_unavailable` |

`headers` is optional; when present each binding must name one of them. Everything else (`/`,
`/assets/*`) is the single-page app from `STATIC_DIR`.

The engine's WebAssembly exports, used by the app, take and return JSON text:
`inspect(csv)`, `process(csv, recipe, edits)` and `export_csv(csv, recipe, edits, which)`. Edits
are `{"<row>":{"sku"|"cases"|"units_per_case":"text"}}`. `inspect` and `process` also report
`blank_rows`, the rows skipped because every cell was blank, and `inspect` reports the
`delimiter` it read from the header row (`,`, `;` or a tab). Failures come back as
`{"ok":false,"error":{"code","message"}}` with `invalid_csv`, `invalid_recipe`, `unknown_header`,
`too_large`, `invalid_edits`, `invalid_request` or `internal`; the engine never panics across the
boundary.

## Limits

| What | Limit |
|---|---|
| CSV file | 5 MiB (counted as UTF-8), 50,000 data rows, 256 columns, 1,000 characters per cell |
| Whole numbers | cases, units per case, units and total units up to 9,007,199,254,740,991 (2^53 − 1) |
| Recipe | 16 steps, 16 instructions of 200 characters, bindings of 128 characters, prefixes of 1 to 32 characters |
| API request body | 64 KiB |
| Free-form instruction | 1,000 characters |
| AI plans | 2 at once; 60 per hour per server by default, in bursts of up to 10; 90 seconds and 8,192 tokens each |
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
  test) and the static app with its security headers, and holds the optional planner behind an
  interface tested with a fake, behind a per-server rate limit (`internal/api/limit.go`).
- `web/`: Vite, React 19, TypeScript, `@json-render/core` and `@json-render/react` with Zod 4.
  - `src/engine/engine.ts` wraps the wasm-bindgen module (`--target web`, generated into the
    gitignored `src/engine/pkg/`) and parses its JSON envelopes into typed results;
    `src/engine/pkg.d.ts` types it so `tsc` works without the generated files.
  - `src/files.ts` sorts dropped and picked files (CSV, recipe, workbook, other) and decodes CSV
    bytes (UTF-8, UTF-16, Windows-1252); `src/zod-setup.ts` puts Zod in jitless mode before any
    schema runs, so the strict Content-Security-Policy needs no `eval`.
  - `src/review/catalog.ts` is the Zod-backed catalog (`defineCatalog(schema, { components,
    actions })`), `src/review/registry.tsx` the React registry (`defineRegistry`), as in the
    json-render catalog and registry docs.
  - `src/review/spec.ts` builds the review spec (`{ root, elements }`) from the engine result and
    validates it before rendering: the catalog's spec schema (`catalog.validate`), json-render's
    structural check (`validateSpec`), and every element's props against its component's strict
    Zod schema, with known component types and actions only. A spec that fails is not rendered.
  - Row edits are catalog actions (`edit_row` fed by `$bindState` drafts, `revert_row`); the app
    re-runs the engine and animates the row from its old position to its new one (FLIP with the
    Web Animations API, keyed by row number; with `prefers-reduced-motion` only a highlight).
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
cd engine && cargo test --locked          # engine rules, rows, separators, demo, exports, limits
cd server && go test ./...                # grammar, recipes, handlers, demo copies, AI planner (fake)
cd web && npm run typecheck && npm run build
bash scripts/smoke.sh http://localhost:8080   # API smoke test (bash + curl)
cd web && BASE_URL=http://localhost:8080 npx --no-install playwright test
```

The browser smoke test (`web/tests/smoke.spec.js`) checks that the demo yields three accepted
rows, 32 units and three traceable rejections (rows 5, 6 and 7 with their reasons, rejected
first); that a downloaded recipe, reapplied after a reload, restores the same counts, units and
reasons; that changing the first case count to 3 gives 38 units with the row still accepted; that
fixing row 7 moves it, animated, to the accepted rows and **Revert** moves it back; that an
unknown instruction lists the supported forms; that both exports download with three data rows
each; that binding works with renamed headers; that a CSV dropped on the page loads like an
upload; that workbooks (also one renamed to `.csv`), binary files and several dropped files are
refused with a hint while the review stays, and a file dropped while another loads is refused
while the first one finishes; that a Windows-1252 file is read with a notice and a
semicolon-separated one like a comma-separated one; that picking a column another field uses
swaps the two; that a header name heading two columns cannot be bound; that the page fits a
phone-width screen; and, with the model endpoint mocked in the browser, that a free-form plan
sends only the instruction and column names and changes nothing until it is applied, that it
cannot be discarded mid-apply, and that a busy server or a plan that does not compile leaves the
analyst's draft alone. Every test also
fails on any Content-Security-Policy violation. Screenshots are written to `web/test-results/`.
Install a browser once with `npx --no-install playwright install chromium`, or set
`PW_CHANNEL=msedge` (or `chrome`) to use an installed one.

## CI

`.github/workflows/ci.yml` runs on pushes to `main` and on pull requests:

- **engine**: Rust 1.95.0 with rustfmt and clippy; `cargo fmt --check`,
  `cargo clippy -D warnings`, native tests, then the wasm build and `wasm-bindgen`, uploading
  `web/src/engine/pkg` as an artifact.
- **server**: `gofmt`, `go vet`, `go test -race`, and a check that the embedded demo files equal
  `demo/`.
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
| `cargo test --locked` | 102 passed: the demo gives rows 2 to 4 accepted with 32 units and rows 5, 6 and 7 rejected with their reasons, also after a recipe round trip; editing row 2 cases to 3 gives 38; misaligned rows, separators, stray quotes, formula SKUs and the 2^53 − 1 ceiling are covered |
| `cargo build --release --locked --target wasm32-unknown-unknown` | Pass (279 KB before wasm-bindgen) |
| `cd server && gofmt -l .` / `go vet ./...` / `go test ./...` | Clean / pass / all 6 packages pass |
| `cd web && npm ci && npm run typecheck && npm run build` | Pass |
| `firstgoodfile serve` with a temporary engine stub, then `bash scripts/smoke.sh` and Playwright in Edge | `smoke: ok` (app shell with CSP); 17 browser tests passed with no CSP violations |

The `wasm-bindgen` CLI cannot be built on that Windows machine, and Go's race detector needs cgo
there, so `go test -race`, the real engine glue, the Docker image and the browser tests against the
real engine run in CI.

## License

MIT. See [LICENSE](LICENSE).
