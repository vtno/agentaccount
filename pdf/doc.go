// Package pdf implements accounting.SalesPDFRenderer and
// accounting.PurchasePDFRenderer using pure-Go go-pdf/fpdf with embedded Noto
// Sans / Noto Sans Thai fonts and Thai shaping for deterministic multilingual
// PDFs.
//
// Entry point: NewRenderer() -> *Renderer.
package pdf
