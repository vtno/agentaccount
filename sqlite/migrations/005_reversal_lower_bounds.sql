CREATE TRIGGER payment_reversal_cash_lower_bound
BEFORE INSERT ON payment_reversal_allocations
WHEN NEW.cash_satang + COALESCE((
    SELECT SUM(existing.cash_satang) FROM payment_reversal_allocations existing
    WHERE existing.company_id = NEW.company_id
      AND existing.payment_id = NEW.payment_id
      AND existing.allocation_id = NEW.allocation_id
), 0) < -(
    SELECT original.cash_satang FROM payment_allocations original
    WHERE original.company_id = NEW.company_id
      AND original.payment_id = NEW.payment_id
      AND original.id = NEW.allocation_id
)
BEGIN
    SELECT RAISE(ABORT, 'reversed cash exceeds original allocation');
END;

CREATE TRIGGER payment_reversal_withholding_lower_bound
BEFORE INSERT ON payment_reversal_allocations
WHEN NEW.confirmed_withholding_satang + COALESCE((
    SELECT SUM(existing.confirmed_withholding_satang) FROM payment_reversal_allocations existing
    WHERE existing.company_id = NEW.company_id
      AND existing.payment_id = NEW.payment_id
      AND existing.allocation_id = NEW.allocation_id
), 0) < -(
    SELECT original.confirmed_withholding_satang FROM payment_allocations original
    WHERE original.company_id = NEW.company_id
      AND original.payment_id = NEW.payment_id
      AND original.id = NEW.allocation_id
)
BEGIN
    SELECT RAISE(ABORT, 'reversed withholding exceeds original allocation');
END;
