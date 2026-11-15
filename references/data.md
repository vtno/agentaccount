# Data Model and Relationships

This document defines the logical data required by [the product specification](../SPEC.md). It does not mandate a database or ORM. Persistence MAY split or combine records, but it MUST enforce the stated ownership, cardinality, and integrity rules.

## 1. Conventions

- Every business record has an opaque unique `id`, `company_id`, `created_at`, `updated_at`, and optimistic `version`. Audit events and issued snapshots are immutable.
- Every query, relationship, attachment, job, and export MUST be scoped to one company. Cross-company references are invalid.
- Use `LocalDate` for document/payment dates and UTC timestamps for events. Store the company IANA time zone for reporting and period boundaries.
- Store THB monetary results as exact base-10 decimals with two fractional digits. API representations MUST use decimal strings, not JSON floating-point numbers.
- Quantities, unit prices, exchange-independent rates, and intermediate calculations use configured decimal precision. Store the applied rounding-policy version with each issued/approved document.
- Expected net, actual cash, withholding, tax, and outstanding amounts are separate fields. Never derive historical tax by rereading current master data.
- Enumerations below are product states, not claims about another accounting product or Thai law.

## 2. Entity overview

```text
Company ──< Membership >── User
Company ──< Contact / Item / Project / Category / PaymentAccount
Company ──< Document ──< DocumentLine
Document ──< DocumentRelation >── Document
Document ──< PaymentAllocation >── Payment
Document ──< Attachment
Expense (Document) ──< OcrExtraction ──< OcrFieldSuggestion
PurchaseOrder (Document) ──< GoodsReceipt ──< GoodsReceiptLine
Company ──< NumberingSequence / AuditEvent / ExportJob
```

`Document` is a logical common model for shared fields and behavior. Invoice, expense, receipt, and other type-specific invariants MUST still be enforced; a generic table is not permission to allow arbitrary transitions or relationships.

## 3. Identity and master data

| Entity | Required data and rules |
|---|---|
| **Company** | Legal name, address, tax ID, branch, default currency (`THB`), time zone, document settings, optional logo/signature/stamp references. Contact details and website are optional. |
| **User** | Identity-provider subject or local credential identity, display name, email, status. Authentication secrets MUST NOT appear in domain models or exports. |
| **Membership** | `company_id`, `user_id`, role (`owner`, `preparer`, `approver`, `accountant`), status. Unique active membership per user/company. |
| **NumberingSequence** | Document type, prefix/format, period rule, next value, version. Numbers are assigned transactionally on issue and are unique per company/type. |
| **Contact** | Roles (`customer`, `supplier`, or both), legal/display name, tax ID, branch, addresses, contact details, default payment terms. Issued documents use snapshots, not mutable contact fields. |
| **Item** | Optional reusable product/service description, unit, default sell/purchase prices, default tax treatment, stock-tracked flag. Inventory valuation is out of scope. |
| **Project** | Name/code and active status; optionally referenced by documents and lines. |
| **Category** | Expense category name/code, optional accountant account mapping, active status, effective dates where mappings change. |
| **PaymentAccount** | Cash/bank/other display name and method type. Sensitive bank details are optional, access-controlled, and excluded from exports by default. |

## 4. Commercial documents

### 4.1 Document

Required common fields:

- `type`: `quotation`, `invoice`, `tax_invoice`, `receipt`, `purchase_order`, `expense`, `credit_note`, or `debit_note`.
- `direction`: `sales` or `purchase`, where meaningful for the type.
- `number`: nullable before issue; immutable and company/type unique after issue.
- `document_date`, optional `due_date`, `tax_date`, `reference`, `project_id`, and visible remarks.
- `status`, separately derived `settlement_status` where applicable, and `issued_at`/`voided_at` when relevant.
- `issuer_snapshot`: legal company identity and output settings used at issue.
- `counterparty_snapshot`: name, address, tax ID, branch, and relevant contact details at issue.
- `calculation_snapshot`: price mode, tax treatments/rates, discount allocation, rounding-policy version, subtotal, discount total, taxable base, VAT, gross, expected withholding, expected net, and supported adjustment totals.
- `created_by`, `submitted_by`, `approved_by`, and decision timestamps where applicable.
- Optional internal notes. These MUST be distinguished from PDF-visible remarks and excluded from exports by default.

