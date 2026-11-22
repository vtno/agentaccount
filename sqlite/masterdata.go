package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/masterdata"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/tax"
)

var (
	_ masterdata.ItemStore           = (*Store)(nil)
	_ masterdata.ProjectStore        = (*Store)(nil)
	_ masterdata.CategoryStore       = (*Store)(nil)
	_ masterdata.PaymentAccountStore = (*Store)(nil)
)

func (s *Store) ListItems(ctx context.Context, companyID string) ([]masterdata.Item, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, company_id, description, unit, default_sell_price_satang,
		default_purchase_price_satang, default_vat_treatment, stock_tracked, version, created_at, updated_at
		FROM items WHERE company_id = ? ORDER BY description, id`, companyID)
	if err != nil {
		return nil, fmt.Errorf("list items: %w", err)
	}
	defer rows.Close()
	items := make([]masterdata.Item, 0)
	for rows.Next() {
		var item masterdata.Item
		var sellPrice, purchasePrice int64
		var treatment, createdAt, updatedAt string
		if err := rows.Scan(&item.ID, &item.CompanyID, &item.Description, &item.Unit, &sellPrice, &purchasePrice,
			&treatment, &item.StockTracked, &item.Version, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		item.DefaultSellPrice, item.DefaultPurchasePrice = money.THB(sellPrice), money.THB(purchasePrice)
		item.DefaultVATTreatment = tax.VATTreatment(treatment)
		if err := setMasterDataTimes(&item.CreatedAt, &item.UpdatedAt, createdAt, updatedAt); err != nil {
			return nil, err
		}
		if err := item.Validate(); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) CreateItem(ctx context.Context, item masterdata.Item, key masterdata.CreateIdempotency) (masterdata.Item, error) {
	item = item.Normalize()
	if err := item.Validate(); err != nil {
		return masterdata.Item{}, err
	}
	return createMasterData(ctx, s.db, item.CompanyID, key, item, func(ctx context.Context, q masterDataQuerier) error {
		_, err := q.ExecContext(ctx, `INSERT INTO items (id, company_id, description, unit, default_sell_price_satang,
			default_purchase_price_satang, default_vat_treatment, stock_tracked, version, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, item.ID, item.CompanyID, item.Description, item.Unit,
			item.DefaultSellPrice.Satang(), item.DefaultPurchasePrice.Satang(), item.DefaultVATTreatment,
			item.StockTracked, item.Version, timeString(item.CreatedAt), timeString(item.UpdatedAt))
		return masterDataWriteError("create item", err)
	})
}

func (s *Store) ListProjects(ctx context.Context, companyID string) ([]masterdata.Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, company_id, name, code, active, version, created_at, updated_at
		FROM projects WHERE company_id = ? ORDER BY name, code, id`, companyID)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()
	projects := make([]masterdata.Project, 0)
	for rows.Next() {
		var project masterdata.Project
		var createdAt, updatedAt string
		if err := rows.Scan(&project.ID, &project.CompanyID, &project.Name, &project.Code, &project.Active,
			&project.Version, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		if err := setMasterDataTimes(&project.CreatedAt, &project.UpdatedAt, createdAt, updatedAt); err != nil {
			return nil, err
		}
		if err := project.Validate(); err != nil {
			return nil, err
		}
		projects = append(projects, project)
	}
	return projects, rows.Err()
}

func (s *Store) CreateProject(ctx context.Context, project masterdata.Project, key masterdata.CreateIdempotency) (masterdata.Project, error) {
	project = project.Normalize()
	if err := project.Validate(); err != nil {
		return masterdata.Project{}, err
	}
	return createMasterData(ctx, s.db, project.CompanyID, key, project, func(ctx context.Context, q masterDataQuerier) error {
		_, err := q.ExecContext(ctx, `INSERT INTO projects (id, company_id, name, code, active, version, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, project.ID, project.CompanyID, project.Name, project.Code, project.Active,
			project.Version, timeString(project.CreatedAt), timeString(project.UpdatedAt))
		return masterDataWriteError("create project", err)
	})
}

func (s *Store) ListCategories(ctx context.Context, companyID string) ([]masterdata.Category, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, company_id, name, code, account_mapping, active,
		mapping_valid_from, mapping_valid_to, version, created_at, updated_at
		FROM categories WHERE company_id = ? ORDER BY name, code, id`, companyID)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	defer rows.Close()
	categories := make([]masterdata.Category, 0)
	for rows.Next() {
		var category masterdata.Category
		var validFrom, validTo, createdAt, updatedAt string
		if err := rows.Scan(&category.ID, &category.CompanyID, &category.Name, &category.Code, &category.AccountMapping,
			&category.Active, &validFrom, &validTo, &category.Version, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		var err error
		if category.MappingValidFrom, err = parseOptionalDate(validFrom); err != nil {
			return nil, err
		}
		if category.MappingValidTo, err = parseOptionalDate(validTo); err != nil {
			return nil, err
		}
		if err := setMasterDataTimes(&category.CreatedAt, &category.UpdatedAt, createdAt, updatedAt); err != nil {
			return nil, err
		}
		if err := category.Validate(); err != nil {
			return nil, err
		}
		categories = append(categories, category)
	}
	return categories, rows.Err()
}

func (s *Store) CreateCategory(ctx context.Context, category masterdata.Category, key masterdata.CreateIdempotency) (masterdata.Category, error) {
	category = category.Normalize()
	if err := category.Validate(); err != nil {
		return masterdata.Category{}, err
	}
	return createMasterData(ctx, s.db, category.CompanyID, key, category, func(ctx context.Context, q masterDataQuerier) error {
		_, err := q.ExecContext(ctx, `INSERT INTO categories (id, company_id, name, code, account_mapping, active,
			mapping_valid_from, mapping_valid_to, version, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			category.ID, category.CompanyID, category.Name, category.Code, category.AccountMapping, category.Active,
			dateString(category.MappingValidFrom), dateString(category.MappingValidTo), category.Version,
			timeString(category.CreatedAt), timeString(category.UpdatedAt))
		return masterDataWriteError("create category", err)
	})
}

