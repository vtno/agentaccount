# AgentAccount MVP Status

## Goal

Finalize every core MVP capability except OCR through small, ordered, independently reviewed pull requests. The finished stack must pass the non-OCR acceptance scenarios in [SPEC.md](SPEC.md), including real CLI and browser workflows plus inspected PDF and XLSX output, before it is presented for final review.

## Current state

- **Execution:** Accountant XLSX export is complete in PR #60 and awaiting user review along with PR #57, PR #58, and PR #59; dashboard and reporting remain next after the stack is merged. Do not merge without explicit instruction.
- **Latest branch:** `feat/accountant-xlsx-export` in `/home/vtno/Work/kimi-accounting/mvp-accountant-xlsx-export`.
- **Latest PR head:** `12a6557` (`1cd6e54` from PR #59 is the fixed review base).
- **Latest PR:** [#60 — Add accountant XLSX export](https://github.com/vtno/agentaccount/pull/60)
- **PR target:** `feat/sales-adjustment-web` (PR #59)
- **Stack:** PR #2 targets `main`; the open stack currently contains 58 PRs through #60, all open, pushed, and `MERGEABLE`. Nothing in the current stack has been merged.
- **Review:** PR #57 passed independent Standards and Spec reviews. PR #58 resolved prior findings—including XRef resource budgets (`9d61d43`), XRef keyword token-kind checks, aggregate `/ObjStm` limits, embedded-file bypass names, image dimension pre-checks, sales PDF logo/status layout, browser HTML error and per-route multipart limits, API/CLI `web_url` and `next_actions`, transactional `Before`/`After` audit snapshots, and `PaymentDirectionMatches` deduplication (`6805ca6`)—and passed fresh independent Standards and Spec re-reviews on `39ca5d4...6805ca6` with zero hard violations or missing/wrong in-scope requirements. An optional long-parameter-list maintainability smell, minor baseline duplication smells, and three non-exploitable `pdf.go` token-kind edge cases remain intentionally unfixed. PR #59 passed fresh independent Standards and Spec reviews on `6805ca6...1cd6e54` with zero hard violations, missing/wrong in-scope requirements, real bugs, or optional smells. PR #60 resolved findings covering htmx creation/status updates, recoverable idempotent job lifecycle and active-replay coordination, linked tax-invoice metadata, global Tax ordering, and duplicate-submit prevention; it passed a fresh independent Standards and Spec review on `1cd6e54...12a6557` with zero hard violations, missing/wrong in-scope requirements, real bugs, or optional smells.
- **Verification:** PR #58 head `6805ca6` passed the pre-commit suite, three full shuffled runs (`-shuffle=5101`, `-shuffle=5202`, and serial `-p=1 -shuffle=5303`), focused `document`/`pdf`/`accounting`/`sqlite`/`agent`/`httpapi` tests, `go vet ./...`, `go build ./...`, `gofmt -l .`, and `git diff --check`. Real compiled-CLI, SQLite/local-storage, and browser workflows passed during PR verification. An unchanged real-browser test (`TestRealBrowserPurchaseReceivingWorkflow`) hit one transient timeout during an earlier parallel package run, passed on focused rerun, and passed across all final full runs. PR #59 head `1cd6e54` passed the pre-commit and commit suites, three full shuffled runs (`-shuffle=6101`, `-shuffle=6202`, and serial `-p=1 -shuffle=6303`), focused HTTP/SQLite, sales-regression, and real-Chromium adjustment workflows, `go vet ./...`, `go build ./...`, `gofmt -l .`, and `git diff --check`; the independent reviewer also passed a full `go test ./... -count=1`. An unchanged supplier-payment browser assertion failed once during an earlier concurrently executed seed-`6101` attempt, then passed unchanged on the required standalone run and the reviewer’s full run. PR #60 head `12a6557` passed the pre-commit and commit suites, author runs (`-shuffle=7101`, `-shuffle=7202`, and serial `-p=1 -shuffle=7303`), fresh independent reviewer runs (`-shuffle=8101`, `-shuffle=8202`, and serial `-p=1 -shuffle=8303`), focused recovery/race, SQLite, HTTP, real-Chromium, and compiled-CLI workflows, `go vet ./...`, `go build ./...`, `gofmt -l .`, and `git diff --check`. Real API/SQLite workbook generation passed parse-back, reconciliation, checksum, and OOXML safety inspection, plus LibreOffice 26.8.3.1 headless opening and PDF export; Microsoft Excel was unavailable on Linux. Unrelated existing browser tests flaked under load during some earlier runs, then passed unchanged on focused and complete reruns. The complete cross-feature MVP acceptance run has not happened yet.

## Implemented

### Expense tracking and supplier settlement

- Expense drafts, categories, projects, suppliers, multi-line allocations, and validation.
- Submit, approve, reject, audit history, and approved-expense semantics.
- Outgoing supplier payments, partial allocations, balances, and reversals.
- API, agent CLI, and shared server-rendered web workflows.

### Purchasing

- Purchase-order drafts, updates, issue, close, and void lifecycle.
- Quantity-only goods receiving.
- Supplier-bill `fulfills` links that prevent a purchase order and its bill from being counted twice.
- API, CLI, web workflows, and Thai/English purchase-order PDF generation.

### Shared master data and settings

- Company profile and document-numbering settings, including an owner-only editor.
- Customers, suppliers, and dual-role contacts.
- Items/services, projects, categories, and payment accounts.
- Domain rules, SQLite persistence, API, CLI, and web list/create workflows.
- Shared layout, forms, lists, filters, toolbars, and document relationships.

### Sales and customer settlement

- Quotations and invoices with exact THB satang calculations and decimal quantity/rate parsing.
- Draft creation, list/get/update, filtering, sorting, and pagination.
- Quotation sent/accepted/rejected lifecycle and accepted-only invoice conversion.
- Invoice issue/void lifecycle, immutable issued snapshots, numbering, and relationships.
- Incoming-payment preview, recording, history, balances, and reversal.
- Actual cash tracked separately from withholding; API, CLI, web, and canonical links.

### Receipts and tax invoices — API, CLI, web, and PDF delivered

- Draft → issued → void lifecycle in the domain and SQLite persistence.
- Numbering, issued snapshots, document relationships, and explicit tax dates.
- Validation against actual source-invoice payment allocations, including partial reversals.
- Receipt/tax-invoice copies excluded from ordinary sales-total aggregation.
- Dedicated creation APIs, strict fiscal JSON, idempotent mutations, filters, audit endpoints, and valid next actions.
- `receipt` and `tax-invoice` CLI create/list/get/audit/issue/void commands through the HTTP API.
- Permission-checked browser creation, issue/void confirmations, payment snapshots, source links, and audit history.

### Sales credit/debit adjustments — domain, persistence, API, CLI, web, and PDF delivered

- Credit and debit notes against same-company issued invoices and tax invoices, with `adjusts` relationships, reasons, positive delta lines, original/revised/source-line snapshots, and exact signed tax/total impact.
- Draft → issued → void lifecycle with permissions, optimistic versions, idempotency, audit history, and transactional credit/debit-note numbering.
- Signed issued-sales recognition: source invoices count once, credits are negative, debits are positive, and drafts, voids, quotations, tax invoices, and receipts are excluded.
- Immediate-source and root-invoice eligibility revalidated at creation and issue; active issued adjustments block source/root void until the adjustments are voided.
- No changes to source snapshots, invoice balances, payment allocations, or settlement history.
- SQLite migration `021`, company-scoped relationships and foreign keys, plus migration, lifecycle, concurrent-numbering, and replay coverage.
- Dedicated `POST /api/v1/credit-notes` and `POST /api/v1/debit-notes` creation endpoints with strict decimal-string JSON, idempotency, and complete source, reason, sign, original/revised/difference, and signed-total responses.
- Shared sales list/get/audit/issue/void endpoints with authorization, expected versions, audit history, and valid next actions.
- `credit-note` and `debit-note` CLI create/list/get/audit/issue/void commands through the HTTP API, with file/stdin input and stable JSON/error behavior.
- Real HTTP/SQLite and compiled-CLI lifecycle coverage for both adjustment types, including invoice and tax-invoice sources.
- Permission-checked browser creation with domain-backed previews and htmx line editing, source-line original/revised/difference and signed-total review, list/detail integration, audit history, issue/void confirmations, idempotent replay/conflict recovery, and real HTTP/SQLite/Chromium coverage delivered in PR #59.

### Sales and fiscal PDFs — API, CLI, and web delivered

- Thai/English A4 PDFs for quotations, invoices, receipts, tax invoices, credit notes, and debit notes, with embedded Thai fonts, multipage tables, amount-in-words, status markings, exact totals, and signed adjustment impacts.
- Saved-draft previews, immutable non-draft snapshots, original/copy designation, safe filenames, and internal-note exclusion, following the supplied invoice reference and purchase-PDF conventions.
- Issuance-time receipt snapshots of complete outstanding cash and withholding, including unselected allocations and reversals; migration `022` reconstructs historical balances using nanosecond-correct chronological cutoffs.
- Permission-checked `GET /api/v1/sales/{id}/pdf` and `GET /sales/{id}/pdf` downloads, browser preview/original/copy controls, and optional validated `copy` selection.
- `sales pdf`, `receipt pdf`, `tax-invoice pdf`, `credit-note pdf`, and `debit-note pdf` commands with bounded downloads, file/JSON output, SHA-256 metadata, and stable purchase CLI compatibility.
- Real HTTP/SQLite, browser, and compiled-CLI coverage for all six document types, plus Poppler-backed visual goldens for long Thai names, multiline descriptions, and multiple pages.

### Private evidence and company assets — API, CLI, web, and PDF delivered in PR #58

- Company-scoped private attachments for expenses and both incoming and outgoing payments, with role checks, browser CSRF protection, per-route multipart size limits, HTML browser error rendering, transactional audit events, and authorized list/view/download workflows (`web_url` and `next_actions` included).
- PDF, PNG, and JPEG evidence up to 10 MiB; PNG/JPEG company logo, signature, and stamp assets up to 2 MiB (with pre-decode dimension bounds), managed by owners through company settings.
- Local-disk storage under `storage/` by default, configurable with `serve -storage-dir`; opaque generated keys, bounded streaming, SHA-256 metadata, restrictive permissions, atomic immutable writes, and no public static URLs.
- SQLite migration `023` stores attachment metadata, current company-asset references, and issued-document asset snapshots without exposing storage keys through the API.
- `attachment` CLI upload/list/get/download commands, `settings asset` commands, and shared browser evidence/company-asset controls with exact-byte download coverage.
- Asset-aware purchase and sales PDFs use current asset references for drafts and immutable issuance-time references for issued documents without overlapping draft/void status labels. Replaced assets remain retained, and legacy asset-free documents keep their existing rendering.
- Files currently have indefinite retention and no delete workflow. Active-PDF inspection handles escaped names, bounded object streams, indirect stream lengths, and XRef resource budgets; unsupported or uninspectable encodings fail closed rather than bypassing validation.

### Accountant XLSX export — read model, persistence, API, CLI, and web delivered in PR #60

- Company-scoped, reconciled export reads with inclusive periods, document/tax-date bases, company time zones, document type/status filters, deterministic ordering and filter metadata, Thai text, and exact satang values.
- Exactly seven visible schema-1.0 sheets in the required order: `ExpenseReport`, `Sales`, `ExpenseLines`, `Payments`, `Tax`, `Summary`, and `Manifest`, including empty-sheet headers and row counts.
- Exact `ExpenseReport` rows 1–6 and A:T schema, merged currency groups, freeze panes, filters, native dates/numbers/rates, blank missing values, and formula-safe untrusted text; no formulas, macros, external links, or hidden sheets.
- Approved expenses and issued sales with signed adjustments, line/category reconciliation, linked tax-invoice metadata, payment allocations and negative reversals, and explicit cash, withholding, outstanding, and net-cash summary measures.
- Owner/accountant authorization, optional confirmed internal notes, idempotent export jobs, coordinated active generation, abandoned-job recovery, cancellation persistence, 24-hour expiry, SHA-256 checksums, and generation/download audit events; SQLite migration `024` also freezes expense account mappings at approval.
- Preview/create/get/download APIs with stable JSON and next actions; `export preview`, `create`, `get`, and `download` CLI commands with validated, no-clobber workbook downloads.
- Shared browser builder with worksheet/granularity/count/exclusion previews, htmx creation and automatic status updates, native fallback, CSRF protection, duplicate-submit prevention, reconciliation metadata, and authorized downloads.
- Maintained pure-Go Excelize `v2.11.1` isolated behind `xlsxexport.Renderer`; exports include all matching rows independent of UI pagination up to a validated 50,000-row per-sheet limit, with in-memory workbook generation and SQLite BLOB persistence.

## Remaining implementation order

1. **Finish dashboard and reporting**
   - Reuse shared layout and UI components rather than introducing parallel page patterns.
   - Make date bases and document states explicit.
   - Count approved supplier bills/expenses only once, exclude open purchase-order commitments from expenses, and separate actual cash from outstanding and withholding amounts.
   - Reconcile dashboard results with stored records and XLSX output.

2. **Add deterministic fictional demo data**
   - Provide an idempotent seed command with realistic synthetic Thai/English data.
   - Cover expenses, purchasing, sales, partial payments, fiscal documents, adjustments, and representative history.
   - Keep real business examples and private evidence out of fixtures.

3. **Run final non-OCR acceptance**
   - Exercise every applicable scenario in [SPEC.md §5](SPEC.md) with real builds and synthetic fixtures.
   - Run CLI and browser workflows, authorization and invalid-transition checks, idempotency/concurrency checks, and snapshot-stability checks.
   - Inspect generated PDFs and the XLSX workbook; reconcile them with the UI and stored data.
   - Present the ordered PR stack for user review. Do not merge without explicit instruction.

## Explicitly excluded

- OCR-assisted entry is deferred as the bonus feature.
- No CSV export, bank execution or feeds, payroll, full double-entry ledger, inventory valuation, multi-currency support, or e-tax filing.

## Decisions still open

These do not prevent the next implementation slice, but must be settled at the relevant step:

- Adjustment cumulative-limit policy: each credit is currently bounded against its source, but separately issued notes can collectively exceed it; a cross-note cap requires an explicit accounting decision.
- Attachment deletion and retention beyond the current indefinite-retention MVP behavior; unusually encoded PDFs that cannot be inspected conservatively are rejected.
- Seed command shape and the demo database reset/overwrite policy.
- Final end-to-end acceptance results.

Before real business use, the production reviews in [SPEC.md §8](SPEC.md) remain necessary: Thai accounting/tax review, role and self-approval policy, numbering/void/closed-period policy, and—if OCR is later enabled—provider, privacy, retention, and consent decisions.

## Next action

Review and merge the ordered 58-PR stack (#2 through #60) when ready; do not merge without explicit instruction. After merging, start **dashboard and reporting** with shared UI components, explicit date bases/document states, no duplicate expense recognition, separate cash/outstanding/withholding measures, and reconciliation against stored records and the XLSX read model.