Drafts may retain editable structured party fields. On issue, the application MUST construct and freeze the complete snapshot used by PDF and XLSX output. Updating a contact, company profile, item, tax default, or category MUST NOT mutate that snapshot.

### 4.2 DocumentLine

Each line contains:

- Parent `document_id` and stable `line_number`.
- Optional `item_id`, `project_id`, and `category_id` (category is required on expense lines).
- Description, quantity, unit, unit price, line discount, tax treatment/rate, calculated base/tax/gross amounts.
- Optional accountant account mapping copied at approval.
- For adjustments, original/revised/difference values as required by the approved adjustment workflow.

An issuable commercial document MUST have at least one meaningful line, valid dates and party, supported tax inputs, and internally consistent totals. Expense document totals MUST equal the sum of their allocated lines under the stored rounding policy.

### 4.3 DocumentRelation

A typed link contains `source_document_id`, `target_document_id`, `relation_type`, optional allocated amount/quantity, and creation metadata. Initial allowed relationships are:

| Source | Relation | Target |
|---|---|---|
| Invoice | `converted_from` | Quotation |
| Tax invoice / receipt | `references` | Invoice |
| Credit/debit note | `adjusts` | Eligible source sales/purchase document |
| Expense | `fulfills` | Purchase order |

The application layer MUST reject disallowed type/direction combinations and links that would double-count financial amounts. A downstream draft copies source values but owns its own editable snapshot-to-be; editing it never changes the source.

## 5. Receiving

**GoodsReceipt** records supplier, receipt date, `purchase_order_id`, optional note, and status. **GoodsReceiptLine** records `purchase_order_line_id`, received quantity, and optional warehouse label. An optional **ExpenseGoodsReceipt** join links an expense to one or more receiving records when the bill needs that level of traceability; it does not create another financial document.

- Multiple goods receipts MAY partially fulfill a purchase-order line.
- Received quantities MUST be positive and MUST NOT exceed the remaining ordered quantity unless an authorized over-receipt policy is explicitly introduced.
- Receiving creates no expense, payment, or inventory valuation.
- Services MAY skip receiving.

## 6. Payments and balances

### 6.1 Payment

A payment represents one actual external cash movement already observed by the user; the MVP does not execute bank transfers.

Required fields: direction (`incoming`/`outgoing`), payment date, amount, method, optional `payment_account_id`, reference, evidence attachments, creator, and idempotency key. A payment is not an invoice, receipt, expense, or approval.

### 6.2 PaymentAllocation

Each allocation links one payment to an invoice or approved expense and contains:

- `payment_id`, allocated `document_id`, and exact `cash_amount`.
- Optional `withholding_amount` and evidence/reference for confirmed withholding.
- Allocation date/metadata and a unique idempotency identity.

Rules:

1. Cash and withholding MUST be stored separately.
2. Total allocations MUST NOT exceed payment amount or document outstanding amount, except through an explicit, audited overpayment/credit policy.
3. Settlement status is derived from valid allocations: `unpaid`, `partially_paid`, or `settled`. It is independent of issue/approval status.
4. A receipt MUST reference actual payment allocation(s); issuing an invoice or approving an expense never creates one.
5. Reversal/refund uses a new linked financial event, not deletion or silent editing of history.
6. Repeating a request with the same company-scoped idempotency key returns the original result and creates no additional payment or allocation.

## 7. Lifecycle rules

| Aggregate | Allowed primary transitions | Independent information |
|---|---|---|
| Quotation | `draft → sent → accepted` or `sent → rejected`; authorized void/correction path | Conversion to an invoice draft |
| Invoice | `draft → issued`; authorized `issued → void` | Unpaid/partially paid/settled; linked tax documents, receipts, and adjustments |
| Receipt / tax invoice | `draft → issued`; authorized void | Source invoice/payment links and accountant-approved tax timing |
| Purchase order | `draft → issued → closed`; authorized void | Received, billed, and paid amounts from linked records |
| Expense | `draft → submitted → approved` or `submitted → rejected → draft` | Outstanding/paid state; OCR provenance |
| Credit/debit note | `draft → issued`; authorized void | Source document, reason, sign, and tax impact |

