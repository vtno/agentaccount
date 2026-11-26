package sales

import (
	"reflect"
	"strings"
	"time"

	"agentaccount/document"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/tax"
)

type AdjustmentLineDraft struct {
	SourceLineNumber int
	Line             Line
}

type AdjustmentDraft struct {
	Type             Type
	SourceDocumentID string
	DocumentDate     time.Time
	TaxDate          time.Time
	Reference        string
	Remarks          string
	InternalNotes    string
	Reason           string
	Lines            []AdjustmentLineDraft
}

type AdjustmentLine struct {
	LineNumber       int
	SourceLineNumber int
	OriginalLine     Line
	OriginalTotals   LineTotals
	RevisedTotals    LineTotals
}

func (t Type) AdjustmentSign() (int, bool) {
	switch t {
	case TypeCreditNote:
		return -1, true
	case TypeDebitNote:
		return 1, true
	default:
		return 0, false
	}
}

func (d Document) IsAdjustment() bool {
	_, ok := d.Type.AdjustmentSign()
	return ok
}

func ValidateAdjustmentSource(actor party.Actor, sourceDocumentID string, source Document) error {
	if actor.CompanyID != source.CompanyID || source.ID != strings.TrimSpace(sourceDocumentID) || source.Status != StatusIssued ||
		(source.Type != TypeInvoice && source.Type != TypeTaxInvoice) || source.Number == "" || source.IssuedAt.IsZero() {
		return validationError(-1, "source_document_id", "source must be a same-company issued invoice or tax invoice")
	}
	return nil
}

func NewAdjustment(id string, actor party.Actor, input AdjustmentDraft, source Document, now time.Time) (Document, error) {
	if !actor.CanPrepare() {
		return Document{}, ErrPermission
	}
	if strings.TrimSpace(id) == "" {
		return Document{}, validationError(-1, "id", "sales document ID is required")
	}
	if _, ok := input.Type.AdjustmentSign(); !ok {
		return Document{}, validationError(-1, "type", "type must be credit_note or debit_note")
	}
	if err := ValidateAdjustmentSource(actor, input.SourceDocumentID, source); err != nil {
		return Document{}, err
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" {
		return Document{}, validationError(-1, "reason", "adjustment reason is required")
	}
	if len(input.Lines) == 0 {
		return Document{}, validationError(-1, "lines", "at least one adjustment line is required")
	}
	lines := make([]Line, len(input.Lines))
	adjustmentLines := make([]AdjustmentLine, len(input.Lines))
	if len(source.Lines) == 0 || len(source.Lines) != len(source.LineTotalSnapshots) {
		return Document{}, validationError(-1, "source_document_id", "source line snapshots are incomplete")
	}
	sourceLines := make(map[int]Line, len(source.Lines))
	sourceTotals := make(map[int]LineTotals, len(source.LineTotalSnapshots))
	for i, line := range source.Lines {
		if line.Number != i+1 {
			return Document{}, validationError(-1, "source_document_id", "source line snapshots are inconsistent")
		}
		sourceLines[line.Number] = line
		sourceTotals[line.Number] = source.LineTotalSnapshots[i]
	}
	usedSourceLines := make(map[int]bool)
	for i, adjustmentInput := range input.Lines {
		line := adjustmentInput.Line
		lines[i] = line
		adjustmentLines[i] = AdjustmentLine{LineNumber: line.Number, SourceLineNumber: adjustmentInput.SourceLineNumber}
		if adjustmentInput.SourceLineNumber == 0 {
			if input.Type == TypeCreditNote {
				return Document{}, validationError(i, "source_line_number", "credit note lines must adjust an existing source line")
			}
			continue
		}
		if usedSourceLines[adjustmentInput.SourceLineNumber] {
			return Document{}, validationError(i, "source_line_number", "each source line can be adjusted only once per document")
		}
		usedSourceLines[adjustmentInput.SourceLineNumber] = true
		original, ok := sourceLines[adjustmentInput.SourceLineNumber]
		if !ok {
			return Document{}, validationError(i, "source_line_number", "source line does not exist")
		}
		originalTotals, ok := sourceTotals[adjustmentInput.SourceLineNumber]
		if !ok {
			return Document{}, validationError(i, "source_line_number", "source line snapshot is incomplete")
		}
		adjustmentLines[i].OriginalLine = original
		adjustmentLines[i].OriginalTotals = originalTotals
	}
	record := Document{
		ID: strings.TrimSpace(id), CompanyID: actor.CompanyID, Version: 1, Status: StatusDraft,
		RoundingPolicy: source.RoundingPolicy, CreatedBy: actor.UserID, CreatedAt: now.UTC(), UpdatedAt: now.UTC(),
	}
	if err := record.apply(Draft{
		Type: TypeInvoice, Customer: source.Customer, DocumentDate: input.DocumentDate, DueDate: source.DueDate,
		ProjectID: source.ProjectID, Reference: input.Reference, Remarks: input.Remarks, InternalNotes: input.InternalNotes,
		WithholdingRate: source.WithholdingRate, Lines: lines,
	}); err != nil {
		return Document{}, err
	}
	record.Type = input.Type
	record.TaxDate = dateOnly(input.TaxDate)
	record.SourceDocumentID = source.ID
	record.SourceDocumentType = source.Type
	record.SourceDocumentNumber = source.Number
	record.SourceDocumentIssuedAt = source.IssuedAt
	record.AdjustmentReason = reason
	record.AdjustmentOriginalTotals = source.TotalSnapshot
	record.AdjustmentLines = adjustmentLines
	if _, _, err := record.refreshAdjustment(); err != nil {
		return Document{}, err
	}
	return record, nil
}