func (s *Store) ListPaymentAccounts(ctx context.Context, companyID string) ([]masterdata.PaymentAccount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, company_id, display_name, method_type, version, created_at, updated_at
		FROM payment_accounts WHERE company_id = ? ORDER BY display_name, id`, companyID)
	if err != nil {
		return nil, fmt.Errorf("list payment accounts: %w", err)
	}
	defer rows.Close()
	accounts := make([]masterdata.PaymentAccount, 0)
	for rows.Next() {
		var account masterdata.PaymentAccount
		var methodType, createdAt, updatedAt string
		if err := rows.Scan(&account.ID, &account.CompanyID, &account.DisplayName, &methodType,
			&account.Version, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		account.MethodType = masterdata.PaymentMethodType(methodType)
		if err := setMasterDataTimes(&account.CreatedAt, &account.UpdatedAt, createdAt, updatedAt); err != nil {
			return nil, err
		}
		if err := account.Validate(); err != nil {
			return nil, err
		}
		accounts = append(accounts, account)
	}
	return accounts, rows.Err()
}

func (s *Store) CreatePaymentAccount(ctx context.Context, account masterdata.PaymentAccount, key masterdata.CreateIdempotency) (masterdata.PaymentAccount, error) {
	account = account.Normalize()
	if err := account.Validate(); err != nil {
		return masterdata.PaymentAccount{}, err
	}
	return createMasterData(ctx, s.db, account.CompanyID, key, account, func(ctx context.Context, q masterDataQuerier) error {
		_, err := q.ExecContext(ctx, `INSERT INTO payment_accounts (id, company_id, display_name, method_type,
			bank_details, version, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, account.ID, account.CompanyID,
			account.DisplayName, account.MethodType, account.BankDetails, account.Version,
			timeString(account.CreatedAt), timeString(account.UpdatedAt))
		return masterDataWriteError("create payment account", err)
	})
}

type masterDataQuerier interface {
	querier
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func createMasterData[T any](ctx context.Context, db *sql.DB, companyID string, key masterdata.CreateIdempotency, record T, insert func(context.Context, masterDataQuerier) error) (T, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return record, err
	}
	defer tx.Rollback()
	if replay, ok, err := replayMasterDataTx[T](ctx, tx, companyID, key); err != nil || ok {
		return replay, err
	}
	if err := insert(ctx, tx); err != nil {
		return record, err
	}
	if key.Key != "" {
		responseJSON, err := json.Marshal(record)
		if err != nil {
			return record, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO idempotency_keys (company_id, key, fingerprint, record_id, created_at, response_json)
			VALUES (?, ?, ?, ?, ?, ?)`, companyID, key.Key, key.Fingerprint, masterDataRecordID(record), time.Now().UTC().Format(time.RFC3339Nano), responseJSON); err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed") {
				tx.Rollback()
				replayed, _, replayErr := replayMasterDataTx[T](ctx, db, companyID, key)
				return replayed, replayErr
			}
			return record, err
		}
	}
	return record, tx.Commit()
}

func masterDataRecordID(record any) string {
	switch record := record.(type) {
	case masterdata.Item:
		return record.ID
	case masterdata.Project:
		return record.ID
	case masterdata.Category:
		return record.ID
	case masterdata.PaymentAccount:
		return record.ID
	default:
		return ""
	}
}

func replayMasterDataTx[T any](ctx context.Context, q querier, companyID string, key masterdata.CreateIdempotency) (T, bool, error) {
	var replay T
	if key.Key == "" {
		return replay, false, nil
	}
	var fingerprint, responseJSON string
	err := q.QueryRowContext(ctx, `SELECT fingerprint, response_json FROM idempotency_keys WHERE company_id = ? AND key = ?`, companyID, key.Key).Scan(&fingerprint, &responseJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return replay, false, nil
	}
	if err != nil {
		return replay, false, err
	}
	if fingerprint != key.Fingerprint || responseJSON == "" {
		return replay, false, party.ErrConflict
	}
	if err := json.Unmarshal([]byte(responseJSON), &replay); err != nil {
		return replay, false, fmt.Errorf("decode idempotent master-data result: %w", err)
	}
	return replay, true, nil
}

func masterDataWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return party.ErrConflict
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func setMasterDataTimes(createdAt, updatedAt *time.Time, created, updated string) error {
	var err error
	if *createdAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return fmt.Errorf("parse master-data creation time: %w", err)
	}
	if *updatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
		return fmt.Errorf("parse master-data update time: %w", err)
	}
	return nil
}

func parseOptionalDate(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	return time.Parse("2006-01-02", value)
}