- Issued or approved financial history MUST NOT be hard-deleted.
- Approved expense changes require an authorized, auditable correction path; ordinary editing is closed.
- Approval and payment permissions are evaluated separately. Self-approval is disallowed unless explicitly enabled in company policy.
- Number assignment, issue, payment creation/allocation, and their audit events MUST commit atomically.

## 8. Attachments and OCR provenance

**Attachment** records owner type/ID, purpose (`supplier_document`, `payment_evidence`, `company_asset`, `other`), storage key, original filename, media type, byte size, checksum, uploader, and scan/processing status. Storage keys are not public URLs. Downloads require authorization.

**OcrExtraction** belongs to one expense draft and source attachment and records provider/model identifier, schema version, processing status, timestamps, optional raw-response reference, and error category. Raw payloads require the same access controls and retention policy as source evidence.

**OcrFieldSuggestion** records target field/line path, extracted value, normalized value, optional provider confidence, and review state (`suggested`, `accepted`, `corrected`, `rejected`). A missing confidence is null; the UI MUST NOT invent one.

The accepted expense stores ordinary document values plus provenance linking them to the extraction and reviewer. OCR output has no authority to change status, approve, pay, or overwrite an issued/approved record.

## 9. Export and audit records

**ExportJob** records requester, filters, date basis, time zone, workbook schema version, source-data version/timestamp, status, filename, checksum, per-sheet row counts, and expiry. Export generation and download are audited.

The accountant deliverable is **one `.xlsx` workbook**, schema version `1.0`. CSV output is out of scope for the MVP. The workbook is generated from the same reconciled export read model as the UI and contains no formulas, macros, external links, or hidden worksheets.

### Workbook conventions

Sheets appear in this exact order, even when they contain no data rows:

1. `ExpenseReport`
2. `Sales`
3. `ExpenseLines`
4. `Payments`
5. `Tax`
6. `Summary`
7. `Manifest`

Cell conventions:

- IDs, tax IDs, document numbers, references, categories, statuses, currency codes, and other identifiers are text cells. Preserve leading zeroes.
- Dates are date cells formatted `YYYY-MM-DD`. Timestamps in `Manifest` are UTC text in RFC 3339 format.
- Money is a numeric cell at satang precision, displayed with two decimal places and no thousands separator in the stored value.
- Rates are numeric fractions; for example, 7% is stored as `0.07` and displayed as a percentage.
- Counts, sequence numbers, and line numbers are integers.
- Missing optional values are blank cells. Do not invent values or use `N/A` as a substitute for missing data.
- Untrusted text is always written as a string cell, including text beginning with `=`, `+`, `-`, `@`, tabs, or control characters. It must never become a formula.
- Every sheet has deterministic row ordering. Document sheets use document date, document number, then document ID; line sheets append line number; payment sheets use payment date, payment ID, then document ID.
- Every sheet is present with its headers when empty, and `Manifest` records a zero row count for it.

### `ExpenseReport`

One data row represents one approved expense or signed expense adjustment. Draft, submitted, rejected, and voided records are excluded unless a future schema explicitly defines their inclusion.

Fixed rows:

| Row | Content |
|---|---|
| 1 | `Expense Summary` |
| 2 | Company legal name |
| 3 | `Tax ID: <company tax ID>` |
| 4 | `Period: <YYYY-MM-DD> to <YYYY-MM-DD>` |
| 5 | `Home Currency` merged across H:J; `Source Currency` merged across K:N; other cells blank |
| 6 | Column headers defined below |

Data starts at row 7. Freeze rows 1–6 and apply the table filter to A6:T6.

| Column | Header | Type | Value |
|---|---|---|---|
| A | `No.` | Integer | One-based sequence within this export. |
| B | `Document Date` | Date | Supplier bill/expense document date. |
| C | `Document No.` | Text | Kimi Accounting expense number. |
| D | `Tax ID` | Text | Supplier tax ID. |
| E | `Supplier` | Text | Supplier legal/display name from the approved snapshot. |
| F | `Project` | Text | Project name, or blank. |
| G | `Head Office/Branch` | Text | Supplier head-office/branch identifier. |
| H | `Amount` | Money | Home-currency taxable base after discounts and before VAT. |
| I | `VAT` | Money | Home-currency VAT amount. |
| J | `Grand Total` | Money | Home-currency taxable base plus VAT. |
| K | `Currency` | Text | Source currency code; always `THB` in the MVP. |
| L | `Exchange rate as of` | Date | Document date associated with the exchange rate. |
| M | `Exchange rate` | Decimal | Source-to-home rate; always `1` in the MVP. |
| N | `Grand Total` | Money | Source-currency taxable base plus VAT; equals column J in the MVP. |
| O | `Expense Category` | Text | Category name for a single-category expense; `Split` for multiple categories. |
| P | `Reference Document` | Text | Supplier document number, or blank. |
| Q | `Internal Reference` | Text | User-supplied internal reference, or blank. |
| R | `Status` | Text | Approved expense/adjustment status. |
| S | `Remarks` | Text | Supplier-visible/general remarks, or blank. |
| T | `Notes (for internal use)` | Text | Blank by default; included only when explicitly requested by an authorized exporter. |

