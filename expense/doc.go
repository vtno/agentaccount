// Package expense owns supplier bill domain rules: Draft validation, line and
// document totals, status lifecycle (draft, submitted, approved, rejected), and
// purchase-order linking invariants.
//
// Boundary: imports only stdlib, document, money, tax, and party.
package expense
