// Package payment owns incoming and outgoing payment domain rules (Payment,
// Allocation, Balance, Reversal, Direction, SettlementStatus), separating
// actual cash settled from confirmed withholding tax.
//
// Boundary: imports only stdlib, document, and money.
package payment