Withholding, linked purchase orders, line splits, and actual payment amounts are not encoded in columns H:J or N. They appear in the supporting sheets.

### Supporting worksheet schemas

Supporting sheets have headers on row 1, data from row 2, a frozen header row, and a filter across their defined columns.

`Sales` — one row per issued invoice or signed sales adjustment; quotations, receipts, and linked duplicate tax output are excluded:

```text
Document ID | Document No. | Document Type | Issue Date | Tax Date |
Customer | Tax ID | Head Office/Branch | Project | Source Document No. |
Status | Currency | Subtotal | Discount | Taxable Base | VAT | Grand Total |
Expected Withholding | Net Due | Amount Received | Outstanding |
Adjustment Sign | Adjustment Reason
```

`ExpenseLines` — one row per expense line/category allocation. Summing this sheet by document must reconcile with `ExpenseReport` without multiplying document totals:

```text
Document ID | Document No. | Line No. | Description | Linked PO No. |
Category | Account Mapping | Taxable Base | VAT | Grand Total
```

`Payments` — one row per payment allocation. Ordinary allocations are positive; reversals are negative and reference the original payment:

```text
Payment ID | Payment Date | Direction | Method | Document ID | Document No. |
Cash Amount | Withholding Amount | Payment Reference | Reversed Payment ID
```

`Tax` — one row per document tax component:

```text
Document ID | Document No. | Document Type | Tax Component No. |
Tax Invoice No. | Tax Invoice Date | Counterparty Tax ID | Head Office/Branch |
Tax Treatment | Taxable Base | VAT Rate | VAT Amount |
Withholding Base | Withholding Rate | Withholding Amount
```

`Summary` — one row per explicitly named measure. Amount meaning is determined by the measure, and every row states its date basis:

```text
Measure | Date Basis | Count | Amount | Currency
```

`Manifest` — one row per metadata field. `Filters` is a deterministic JSON text value; each sheet has a `Row count: <sheet name>` entry:

```text
Key | Value
```

Required manifest keys:

```text
Schema version | Exporter version | Company ID | Company legal name | Company tax ID |
Period start | Period end | Date basis | Time zone | Filters | Generated at |
Source-data timestamp | Source revision | Row count: ExpenseReport | Row count: Sales |
Row count: ExpenseLines | Row count: Payments | Row count: Tax | Row count: Summary
```

The workbook checksum is stored in `ExportJob`, not inside the workbook itself. Document-level and line-level sheets MUST NOT be joined and summed in a way that multiplies totals. Exports include all matching records and reconcile with the application for identical filters.

**AuditEvent** records actor user, optional agent/session identity, action, aggregate type/ID, timestamp, request/idempotency ID, reason, and material before/after changes. Sensitive values and file contents MUST be redacted. Issuance, approval, rejection, payment, void/correction, export, and permission-relevant changes always produce events.

## 10. Reporting definitions

For identical period and filters:

- **Issued sales** comes from eligible issued invoices plus signed adjustments, not quotations or receipts.
- **Approved expenses** comes from approved expenses plus signed adjustments, not purchase orders, drafts, submitted, or rejected records.
- **Cash movement** is incoming payment allocations minus outgoing payment allocations for the selected payment-date basis.
- **Outstanding receivable/payable** is derived from eligible documents and valid allocations.
- **Purchase commitments** may be shown from open purchase orders but are never added to expenses.

None of these measures is automatically profit, taxable income, or a bank balance. UI and export labels MUST state their date basis and semantics.
