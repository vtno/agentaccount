# AgentAccount

A Go accounting MVP for Thai sales, purchasing, expenses, payments, and exports. It provides a web interface and CLI backed by SQLite.

## Run

```sh
go run ./cmd/agentaccount serve
```

Open <http://127.0.0.1:8080>. The local server uses fictional demo data and demo authentication; do not expose it to a network without real authentication and TLS.

Run all tests with:

```sh
go test ./...
```

## Package ownership

Business rules live in domain packages. `accounting` coordinates cross-domain workflows; it is not a general-purpose service package.

| Package | Responsibility |
| --- | --- |
| `accounting/` | Cross-domain workflows, authorization, registry, dashboard, attachments, and exports |
| `sales/` | Sales documents, lifecycle, fiscal behavior, and adjustments |
| `purchase/` | Purchase orders and goods receiving |
| `expense/` | Expense validation, allocation, and approval |
| `payment/` | Incoming and outgoing payments, allocations, and reversals |
| `document/` | Shared document model, totals, numbering, relationships, and snapshots |
| `money/` | Exact monetary and quantity arithmetic |
| `tax/` | VAT, withholding tax, and rounding |
| `party/` | Companies, contacts, actors, and roles |
| `masterdata/` | Items, projects, categories, and payment accounts |

Adapters and application entry points:

| Package | Responsibility |
| --- | --- |
| `cmd/agentaccount/` | Application composition and executable commands |
| `httpapi/` | HTTP routes, web UI, authentication, and transport validation |
| `agent/` | Agent-facing CLI commands |
| `sqlite/` | Persistence and migrations |
| `storage/` | Private local file storage |
| `pdf/` | PDF rendering |
| `xlsxexport/` | XLSX rendering |
| `demoseed/` | Fictional demo data |

See [SPEC.md](SPEC.md) for product behavior, [STATUS.md](STATUS.md) for implementation status, and [references/code-design.md](references/code-design.md) for package boundaries and dependency rules.
