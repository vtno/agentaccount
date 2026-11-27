# AgentAccount MVP Status

## Goal

Finalize every core MVP capability except OCR through small, ordered, independently reviewed pull requests. The finished stack must pass the non-OCR acceptance scenarios in [SPEC.md](SPEC.md), including real CLI and browser workflows plus inspected PDF and XLSX output, before it is presented for final review.

## Current state

- **Execution:** Sales credit/debit adjustment domain and SQLite persistence are complete and awaiting user review in PR #55. Adjustment API, CLI, and web delivery remain pending. Do not merge without explicit instruction.
- **Latest branch:** `feat/sales-adjustment-domain`
- **Latest reviewed commit:** `569388c` (`Enforce sales adjustment root invoice eligibility`)
- **Latest PR:** [#55 — Add sales credit and debit adjustments](https://github.com/vtno/agentaccount/pull/55)
- **PR target:** `feat/sales-fiscal-api-cli-web` (PR #54)
- **Stack:** PR #2 targets `main`; the open stack currently contains 53 PRs through #55. PR #55 is open, pushed, and mergeable. Nothing in the current stack has been merged.
- **Review:** PR #55 passed independent Standards and Spec reviews with no remaining findings after the review/fix loop. Earlier completed slices were also independently reviewed.
- **Verification:** The final PR #55 head passed the pre-commit suite, three full shuffled runs (including one package-serial run), focused domain and SQLite migration/concurrency/lifecycle tests, `go vet ./...`, `go build ./...`, and formatting/diff checks. The complete cross-feature MVP acceptance run has not happened yet.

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

### Receipts and tax invoices — API, CLI, and web delivered

- Draft → issued → void lifecycle in the domain and SQLite persistence.
- Numbering, issued snapshots, document relationships, and explicit tax dates.
- Validation against actual source-invoice payment allocations, including partial reversals.
- Receipt/tax-invoice copies excluded from ordinary sales-total aggregation.
- Dedicated creation APIs, strict fiscal JSON, idempotent mutations, filters, audit endpoints, and valid next actions.
- `receipt` and `tax-invoice` CLI create/list/get/audit/issue/void commands through the HTTP API.
- Permission-checked browser creation, issue/void confirmations, payment snapshots, source links, and audit history.
- **Not yet delivered:** sales and fiscal PDF output, which remains a later milestone.

### Sales credit/debit adjustments — domain and persistence delivered

- Credit and debit notes against same-company issued invoices and tax invoices, with `adjusts` relationships, reasons, positive delta lines, original/revised/source-line snapshots, and exact signed tax/total impact.
- Draft → issued → void lifecycle with permissions, optimistic versions, idempotency, audit history, and transactional credit/debit-note numbering.
- Signed issued-sales recognition: source invoices count once, credits are negative, debits are positive, and drafts, voids, quotations, tax invoices, and receipts are excluded.
- Immediate-source and root-invoice eligibility revalidated at creation and issue; active issued adjustments block source/root void until the adjustments are voided.
- No changes to source snapshots, invoice balances, payment allocations, or settlement history.
- SQLite migration `021`, company-scoped relationships and foreign keys, plus migration, lifecycle, concurrent-numbering, and replay coverage.
- **Not yet delivered:** adjustment API, CLI, and web workflows; adjustment PDF output remains part of the later sales/fiscal PDF milestone.

## Remaining implementation order

1. **Finish sales credit/debit adjustment delivery**
   - Domain and SQLite persistence are delivered in PR #55, including source links, signed tax/total impact, lifecycle, numbering, and sales/settlement invariants.
   - Add dedicated API and CLI workflows over the existing adjustment use cases.
   - Add permission-checked browser workflows, with independent Standards and Spec reviews for each slice.

2. **Generate sales and fiscal PDFs**
   - Render quotations, invoices, receipts, tax invoices, and adjustments as required by the specification.
   - Match the established invoice reference and reuse purchase PDF font, snapshot, and delivery conventions.
   - Verify Thai/English rendering, exact totals, stable issued output, and real downloaded files.

3. **Add private evidence and company assets**
   - Support private attachments for expenses and payments.
   - Add company logo, signature, and stamp assets needed by documents.
   - Enforce authorization, safe file handling, and evidence visibility in agent and web workflows.
   - Choose the storage adapter and retention/layout conventions before implementation.

4. **Implement the accountant XLSX export**
   - Produce one workbook with exactly these sheets: `ExpenseReport`, `Sales`, `ExpenseLines`, `Payments`, `Tax`, `Summary`, and `Manifest`.
   - Follow [references/data.md](references/data.md) exactly, including fixed `ExpenseReport` rows 1–4, grouped row 5, and 20 columns in row 6.
   - Export all matching rows across pagination with deterministic ordering, Thai text, satang precision, safe spreadsheet values, filters, and reconciliation metadata.
   - Select a maintained Go XLSX library consistent with the existing dependency policy. CSV is not part of the current MVP.

5. **Finish dashboard and reporting**
   - Reuse shared layout and UI components rather than introducing parallel page patterns.
   - Make date bases and document states explicit.
   - Count approved supplier bills/expenses only once, exclude open purchase-order commitments from expenses, and separate actual cash from outstanding and withholding amounts.
   - Reconcile dashboard results with stored records and XLSX output.

6. **Add deterministic fictional demo data**
   - Provide an idempotent seed command with realistic synthetic Thai/English data.
   - Cover expenses, purchasing, sales, partial payments, fiscal documents, adjustments, and representative history.
   - Keep real business examples and private evidence out of fixtures.

7. **Run final non-OCR acceptance**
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
- Attachment storage, size/type limits, retention, and private-download design.
- XLSX library selection and workbook streaming/temp-file behavior.
- Seed command shape and the demo database reset/overwrite policy.
- Final end-to-end acceptance results.

Before real business use, the production reviews in [SPEC.md §8](SPEC.md) remain necessary: Thai accounting/tax review, role and self-approval policy, numbering/void/closed-period policy, and—if OCR is later enabled—provider, privacy, retention, and consent decisions.

## Next action

Review PR #55 when ready. After user review and merge, start the **sales adjustment API and CLI slice** over the delivered domain and persistence interfaces, followed by the browser workflow, with independent reviews and continued preservation of sales and settlement invariants.