func (d Document) ValidateAdjustmentSource(source Document) error {
	if !d.IsAdjustment() {
		return validationError(-1, "type", "document is not a sales adjustment")
	}
	if err := ValidateAdjustmentSource(party.Actor{CompanyID: d.CompanyID}, d.SourceDocumentID, source); err != nil {
		return err
	}
	if d.SourceDocumentType != source.Type || d.SourceDocumentNumber != source.Number || !d.SourceDocumentIssuedAt.Equal(source.IssuedAt) ||
		d.AdjustmentOriginalTotals != source.TotalSnapshot || d.RoundingPolicy != source.RoundingPolicy ||
		d.WithholdingRate != source.WithholdingRate || d.Customer != source.Customer {
		return validationError(-1, "source_document_id", "source invoice or its frozen identity is invalid")
	}
	for _, adjustmentLine := range d.AdjustmentLines {
		if adjustmentLine.SourceLineNumber == 0 {
			continue
		}
		if adjustmentLine.SourceLineNumber > len(source.Lines) || adjustmentLine.SourceLineNumber > len(source.LineTotalSnapshots) ||
			source.Lines[adjustmentLine.SourceLineNumber-1].Number != adjustmentLine.SourceLineNumber ||
			!reflect.DeepEqual(adjustmentLine.OriginalLine, source.Lines[adjustmentLine.SourceLineNumber-1]) ||
			adjustmentLine.OriginalTotals != source.LineTotalSnapshots[adjustmentLine.SourceLineNumber-1] {
			return validationError(-1, "source_document_id", "source line snapshots no longer match the adjustment")
		}
	}
	return nil
}

func (d Document) AdjustmentTotals() (original, revised, difference Totals, err error) {
	if !d.IsAdjustment() {
		return Totals{}, Totals{}, Totals{}, validationError(-1, "type", "document is not a sales adjustment")
	}
	if d.Status != StatusDraft {
		return d.AdjustmentOriginalTotals, d.AdjustmentRevisedTotals, d.TotalSnapshot, nil
	}
	original = d.AdjustmentOriginalTotals
	candidate := d.Clone()
	difference, _, revised, err = candidate.calculateAdjustment()
	return original, revised, difference, err
}

func (d Document) SignedAdjustmentTotals() (Totals, error) {
	_, _, difference, err := d.AdjustmentTotals()
	if err != nil {
		return Totals{}, err
	}
	sign, _ := d.Type.AdjustmentSign()
	return scaleTotals(difference, sign), nil
}

func (d *Document) refreshAdjustment() (Totals, []LineTotals, error) {
	difference, lineTotals, revised, err := d.calculateAdjustment()
	if err != nil {
		return Totals{}, nil, err
	}
	d.AdjustmentRevisedTotals = revised
	return difference, lineTotals, nil
}

