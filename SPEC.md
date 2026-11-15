# Kimi Accounting — Product and Engineering Specification

- **Status:** Draft
- **Audience:** Product, design, engineering, and accounting reviewers
- **Normative language:** **MUST**, **SHOULD**, and **MAY** indicate required, recommended, and optional behavior respectively.

## 1. Goal

Build a web-based business document and expense tracker for a single Thai company operating in THB. The product MUST help a user manage selling and purchasing workflows, generate consistent PDF documents, and give an accountant a complete, traceable XLSX export.

The product is **agent-first**: an agent can perform the same supported workflows as the web interface through typed tools, while the user reviews financial meaning, approvals, and consequential actions. The browser remains the visual source of truth for documents, balances, evidence, and history.

OCR-assisted bill and receipt entry is a bonus capability. It SHOULD accelerate data entry but MUST NOT be a prerequisite for the core workflows or automatically approve an expense or record a payment.

## 2. User outcomes

- A business owner can distinguish sales, approved expenses, outstanding amounts, and actual cash movement.
- A salesperson can create a quotation or invoice, issue a PDF, and track customer settlement.
- A purchaser can issue a purchase order, capture a supplier bill, and track supplier settlement without double-counting the purchase.
- A preparer can enter expenses manually or review OCR suggestions with the source evidence visible.
- An approver can approve or reject submitted expenses with an auditable decision.
- An accountant can export all matching documents, expense-line allocations, tax details, and payment allocations for a selected period.
- An agent can prepare work, explain missing information, and execute authorized actions without bypassing permissions or review.

## 3. Scope

### 3.1 Core MVP

**Sell**

- Optional quotation → invoice → one or more customer payment allocations → receipt.
- Tax invoice and linked credit/debit adjustments where required by the approved workflow.
- Partial and multiple payments, outstanding balances, and separately tracked withholding.
- Issued-document snapshots, unique numbering, void/correction history, and PDF output.

**Buy**

- Purchase order → optional goods receipt → supplier bill/expense → approval → one or more supplier payment allocations.
- Direct expense entry when no purchase order or goods receipt is needed.
- Supplier evidence, expense categories, tax and withholding fields, outstanding balances, and PDF output for business-issued documents.

**Shared**

- Company profile, customers, suppliers, items/services, projects, categories, payment methods, and numbering sequences.
- Basic role-based access, attachments, document relationships, dashboard, filters, and audit events.
- One accountant XLSX workbook with explicit filters, stable worksheet schemas, reconciliation metadata, and all rows across pagination.
- Thai and English text in stored data and generated PDFs.

### 3.2 Bonus: OCR-assisted entry

- Upload a supplier bill or receipt image/PDF.
- Extract supplier, document date and number, line hints, totals, tax, and a suggested category when available.
- Show source and suggestions side by side; allow correction or fully manual entry.
- Preserve extraction provenance and corrections. Never auto-approve, auto-pay, or treat OCR output as verified truth.

### 3.3 Non-goals

The MVP does not provide a full double-entry general ledger, bank feeds, real bank transfers, payroll, inventory valuation, multi-currency operation, e-tax filing, or a comprehensive Thai tax engine. Goods receiving records quantities only. PDF and XLSX output are document and handoff mechanisms, not claims of legal or accounting compliance.

## 4. Product invariants

1. **Documents and money are different events.** A quotation or purchase order is not income or an expense; an approved expense is not necessarily paid; an invoice is not evidence of cash received.
2. **No duplicate recognition.** A linked invoice/tax invoice/receipt chain represents one sale. A purchase order and its linked supplier bill MUST NOT both contribute to expense totals.
3. **Issued history is stable.** Issued documents retain company, counterparty, line, tax, and total snapshots. Later master-data edits MUST NOT alter them.
4. **Settlement is explicit.** Payments and allocations are separate records. Cash, expected withholding, confirmed withholding, and outstanding balances remain distinct.
5. **Financial math is exact.** Implementations MUST use decimal arithmetic, defined precision, and a versioned rounding policy—not binary floating-point.
6. **Consequential actions are controlled.** Issuing, approving, voiding, exporting sensitive data, and recording payments require authorization and an audit event. Agent access has no special exemption.
7. **Evidence remains private.** Real business examples MUST NOT become public fixtures or be sent to an OCR/AI provider without an explicit privacy decision and permission.

Detailed rules live in [references/data.md](references/data.md).

## 5. Acceptance criteria

The MVP is demonstrably complete when all of these scenarios pass with synthetic fixtures:

1. Create and issue a quotation, convert an accepted quotation to an invoice, receive two payments, issue linked receipts, and verify that every PDF and balance agrees with stored data.
2. Issue a purchase order, optionally record receiving, link one approved supplier bill, record payment, and verify that reports count only the bill as an expense.
3. Enter an expense with multiple categories, submit and approve it, and verify that draft/submitted/rejected expenses are excluded from approved-expense totals.
4. Export a multi-page result as one XLSX workbook and verify the `ExpenseReport` layout, per-sheet row completeness, deterministic ordering, Thai text, satang-precision monetary values, safe spreadsheet handling, and reconciliation with the UI.
5. Repeat issuance and payment requests and attempt concurrent numbering without creating duplicate documents, payments, or numbers.
6. Verify that issued PDFs remain unchanged after company or contact edits and that unauthorized or invalid state transitions are rejected.
7. For the bonus slice, upload a synthetic receipt, correct imperfect OCR output, approve manually, and verify provenance and audit history. OCR failure must leave manual entry usable.

## 6. Implementation map

| Reference | Defines |
|---|---|
| [Data model and relationships](references/data.md) | Aggregates, fields, relationships, state machines, financial invariants, snapshots, OCR provenance, and export granularity. |
| [Architecture and code design](references/code-design.md) | Hexagonal boundaries, ports and adapters, dependency rules, transactions, testing, and automated architecture checks through a versioned Git hook and CI. |
| [Technology stack](references/tech-stack.md) | Single-binary Go distribution, JSON-first agent CLI, Go HTTP server, server-rendered web UI, SQLite, embedded assets, and build decisions. |
| [Agent and web usage](references/usage.md) | Agent tool contract, confirmations, web information architecture, core workflows, dashboard semantics, roles, and export interaction. |
| [Visual style](references/style.md) | Design principles, tokens, typography, layout, components, accessibility, and responsive behavior derived from `ui-sample.jpg`. |

## 7. Supporting discovery material

These documents provide evidence and detailed output requirements; they do not expand the MVP unless this specification includes the capability:

- [PDF field matrix and rendering acceptance](../pdf-document-spec.md)
- [Detailed buy/sell flows](../document-flows.md)
- [Original MVP discovery](../mvp-spec.md)
- [Initial FlowAccount observations](../flow-account.md)
- [Document relationship visualization](../document-relationships.html)

The files under `examples/flowaccount/` are confidential local references. Use fictional data in tests, demonstrations, exports, and screenshots.

## 8. Decisions required before production use

- Thai-qualified accountant review of document names, tax timing, mandatory fields, VAT/withholding treatment, rounding, adjustment signs, and receipt/tax-invoice combinations.
- Final role permissions, including whether one user may prepare and approve the same expense.
- Numbering formats, void/reversal policy, retention requirements, and closed-period behavior.
- OCR provider, language support, upload limits, retention, hosting region, and explicit consent for third-party processing.

The MVP may proceed with clearly labeled synthetic data while these decisions are pending. Real business use requires the relevant reviews to be completed.
