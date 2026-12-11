# AGENTS.md

## What this repository is right now

This repo is a **working implementation** of a Windows desktop app (Wails v2 `.exe`) that hunts outbound backlinks, broken 404 pages and expired domains: Go backend (`main.go`, `app.go`, `internal/…`), Next.js static-export frontend (`frontend/`), built exe at `build/bin/BacklinkDomainHunter.exe`, Thai specs + operative plan + user manual under `docs/`, and a git repo with **no commits yet**. `docs/` is the specification and the plan, not a description of a future state.

**Start with `docs/00-build-plan.md`.** It is the operative plan (milestones M0–M9, binding decisions, cut list, first five tasks) and it supersedes the milestone table in `06`. It was produced by an Arena review of three competing plans; its §7 records what was merged and what was rejected.

Consequences for an agent working here:

- Run the gates before claiming done: `go test ./...`, `go vet ./...`, `cd frontend && npm run build`; rebuild the exe with `wails build -clean -m -skipbindings`.
- The frozen contract in `docs/03` is authoritative for field/enum/table/event names; change it only via an Arena decision recorded in `docs/00-build-plan.md` §6.
- Docs and code move together: after any UI change re-run `scripts/capture-manual.mjs`; after any Thai doc edit run `scripts/check-doc-locale.mjs`.

```
docs/
├── README.md                              # index + suggested reading order
├── 00-build-plan.md                       # OPERATIVE PLAN: binding decisions, M0–M9 gates, amendments
├── 01-product-and-business-spec.md        # business case, MVP scope, non-goals
├── 02-system-architecture-and-crosscheck.md  # architecture, data pipeline, 12 risk points
├── 03-contracts-and-database-schema.md    # FROZEN contracts: Go structs, RPC, events, SQL schema
├── 04-backend-go-spec.md                  # per-module Go behaviour spec
├── 05-frontend-nextjs-wails-spec.md       # Next.js static export + Wails UI spec
├── 06-development-roadmap-and-testing.md  # module scope, test matrix, build commands
├── 07-swarm-and-arena-playbook.md         # multi-agent split + review protocol
└── prompts/
    ├── 00-orchestrator-master-prompt.md
    ├── 01-swarm-subagent-prompts.md       # Agent-1..Agent-6 scoped briefs
    └── 02-arena-review-prompts.md         # Critic-1..4 + Chief Judge briefs
```

The docs used to sit under `backlink-domain-hunter-blueprint-v2/backlink-domain-hunter-docs/`; they were moved to `docs/` so every `docs/...` reference in `README.md` and `prompts/` resolves verbatim. There is no second copy and no alias convention.

Documentation language is **Thai with English technical terms**. Keep new docs in that style and keep all identifiers (structs, enums, SQL columns, event names) in English.

## Target stack (do not substitute)

- **Desktop shell:** Wails v2, pure Go, no CGO, single `.exe`.
- **Backend:** Go with `go-rod`, `goquery`, `golang.org/x/net/publicsuffix`, `golang.org/x/time/rate`, `modernc.org/sqlite`, `excelize/v2`, `github.com/likexian/whois`, `log/slog`.
- **Frontend:** Next.js App Router with `output: 'export'`, TypeScript, Tailwind, shadcn/ui, Zustand. Static export only, embedded in the exe. A Node server on the user's machine is an explicit non-goal.

## Commands, and what actually runs on this machine

Measured here (2026-12-11): `go1.27.4 windows/amd64`, `node v24.16.0`, `npm 11.13.0`, `git 2.54.0`, and **`wails v2.17.2`** (built from the module cache into `C:\Users\akega\go\bin`, on PATH) are installed. **`gcc` and `upx` are not on `PATH`** (so `-race` and `-upx` remain unavailable).