func (d *Document) calculateAdjustment() (Totals, []LineTotals, Totals, error) {
	sign, ok := d.Type.AdjustmentSign()
	if !ok {
		return Totals{}, nil, Totals{}, validationError(-1, "type", "document is not a sales adjustment")
	}
	if len(d.Lines) == 0 || len(d.Lines) != len(d.AdjustmentLines) {
		return Totals{}, nil, Totals{}, validationError(-1, "lines", "at least one complete adjustment line is required")
	}
	lineTotals := make([]LineTotals, len(d.Lines))
	usedSourceLines := make(map[int]bool)
	for i, line := range d.Lines {
		adjustmentLine := &d.AdjustmentLines[i]
		if line.Number != i+1 || adjustmentLine.LineNumber != line.Number {
			return Totals{}, nil, Totals{}, validationError(i, "number", "adjustment line numbers must be consecutive and match their snapshots")
		}
		if err := line.Validate(); err != nil {
			return Totals{}, nil, Totals{}, salesValidationError(err)
		}
		if adjustmentLine.SourceLineNumber < 0 || sign < 0 && adjustmentLine.SourceLineNumber == 0 {
			return Totals{}, nil, Totals{}, validationError(i, "source_line_number", "credit note lines must adjust an existing source line")
		}
		if adjustmentLine.SourceLineNumber > 0 {
			if usedSourceLines[adjustmentLine.SourceLineNumber] || adjustmentLine.OriginalLine.Number != adjustmentLine.SourceLineNumber {
				return Totals{}, nil, Totals{}, validationError(i, "source_line_number", "source line snapshot is missing or duplicated")
			}
			usedSourceLines[adjustmentLine.SourceLineNumber] = true
		}
		difference, err := line.Calculate()
		if err != nil {
			return Totals{}, nil, Totals{}, salesValidationError(err)
		}
		revised, err := adjustLineTotals(adjustmentLine.OriginalTotals, difference, sign)
		if err != nil {
			return Totals{}, nil, Totals{}, validationError(i, "line", "adjustment exceeds the original source line")
		}
		lineTotals[i] = difference
		adjustmentLine.RevisedTotals = revised
	}
	difference, err := document.SumLineTotals(lineTotals, d.WithholdingRate)
	if err != nil {
		return Totals{}, nil, Totals{}, salesValidationError(err)
	}
	revised, difference, err := adjustDocumentTotals(d.AdjustmentOriginalTotals, difference, d.WithholdingRate, sign)
	if err != nil {
		return Totals{}, nil, Totals{}, validationError(-1, "lines", "adjustment exceeds the original source document")
	}
	if difference.TaxableBase == 0 && difference.VAT == 0 && difference.Gross == 0 {
		return Totals{}, nil, Totals{}, validationError(-1, "lines", "adjustment must have a non-zero sales or tax impact")
	}
	return difference, lineTotals, revised, nil
}

func adjustLineTotals(original, difference LineTotals, sign int) (LineTotals, error) {
	originals := []money.Money{original.Subtotal, original.Discount, original.Base, original.VAT, original.Gross}
	differences := []money.Money{difference.Subtotal, difference.Discount, difference.Base, difference.VAT, difference.Gross}
	result := LineTotals{}
	destinations := []*money.Money{&result.Subtotal, &result.Discount, &result.Base, &result.VAT, &result.Gross}
	for i := range originals {
		adjusted, err := adjustMoney(originals[i], differences[i], sign)
		if err != nil {
			return LineTotals{}, err
		}
		*destinations[i] = adjusted
	}
	return result, nil
}

func adjustDocumentTotals(original, difference Totals, withholdingRate tax.Rate, sign int) (Totals, Totals, error) {
	var revised Totals
	var err error
	if revised.Subtotal, err = adjustMoney(original.Subtotal, difference.Subtotal, sign); err != nil {
		return Totals{}, Totals{}, err
	}
	if revised.Discount, err = adjustMoney(original.Discount, difference.Discount, sign); err != nil {
		return Totals{}, Totals{}, err
	}
	if revised.TaxableBase, err = adjustMoney(original.TaxableBase, difference.TaxableBase, sign); err != nil {
		return Totals{}, Totals{}, err
	}
	if revised.VAT, err = adjustMoney(original.VAT, difference.VAT, sign); err != nil {
		return Totals{}, Totals{}, err
	}
	if revised.Gross, err = adjustMoney(original.Gross, difference.Gross, sign); err != nil {
		return Totals{}, Totals{}, err
	}
	if revised.Withholding, err = tax.Withholding(revised.TaxableBase, withholdingRate); err != nil {
		return Totals{}, Totals{}, err
	}
	if revised.Net, err = revised.Gross.Sub(revised.Withholding); err != nil {
		return Totals{}, Totals{}, err
	}
	difference.Withholding, err = directionalDifference(original.Withholding, revised.Withholding, sign)
	if err != nil {
		return Totals{}, Totals{}, err
	}
	difference.Net, err = directionalDifference(original.Net, revised.Net, sign)
	if err != nil {
		return Totals{}, Totals{}, err
	}
	return revised, difference, nil
}

func directionalDifference(original, revised money.Money, sign int) (money.Money, error) {
	if sign > 0 {
		return revised.Sub(original)
	}
	return adjustMoney(original, revised, -1)
}

func adjustMoney(original, difference money.Money, sign int) (money.Money, error) {
	if sign > 0 {
		return original.Add(difference)
	}
	result, err := original.Sub(difference)
	if err != nil || result < 0 {
		return 0, document.ErrInvalid
	}
	return result, nil
}

func scaleTotals(totals Totals, sign int) Totals {
	multiplier := money.Money(sign)
	return Totals{
		Subtotal: totals.Subtotal * multiplier, Discount: totals.Discount * multiplier,
		TaxableBase: totals.TaxableBase * multiplier, VAT: totals.VAT * multiplier,
		Gross: totals.Gross * multiplier, Withholding: totals.Withholding * multiplier, Net: totals.Net * multiplier,
	}
}
