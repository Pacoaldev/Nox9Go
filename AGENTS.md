# NOX9GO — Engineering & AI Collaboration Guidelines

Standalone Go gateway (`github.com/Pacoaldev/Nox9Go`): single static binary with an embedded Svelte 5 dashboard (`//go:embed all:dist`). Originated from `decolua/9router` (behavioral reference only; independent repo on `main`, manual tags, GitHub Actions CI).

---

## 1. Ground Rules & Agent Protocol

- **Language:** Code, identifiers, comments, commits, engineer docs, `CHANGELOG.md`, `version.json`, and GitHub releases in **English**. `README.md` is **Spanish**. Dashboard UI uses English string literals + runtime i18n (`web/public/i18n/literals/es.json`).
- **Minimal change:** Smallest diff that solves the issue. No speculative abstractions or unrequested refactors.
- **Reuse first:** Shared state (token cache, models, quotas) goes through existing helpers.
- **Ask once, then stop:** Ask only when a real product decision is needed, then wait.
- **Git & commits:** Never commit unless asked. `C&P` = autonomous commit & push (`git status`/`diff`, stage intended files only, Conventional Commit, no AI attribution, no `--no-verify`). All work lands directly on `main` (no PR/dev branches).
- **Evidence-based:** Run commands and quote observed output. Never guess build/library limitations—test them. Report failures/skips honestly.
- **Generated files (never hand-edit):** `web/dist/`, `version.json` (generated from `VERSION`), `internal/providers/registry_models.go`.
- **Agent workflow:** Read `AGENTS.md` + `docs/ARCHITECTURE.md` / `docs/DATABASE.md` before structural edits. Use `codegraph_explore` before grepping. Delegate read-only exploration (`path:line` evidence); keep writes single-owner. Leave the working tree clean.

---

## 2. Quick Reference & Environment

- **Toolchain:** Go `1.27`, Bun `1.4.x` (`lockfileVersion: 2` — older/newer majors break `--frozen-lockfile`), GNU Make `3.82+` (`$(file <VERSION)`), git.
- **Data dir:** `%APPDATA%\nox9go` (Windows) / `~/.nox9go` (Unix), overridable via `DATA_DIR`. Default port: `20130` (`/dashboard`).
- **Windows lifecycle order:** Always **stop -> build -> start** (a running `.exe` blocks overwrite; embedded SPA changes require full Go rebuild + restart).

| Action | Command (PowerShell / Cross-platform) |
| :--- | :--- |
| Stop service | `Stop-Process -Name "nox9go","nox9go-tray" -Force -ErrorAction SilentlyContinue` |
| Start service | `powershell -ExecutionPolicy Bypass -File .\scripts\start-nox9go.ps1` |
| Health check | `Invoke-WebRequest http://127.0.0.1:20130/api/health -UseBasicParsing` |
| Build SPA | `cd web; bun run build; cd ..` (auto-runs precompress `.br`/`.gz`) |
| Build gateway | `go build -ldflags "-X nox9go/proxy/internal/updater.CurrentVersion=$(cat VERSION)" -o nox9go.exe ./cmd/nox9go/` |
| Build tray | `go build -ldflags "-H=windowsgui -X nox9go/proxy/internal/updater.CurrentVersion=$(cat VERSION)" -o nox9go-tray.exe ./cmd/nox9go-tray/` |
| Cross-compile | `make cross` (or loop `CROSS_TARGETS` with `CGO_ENABLED=0`) |
| Unit tests | `go test ./...` |
| Integration tests | `go test -tags=integration ./internal/integration/...` (`make test-integration` adds `-race`) |
| Race / Vet | `go test -race -count=1 ./...` (needs cgo) · `go vet ./...` |
| Svelte typecheck | `make vet-svelte` (or `cd web && bun run ratchet:svelte`) |
| Linters & Vuln | `bunx oxlint --deny-warnings --cwd web` · `go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...` |
| Manifest & Patch cov | `bun scripts/gen-version-manifest.mjs --check` · `bun scripts/diff-coverage.mjs --worktree --base main` |
| E2E & Assets | `cd web; bun run e2e` · `go test ./web/...` |
| Vendor icon font | `cd web; bun run vendor:fonts` |

---

## 3. Gotchas & Environment Traps