```bash
export CGO_ENABLED=0             # PowerShell: $env:CGO_ENABLED="0"  (never `set CGO_ENABLED=0`, that is cmd.exe)
go test ./...                    # per-milestone gate
go vet ./...                     # per-milestone gate
go build ./...                   # cheap compile check; works without the wails CLI
cd frontend && npm run build     # Next.js static export into frontend/out
wails build -clean -m -skipbindings   # production .exe; -m skips the CLI's implicit go mod tidy (B25), -skipbindings avoids writing generated bindings; CLI must be installed first
go test -race ./...              # RELEASE GATE ONLY, needs a C toolchain; fails on this machine today
```

Notes that cost time otherwise:

- `go test -race` was run here and fails: `go: -race requires cgo; enable cgo by setting CGO_ENABLED=1`; with CGO enabled it fails with `cgo: C compiler "gcc" not found`. The race gate and the CGO-free build are separate invocations, so they do not conflict once a C toolchain exists. Until then, record the gate as not passed; never claim a green race run.
- `-upx` was dropped from the normal build command because UPX is absent. Add it back only after installing UPX.
- `wails dev` is **not** the foundation milestone's acceptance check: it needs `app.go` and a built frontend, which the foundation agent does not own. It belongs to the integration milestone (`00-build-plan.md` M9).
- npm registry access is verified working (`npm ping` → PONG, `npm view shadcn version` → 4.24.1). Go module proxy access is verified working too.
- gopls reports `"<dep> is not used in this module"` for the pre-declared dependencies in `go.mod`. That is intentional (plan B25): the full dependency set is declared before the importing packages exist so parallel agents never edit `go.mod`. **Do not run `go mod tidy` before the final milestone**, and do not "fix" those warnings by removing deps.
- There is no npm test script, lint config, or formatter defined anywhere. Don't invent `npm test`/`npm run lint`.
- Thai user manual with real screenshots lives in `docs/manual/` (index: `docs/manual/README.md`). Regenerate every screenshot with `node scripts/capture-manual.mjs` (zero-dependency CDP driver using Node's built-in WebSocket; needs Chrome/Edge and a server at `MANUAL_URL`, default `http://localhost:4173/`; `MANUAL_OUT`/`MANUAL_WIDTH`/`MANUAL_HEIGHT` override output dir and viewport). It clicks with real `Input.dispatchMouseEvent` events and reports the active tab per shot: synthetic `.click()` silently fails on Radix tabs (they activate on mousedown), which once produced screenshots stuck on "All Links". Re-run it after any UI change so the manual does not go stale.
- After writing or editing any Thai doc, run `node scripts/check-doc-locale.mjs`. It fails on codepoints outside Thai/Latin/punctuation/emoji (stray Cyrillic, Arabic, CJK words have slipped into drafts before) and prints `file:line` for each.
- Chrome DevTools MCP (`chrome-devtools-mcp`, headless + isolated) is configured in the user `crushrc` for interactive browser driving. MCP servers load at session start, so it becomes available in a new session.

## Architecture in one pass

Go backend inside a Wails window drives a five-stage pipeline (`02` §2):

1. **Job init** — seeds + `ScanConfig` persisted to SQLite; root domain resolved via `publicsuffix.EffectiveTLDPlusOne`.
2. **Discovery** — `robots.txt` → `sitemap.xml`/`sitemap_index.xml` (gzip, max 3 nesting levels, URL cap = `MaxPagesPerSite * 3`); falls back to DOM crawling from the seed.
3. **Crawl** — worker pool; each page goes through `FastFetcher` (net/http + goquery) or `RodRenderer`; internal links are normalized and re-queued, outbound links are classified and pushed to the writer channel plus the checker queue.
4. **Intelligence** — HTTP status check deduped per target URL; RDAP/WHOIS deduped per target root domain; Wayback CDX only for `AVAILABLE`/`DEAD_DOMAIN` on its own single-concurrency queue.
5. **UI sync & export** — events aggregated at 250 ms; export reads straight from SQLite, never from React state.

Data flow is one-directional: crawler/checker goroutines → single writer channel → SQLite → (`QueryLinks` pagination | exporter) → frontend. The frontend is a thin view over SQLite; it never holds the result set.

Planned source layout (from `04`, `05`, `07` ownership matrix):

```
main.go, app.go, wails.json, go.mod
internal/models/      types.go (frozen contract)
internal/storage/     sqlite.go, migrations
internal/logger/      slog setup
internal/crawler/     urlutil.go, sitemap.go, extractor.go, fetcher_http.go,
                      engine.go, renderer.go, browser_manager.go
internal/checker/     status.go, whois.go, rdap_bootstrap.go, wayback.go, pipeline.go
internal/events/      broadcaster.go (throttler)
internal/exporter/    excel.go, json.go
frontend/src/         app/, components/, lib/{types.ts,wails-bridge.ts,wailsjs/}, store/
```

## Frozen contracts: the rule that matters most

`03-contracts-and-database-schema.md` is a frozen contract. You may **not** rename JSON fields, enum string values, SQLite tables/columns, Wails RPC signatures, or Wails event names on your own initiative. Changing them requires an Arena review decision **and** an update to that document in the same change.

Enumerations are exact strings, not free-form text — e.g. `FAST_HTTP` / `JS_RENDER` / `HYBRID`; `PENDING` / `RUNNING` / `PAUSED` / `COMPLETED` / `STOPPED` / `FAILED`; `CONTENT` / `BOILERPLATE` / `UNKNOWN`; `ACTIVE_200` / `REDIRECT` / `BROKEN_404` / `BLOCKED_WAF` / `SERVER_5XX` / `TIMEOUT` / `DEAD_DOMAIN`; `UNCHECKED` / `TAKEN` / `AVAILABLE` / `MANUAL_CHECK` / `ERROR`.

Wails surface must match the contract table exactly: 15 RPC methods on `app.go` (`StartScan` … `GetWatchlist`, including `ExportCSV` from amendment K and the three watchlist RPCs `AddToWatchlist`/`RemoveFromWatchlist`/`GetWatchlist` from amendment L) and 4 events (`scan:progress`, `scan:log`, `scan:finished`, `recheck:updated`).

`internal/models/types.go` and `frontend/src/lib/types.ts` are two hand-maintained mirrors of the same contract with no codegen step. Any field change has to land in both files, in `QueryLinks` filter plumbing, and in the SQL column list, or JSON silently deserializes to zero values. `types.ts` belongs to the frontend agent alone; `TestContractMirror` (plan M7) is the objective check that the two mirrors agree.

Three amendments were approved by Arena review and are already recorded in `03` (see `00-build-plan.md` §6): `LogPayload`, `RecheckUpdatedPayload`, and `LinkFilter.Preset` (`"NEEDS_ATTENTION"` → `status='BLOCKED_WAF' OR domain_availability='MANUAL_CHECK'`, which the AND-only filter could not express). Everything else in the contract is unchanged.

Contradictions that used to exist in the docs are now fixed at the source, and the binding decisions live in `00-build-plan.md` §2. The ones worth knowing because they shaped the design:

- The cache table is `domain_intel_cache` (the prose in `02` used to say `domain_intel`).
- Resume reads `crawl_queue` only; there are no `visited_urls` / `url_queue` tables.
- Migrations are one embedded `internal/storage/migrations.sql`, not inline DDL.
- The WHOIS cache sentence in `04` used to read inverted ("fire while the cache is fresh"); the rule is fire when the cache is absent or older than 24 h.
- `main.go` must embed `all:frontend/out` to match `distDir: "out"`; nothing in the original docs pinned this.
- `scan_jobs.name` is `NOT NULL` but no input provides it, so `CreateJob` synthesizes it from the first seed's root domain plus a timestamp.

## Non-negotiable behaviour (from the 12-point cross-check, `02` §3)

These are the failure modes the design exists to prevent. Violating one is a P0 bug, not a style nit.

1. **Never compare hosts by stripping `www.`.** Always `publicsuffix.EffectiveTLDPlusOne`; `.co.th`, `.ac.th`, `.or.th`, `.com.au` break naive logic. Same helper everywhere, including WHOIS.
2. **No dynamic route segments in the frontend.** `output: 'export'` breaks `/job/[id]`. Single dashboard page + Zustand/query params only.
3. **Never touch the Wails runtime at build time.** Everything that imports generated bindings needs `'use client'` plus a `typeof window !== 'undefined' && window.go` guard, funnelled through `frontend/src/lib/wails-bridge.ts` (with a mock fallback so `npm run dev` works in a plain browser).
4. **Never download Chromium.** `launcher.LookPath()` for an installed Chrome/Edge; `OnShutdown` must call `browser.Close()` + `launcher.Kill()` so no `chrome.exe` survives on Windows.
5. **Hijack and fail `image`, `media`, `font`, `stylesheet`** requests in the renderer. Keep `document`, `script`, `xhr`, `fetch`.
6. **A RDAP `404` is not proof of availability** for TLDs outside the IANA bootstrap list. `.th`/`.co.th`/`.in.th`/`.or.th`/`.ac.th` must fall back to raw TCP WHOIS on `whois.thnic.co.th`; ambiguous results become `MANUAL_CHECK`, never `AVAILABLE`. A false `AVAILABLE` is the most damaging bug this product can have.
7. **403 / 429 / 503 are `BLOCKED_WAF`, never `BROKEN_404`.** `DEAD_DOMAIN` requires 2 retries plus a `net.LookupNS` verification.
8. **All SQLite writes go through one writer channel** with batched transactions (flush at 50 rows or 500 ms), WAL, `busy_timeout=5000`. No ad-hoc writes from goroutines.
9. **Cap events at 4/second (250 ms).** Tables are server-side paginated from SQLite; a 20k-row array in Zustand is a bug.
10. **Normalize URLs before queueing:** drop fragments, strip `utm_*`/`fbclid`/`gclid`/`mc_cid`/`mc_eid`/`ref`, sort remaining query params, reject URLs > 250 chars, skip non-page extensions.
11. **Two-level caching:** HTTP status per `target_url`, RDAP/Wayback per `target_root_domain`, 24 h TTL, so external APIs are hit once each.
12. **Per-host rate limiting with random jitter** (contract defaults `MinDelayMs=500`, `MaxDelayMs=1200`; the 1,500 ms figure in `02` is an example, not a default) and a realistic User-Agent. The tool must not get the user's IP banned.

Also enforced by design: Cloudflare/CAPTCHA are recorded as `BLOCKED_WAF` and skipped, never bypassed.

## Testing expectations

`06` §2 defines the acceptance matrix. Tests are behavioural, table-driven, offline (`httptest.NewServer`, mocks) — no test may hit the real internet or it is treated as flaky.

Cases that are explicitly required:

- `urlutil`: `blog.example.co.th` vs `shop.example.co.th` → same root; `example.co.th` vs `other.co.th` → different; tracking params and fragments stripped.
- `extractor`: link inside `<article>` → `CONTENT`; inside `<footer>` → `BOILERPLATE`; `rel="noopener sponsored"` → `nofollow`; `<a><img alt="Banner Logo"></a>` → anchor `Banner Logo`.
- `status`: 200→`ACTIVE_200`; 404/410→`BROKEN_404`; 403/429/503→`BLOCKED_WAF` (asserting it is *not* `BROKEN_404`); HEAD 405 → GET fallback → `ACTIVE_200`.
- `whois`: an RDAP-unsupported TLD must reach TCP WHOIS or return `MANUAL_CHECK`; asserting `AVAILABLE` from RDAP 404 is a failing test.
- `sqlite`: 20 concurrent goroutines through the writer channel → no `SQLITE_BUSY`, zero lost rows.
- Smoke: `JS_RENDER` must find at least as many links as `FAST_HTTP` on a Next.js site; no orphan `chrome.exe` after closing the window mid-scan; resume starts at page 11 after stopping at 10/30; exported `.xlsx` opens in Excel with Thai anchor text intact.

A clean race detector run is a release gate, conditional on a machine with a C toolchain (see the commands section). Every milestone still gates on `go test ./...` + `go vet ./...` and on the deterministic 20-goroutine writer test.

## Working in parallel (Swarm / Arena)

`07-swarm-and-arena-playbook.md` and `prompts/` define a multi-agent protocol. If you split work across agents, honour the **File Ownership Matrix**: each agent writes only its own files and treats everything else as read-only.

| Agent | Owns |
| :-- | :-- |
| Agent-1 Foundation | `main.go`, `wails.json`, `go.mod`, `internal/models/*`, `internal/storage/*`, `internal/logger/*` |
| Agent-2 Crawler Core | `internal/crawler/{urlutil,sitemap,extractor,engine,fetcher_http}.go` |
| Agent-3 JS Renderer | `internal/crawler/{renderer,browser_manager}.go` |
| Agent-4 Intelligence | `internal/checker/{status,whois,rdap_bootstrap,wayback,pipeline}.go` |
| Agent-5 Bridge & Export | `app.go`, `internal/events/broadcaster.go`, `internal/exporter/*` |
| Agent-6 Frontend | `frontend/**` except generated `wailsjs/` |

Ordering follows `00-build-plan.md` §3 (M0–M9), not the old wave order: contracts and storage first, then URL/extractor, then the intelligence checkers (so the zero-false-`AVAILABLE` tests lock in before anything depends on them), then the crawl engine, renderer, bridge, and frontend; the frontend foundation can run in parallel right after M0. Cross-module seam: the crawler engine declares the `PageRenderer` interface that the renderer implements. `go.mod` belongs to the foundation agent, and nobody runs `go mod tidy` before the final milestone.

Review criteria: findings must be stated as `[P0/P1/P2] | file:line | failure scenario | fix`. P0 means build-blocking (race, false `AVAILABLE`, build break). Approval requires P0 = 0 plus the milestone gates in `00-build-plan.md` §3.

## Conventions

- Go: package-per-concern under `internal/`, interfaces owned by the consumer (the crawler engine declares `PageRenderer`), errors wrapped and logged via `slog` — a swallowed error (`_ = err`, empty `catch`) is a review finding.
- Everything that touches network or browser takes a `context.Context` and must abort on cancellation.
- JSON tags are camelCase, SQL columns are snake_case. The mapping between the two is explicit, not inferred.
- Frontend: `'use client'` on anything crossing the Wails boundary; `frontend/src/lib/wailsjs/` is Wails-generated and must never be hand-edited.
- The `shadcn` skill is installed at `.agents/skills/shadcn` (symlinked into `.crush/skills/shadcn`). Load it before writing UI. Its rules are binding and are written into `docs/05` §4: semantic tokens only, no raw palette colors, no manual `dark:` overrides, `gap-*` never `space-y-*`, `size-*` for equal dimensions, `cn()` for conditional classes, `FieldGroup`+`Field` for forms, `TabsTrigger` inside `TabsList`, a Title on every Dialog, `data-icon` on icons in buttons, and `Badge`/`Alert`/`Empty`/`Skeleton`/`Separator`/`Progress` instead of custom markup. Status colors come from `--status-*` CSS variables in the single `globals.css`.
- Component source is `https://www.shadcn.io/ui`, installed through the shadcn CLI. **Tailwind v4 stays**: shadcn components are Tailwind-based, so "shadcn instead of Tailwind" is not a real option. shadcn.io is an independent project built on shadcn/ui; its MCP URL comes with Pro and carries a personal token, and its component pages say "Free with an account". If its items turn out to be auth-gated, use the built-in `@shadcn` registry and report the blocker. Never invent or embed a token.
- Exported `.xlsx` has exactly three sheets: `Available_Domains`, `Broken_Links_404` (content links first), `All_Outbound_Links`, styled with frozen header row, auto-filter, and Wayback/Ahrefs helper columns.