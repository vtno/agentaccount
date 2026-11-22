# Technology Stack

- **Status:** Accepted for the MVP
- **Primary constraints:** Simple distribution, fast compilation, one application language where practical, a JSON-first agent CLI, and a browser UI for people.

## 1. Decision

Ship **one Go binary** that contains both the agent CLI and the web server. Use server-rendered HTML with htmx and selective vanilla JavaScript instead of a single-page application or Go WebAssembly.

```text
Go CLI ───────────> versioned HTTP API ───┐
                                          ├─> domain/accounting use cases ─> SQLite
Browser ──────────> Go web handlers ──────┘
                           │
                           └─> HTML + htmx + embedded CSS/JavaScript
```

Both interfaces call the same authorization and business operations defined in [code-design.md](code-design.md). Neither interface implements financial calculations independently.

## 2. Selected stack

| Concern | Selection | Reason |
|---|---|---|
| Application language | Go | One language for domain logic, server, CLI, tests, PDF/XLSX coordination, and adapters. |
| Executable | One `agentaccount` binary with `serve` and CLI commands | Simple installation and one versioned artifact. |
| Agent interface | Go CLI acting as a thin HTTP client | Consistent local/remote authentication and behavior; no second persistence path. |
| HTTP server | Go `net/http` | Standard library, explicit behavior, minimal framework overhead. |
| Server rendering | Go `html/template` | Automatic contextual escaping, no template generator, no frontend build. |
| Browser interaction | htmx plus small vanilla JavaScript modules | Partial updates and form workflows without SPA infrastructure. |
| Styling | Plain CSS using [style.md](style.md) tokens | No Node or CSS compilation step. |
| Browser/API assets | Go `embed.FS` | Templates, migrations, CSS, JavaScript, icons, and fonts ship inside the binary. |
| Persistence | SQLite through `database/sql` | Suitable for the single-company MVP and simple file-based deployment. |
| JSON API | Versioned `/api/v1` endpoints | Stable CLI/agent integration and transport isolation. |
| XLSX | Mature pure-Go workbook library behind an export adapter | One accountant workbook following the self-contained worksheet schema in `data.md`; no CSV exporter. |
| PDF | `go-pdf/fpdf` behind an adapter port | Pure-Go PDF generation with embedded TTF fonts preserves the static binary and multilingual output without a browser or external runtime process. |
| OCR | Go adapter packages behind domain ports | Replaceable providers without affecting business logic. |
| Tests | `go test ./...` | One normal command for unit, architecture, integration, and CLI/API tests. |

Use the standard library first. Add a dependency only for a demonstrated need, pin it through `go.mod`/`go.sum`, and record why it is necessary. Vendor the browser htmx asset at a fixed version with its license; do not depend on a CDN for normal operation.

## 3. Binary and process model

Build and run the application with:

```sh
go build -o agentaccount ./cmd/agentaccount
./agentaccount serve
```

The same executable provides agent commands:

```sh
agentaccount invoice get INV-123 --output json
agentaccount export create --from 2026-11-01 --to 2026-11-30 --output json
```

The server and CLI may be built from one `main` package. `main` selects a subcommand, constructs only the required dependencies, and delegates to the CLI or HTTP adapter.

By default, `serve` binds to `127.0.0.1`. Remote exposure requires an explicit listen configuration and appropriate authentication/TLS deployment decisions.

The CLI communicates with the configured HTTP server rather than opening SQLite directly. This means the server must be running, but it avoids divergent authorization, locking, and deployment behavior. The CLI can target localhost or a remote installation with the same command surface.

Configure the server URL and credential through environment variables or a permission-restricted config file. Do not require secrets in command-line arguments, logs, shell history, or committed files.

## 4. Agent CLI contract

The CLI is non-interactive and JSON-first. It is not a terminal UI and agents never need to scrape human-formatted tables.

Example commands:

```sh
agentaccount invoice create --input draft.json --output json
agentaccount invoice preview-totals --input draft.json --output json
agentaccount invoice issue INV-123 --idempotency-key KEY --output json
agentaccount expense approve EXP-123 --output json
agentaccount export create --from 2026-11-01 --to 2026-11-30 --output json
```

Requirements:

- `--output json` emits one documented JSON result on stdout.
- Diagnostics go to stderr and never corrupt stdout JSON.
- Exit codes distinguish success, validation failure, authentication/authorization failure, not found, conflict, provider failure, and internal failure.
- Responses include relevant record IDs, versions, statuses, material totals, and valid next actions.
- Consequential mutations accept idempotency keys and expected source revisions where applicable.
- Input and output schemas are explicit and versioned independently of Go struct field names.
- Human-readable tables are optional and separate from the stable agent contract.
- Confirmation policy and role checks remain those in [usage.md](usage.md); a CLI flag never grants additional permission.