- **Running `nox9go.exe` without args** opens an interactive CLI menu; use `nox9go start` or `start-nox9go.ps1`.
- **Dashboard auth:** Requires `x-9r-cli-token` header (`sha256(machine-id + "9r-cli-auth" + cli-secret).hex[:16]`). Unauthenticated returns `401`; unknown route returns `404`.
- **`bun` leaks `.env`:** Bun auto-loads `.env` into `process.env` and passes secrets (`CLOUDFLARE_ACCOUNT_ID`, etc.) to child processes, breaking unit tests that assert missing env vars. Any Bun script spawning `go test` must pass a whitelisted `env` (see `scripts/diff-coverage.mjs`).
- **`make cross` with spaces in Make path:** Unquoted `$(MAKE)` fails on paths like `C:/Program Files (x86)/...`; run the `CGO_ENABLED=0` target loop directly if Make fails.
- **`web/dist` stub for linters:** Create `<!doctype html>` in `web/dist/index.html` **only** when `web/dist` does not exist. Never overwrite a real build (leaves stale `.br` files).
- **Local vs DB state:** `odd/tasks/*.md` are local-only (gitignored) and feed the Development tab via `DEV_REPO_ROOT` / `DEV_FEATURE`. Telegram bot token lives in the SQLite DB (`internal/handlers/dashboard/telegram_channel.go`), not `.env`.

---

## 4. Provider Isolation (STRICTLY MANDATORY)

Every provider (`antigravity`, `opencode`, `claude`, `codex`, `cline`, `freebuff`, `xai`, `gemini-cli`, `qoder`, etc.) is isolated.

1. **No cross-provider hijacking or aliasing:** Never route, alias, or inject models from one provider into another (e.g. `antigravity`/`ag` must never fall back to `opencode`/`oc`). `cline` <-> `clinepass` sharing is strictly limited to `ResolveProviderProxyPoolID`.
2. **No hardcoded model string routing:** Never switch providers via `strings.Contains(model, ...)` or `isOpenCodeModel(...)`. Routing relies solely on catalog registration, DB aliases, node prefixes, or `provider/model` syntax.
3. **Encapsulation:** Shared HTTP/SSE/session mechanics belong in agnostic packages (`proxy`, `handlerutil`, `translator`). Provider-specific quirks stay inside dedicated files (`internal/proxy/executor/<provider>.go`, `internal/translator/<provider>.go`) and must never leak into generic middleware.
4. **UI parity:** `ProviderDetailView.svelte` must rely strictly on catalog `modelsFetcher` flags—never `else if (providerId === '...')` model injections.

---

## 5. Backend Engineering Standards (Go)

Target deployment is **1 vCPU / low-RAM hardware** (routers, Raspberry Pi, small VPS). Any measurable RSS or CPU regression is a blocking defect.

- **Streaming & allocations:** Stream SSE via `io.Reader`/`io.Writer`/`bufio.Scanner`; never buffer whole LLM responses unless required for mutation. Reuse `bytes.Buffer`/`sync.Pool` and pooled `*http.Client` instances. Use `json.RawMessage` for opaque passthrough fields.
- **Concurrency & bounds:** Propagate `r.Context()` to all I/O. Every goroutine needs a deterministic exit. Protect shared maps/caches with `sync.RWMutex`/`sync.Mutex` and collapse duplicate upstream calls with `singleflight`. Bound all caches/maps with max size or TTL.
- **Types & modularity:** Prefer typed structs over `map[string]any`. Keep cognitive complexity `<= 15`, use guard clauses (no 3+ nested `if/else`), target `<= 300` LoC per file (`> 400` LoC must be split). Wire dependencies via Uber Fx (`internal/app/`); fail fast at startup instead of nil-checking injected deps. Prefer `samber/lo` for slice helpers.
- **Errors:** Wrap with `fmt.Errorf("receiver.Method: %w", err)`. Inspect with `errors.Is`/`errors.As`. Zero `panic()` in runtime paths.
- **Dependencies & portability:** New dependencies are allowed if they pass two gates: (1) every target in `CROSS_TARGETS` builds with `CGO_ENABLED=0` (cgo and OS-specific build tags breaking cross-targets are forbidden), and (2) `go mod tidy` leaves `go.mod` clean with direct requires only. State measured binary size / module cost when comparing options.

---

## 6. Testing Standards (`testing.T`)

- **Stdlib only:** Use standard `testing` + `net/http/httptest` (`NewServer`, `NewRecorder`). No Ginkgo/Gomega or `testify/suite`.
- **Table-driven & TDD:** Use table-driven subtests (`t.Run`), write failing RED tests before fixing bugs, and keep unit tests 100% offline using in-memory SQLite (`:memory:`) and `httptest`.
- **Integration suite (`internal/integration/`, tag `integration`):** Boots real `app.ProvideRouter` + temp SQLite + `httptest` upstreams. Always use `newEnv(t)` / `newProviderEnv(t)` and pass `t` to every helper (never store `*testing.T` on `Env`). Verify `AddConnection` persisted `data.baseUrl` so tests never hit live endpoints. Boot `app.DatabaseModule` only once inside `internal/integration/bootfx/`.

---

## 7. Frontend Standards (`web/` — Svelte 5 + Vite 8 + TS + Tailwind)

