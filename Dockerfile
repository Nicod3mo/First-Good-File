# syntax=docker/dockerfile:1

# ---- 1. Engine: Rust -> wasm32 -> wasm-bindgen JavaScript glue -------------
FROM rust:1.95.0-slim-trixie AS engine
RUN apt-get update \
 && apt-get install -y --no-install-recommends pkg-config libssl-dev \
 && rm -rf /var/lib/apt/lists/*
RUN rustup target add wasm32-unknown-unknown
# The CLI version must equal the wasm-bindgen crate version in engine/Cargo.toml.
RUN cargo install wasm-bindgen-cli --version 0.2.130 --locked
WORKDIR /src/engine
COPY engine/ ./
RUN cargo build --release --locked --target wasm32-unknown-unknown \
 && wasm-bindgen --target web --out-dir /out/pkg \
      target/wasm32-unknown-unknown/release/first_good_file_engine.wasm

# ---- 2. Web: Vite + React + json-render, with the generated engine package --
FROM node:24.22.3-trixie-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json web/.npmrc ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
COPY --from=engine /out/pkg ./src/engine/pkg
RUN npm run typecheck && npm run build

# ---- 3. Server: Go net/http, tested, statically linked ----------------------
FROM golang:1.27.4-trixie AS server
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
# The demo copies embedded in the server are compared with demo/ by go test.
COPY demo/ /src/demo/
RUN go test ./...
RUN go build -trimpath -ldflags="-s -w" -o /out/firstgoodfile ./cmd/firstgoodfile

# ---- 4. Runtime: Debian slim, non-root --------------------------------------
FROM debian:trixie-20261123-slim
# ca-certificates: HTTPS to the model API on private installations with AI plans.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --system --gid 10001 app \
 && useradd --system --uid 10001 --gid app --no-create-home --home-dir /nonexistent \
      --shell /usr/sbin/nologin app
COPY --from=server /out/firstgoodfile /usr/local/bin/firstgoodfile
COPY --from=web /src/web/dist /app/web
ENV PORT=8080 STATIC_DIR=/app/web
USER 10001:10001
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["firstgoodfile", "healthcheck"]
ENTRYPOINT ["firstgoodfile"]
CMD ["serve"]