Start with Go's standard `flag` package. Introduce a CLI framework only if the subcommand tree makes standard-library parsing genuinely difficult to maintain.

## 5. Web interface

### Server-rendered pages

Use `net/http` handlers and `html/template` for full pages. Browser actions and `/api/v1` handlers may use different transport representations, but they MUST invoke the same use cases.

Use htmx for:

- List filtering, sorting, and pagination.
- Draft autosave/explicit save and validation feedback.
- Line-item additions/removals and server-side total previews.
- Expense submission/approval workflows.
- Related-document and payment panels.
- Export creation and job-status updates.

Financial calculations run on the server. Browser code may display a result but never becomes the authoritative implementation of totals, tax, withholding, or settlement.

Use small vanilla JavaScript modules only for browser-native interactions that htmx does not handle well:

- OCR evidence zoom, pan, page navigation, and source-region highlighting.
- Accessible dialogs, focus restoration, and keyboard enhancements where native HTML is insufficient.
- Charts with a corresponding accessible text/table representation.
- PDF preview controls if the browser's native viewer is insufficient.

Do not introduce a JavaScript package manager, bundler, transpiler, hydration step, or frontend framework for the MVP. Write JavaScript as browser modules and embed the resulting static files directly.

### Templates and security

- Preserve `html/template` autoescaping; never bypass it for untrusted party, document, OCR, or attachment data.
- Parse embedded templates and static assets at startup so missing assets fail immediately.
- Use same-origin browser requests by default, avoiding unnecessary CORS configuration.
- Protect cookie-authenticated mutating browser requests against CSRF.
- Set explicit upload size/media limits and never serve private evidence from a public static directory.
- Keep API authentication and browser session authentication distinct at the transport edge while sharing core authorization.

## 6. Persistence and distribution

SQLite keeps the initial deployment to one application process plus persistent database/evidence files. Database migrations are versioned and embedded with the application.

The SQLite driver is the remaining distribution-sensitive choice:

- A pure-Go driver supports `CGO_ENABLED=0` builds and simpler cross-compilation, but may increase build time or dependency size.
- A CGo driver can be efficient and mature, but requires a C toolchain and complicates static/cross-platform builds.

Evaluate the chosen driver with a real build and the concurrency tests before promising static binaries. Do not claim `CGO_ENABLED=0` compatibility until that build passes. The rest of the application should not depend on driver-specific types.

The accountant export is one XLSX workbook; CSV is not implemented in the MVP. Select the pure-Go XLSX library through a small spike covering build impact, worksheet styles, large exports, native cell types, and safe string handling. Generate every worksheet directly from the self-contained schema in [data.md](data.md) and use only fictional fixtures. Both the UI and workbook adapter consume the same export read model, and workbook output must reconcile with it.

PDF generation, XLSX generation, OCR providers, and evidence storage remain behind ports. Start OCR only after manual entry works, and keep third-party document processing subject to the privacy requirements in `SPEC.md`.

## 7. Build and verification

The normal verification commands are:

```sh
go test ./...
go build -o agentaccount ./cmd/agentaccount
```

The test suite includes:

- Domain and use-case tests with handwritten fakes.
- Package-import architecture checks.
- SQLite contract and concurrency tests.
- HTTP/API tests using `net/http/httptest`.
- CLI tests that assert JSON schemas, stderr, and exit codes.
- Template/output tests for escaped content and critical workflows.
- PDF/XLSX adapter tests with synthetic Thai/English fixtures, including workbook round trips and Excel/LibreOffice compatibility checks.
- A small number of real-browser end-to-end checks for htmx and OCR interactions; choose the browser automation adapter when implementation begins.

No Node-based build or runtime is required. A real browser is still required to verify the final human interface; server-rendered HTML alone does not prove browser behavior.

## 8. Alternatives and change triggers

| Alternative | Why it is not the MVP default |
|---|---|
| Go WebAssembly UI | Adds WASM tooling, larger browser payloads, browser-integration friction, and a smaller UI ecosystem without improving distribution enough. |
| React/Svelte SPA | Introduces another application language, Node tooling, separate builds, and more deployment complexity. |
| Fyne/Gio desktop app | Conflicts with the browser-based UI requirement and does not simplify agent/remote access. |
| templ | A good type-safe Go-template option, but `html/template` avoids a generation step until template complexity justifies the change. |

Revisit the stack only for measured limitations:

1. Prefer small JavaScript modules when an interaction exceeds htmx's strengths.
2. Consider `templ` when template type safety and reuse become maintenance problems.
3. Consider an SPA only if a substantial part of the UI—not one difficult screen—requires client-heavy state that server rendering cannot support cleanly.
4. Reconsider SQLite only for demonstrated concurrency, deployment, or multi-company requirements rather than anticipated scale.

Until then, optimize for one Go codebase, one binary, fast local builds, and two thin interfaces over the same business rules.