- **Svelte 5 Runes only:** Use `$props()`, `$bindable()`, `$state()`, `$derived()`, `$effect()`, `{@render children?.()}`, and `onclick={...}`. Legacy `export let`, `$:`, `<slot />`, and `on:click` are **forbidden**.
- **Styling & API:** Use design tokens from `web/src/index.css` (`bg-brand-500`, `bg-surface`, `text-text-main`, etc.). All backend calls go through `web/src/api/client.ts`; routing goes through `web/src/lib/router.ts`.
- **Type-check ratchet (`make vet-svelte`):** Unresolved identifiers fail the build. Total type errors are capped in `web/scripts/svelte-check-baseline.json` (currently 71) and may only decrease (`bun run ratchet:svelte -- --update`). Always pass `--tsconfig tsconfig.app.json`.
- **First-paint & weight budgets:**
  - **Zero third-party origins:** No external CDNs, fonts, or scripts. Text fonts use `font-display: swap`; Material Symbols icon font uses `font-display: block` and is vendored/instanced with all glyphs (`web/src/assets/material-symbols-outlined.woff2`, ~348 KB).
  - **Build-time compression:** `bun run build` pre-generates `.br` and `.gz` files served via `http.ServeContent` with `Vary: Accept-Encoding` and `Content-Length` (Brotli preferred on tie; skip if larger than raw).
  - Report `dist/` byte sizes (excluding/splitting `.br`/`.gz`) and fresh-context browser load metrics on UI changes.
- **Runtime i18n:** Every new user-facing English string must be added verbatim as a key in `web/public/i18n/literals/es.json`.

---

## 8. Release Checklist & Upstream Reference

### Cutting a Public Release (Mandatory Order)
1. Bump `VERSION` and add `## [X.Y.Z] - YYYY-MM-DD` to `CHANGELOG.md` using symptom-first structured bullets (`**Symptom**`, `**Root cause**`, `**Change**`, optional `**Upstream**`). Never use `.changes/` fragments.
2. Run gates: `govulncheck` (`0` vulns), `go test ./...`, `go vet ./...`, `make vet-svelte`, `cd web && bun run build`, and `make cross` (`CGO_ENABLED=0`).
3. Build Windows tray with `-H=windowsgui` and `-X nox9go/proxy/internal/updater.CurrentVersion=$(cat VERSION)`. Verify binary `--version`.
4. Generate manifest & checksums:
   `bun scripts/gen-version-manifest.mjs --version $(cat VERSION) --repo Pacoaldev/Nox9Go --notes "<English notes>" nox9go-windows-amd64.exe nox9go-linux-amd64 nox9go-linux-arm64 nox9go-darwin-amd64 nox9go-darwin-arm64`
   Append `nox9go-tray.exe` sha256 to `SHA256SUMS.txt` and verify with `bun scripts/gen-version-manifest.mjs --check`.
5. Commit (`VERSION`, `CHANGELOG.md`, `version.json`, `go.mod`/`go.sum`), tag `v$(cat VERSION)`, push commit + tag to `main`.
6. Create GitHub release (`gh release create "v$(cat VERSION)" <assets> SHA256SUMS.txt ...`) with English title/notes and verify `raw.githubusercontent.com/Pacoaldev/Nox9Go/main/version.json`.

### Upstream & OmniRoute Porting
- **Primary spec (`decolua/9router`):** Fetch raw files via `https://raw.githubusercontent.com/decolua/9router/main/<path>` and inspect `tests/` before porting. Match `/v1/*`, `/api/*`, combo/quota logic, and SQLite schema 100%, but implement idiomatically in Go / Svelte 5.
- **Secondary spec (`diegosouzapw/OmniRoute`):** Fetch cited files via `https://raw.githubusercontent.com/diegosouzapw/OmniRoute/main/<path>`. Port API/UI contracts and typed error codes (`409 no_credit`, etc.), never TS code verbatim; `9router` parity and §4 provider isolation always take precedence.
- **Architecture map:** `internal/translator/` (protocol conversion), `internal/proxy/executor/` (upstream callers), `internal/providers/` (catalog/models/aliases), `internal/handlers/chat/` (routing/combos), `internal/tokensaver/` (RTK/prompts), `internal/handlers/dashboard/` (REST/SSE), `internal/db/` (`modernc.org/sqlite`), `internal/channels/telegram/` (bot), `internal/tunnel/` (Cloudflare), `web/src/` (Svelte 5).
- **Upstream model gating:** Static catalog entries do not guarantee account access (e.g., GitHub Copilot gates via live `GET /models`; ClinePass rotates `free[]` in `recommended-models`; Baidu Qianfan returns `403` on `/v2/models` and validates keys on `POST /v2/chat/completions`; Devin CLI runs local `devin acp` via stdio and checks `devin models`).