package sqlite

import (
	"context"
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

func (s *Store) CreateItem(ctx context.Context, item masterdata.Item) (masterdata.Item, error) {
	item = item.Normalize()
	if err := item.Validate(); err != nil {
		return masterdata.Item{}, err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO items (id, company_id, description, unit, default_sell_price_satang,
		default_purchase_price_satang, default_vat_treatment, stock_tracked, version, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, item.ID, item.CompanyID, item.Description, item.Unit,
		item.DefaultSellPrice.Satang(), item.DefaultPurchasePrice.Satang(), item.DefaultVATTreatment,
		item.StockTracked, item.Version, timeString(item.CreatedAt), timeString(item.UpdatedAt))
	if err != nil {
		return masterdata.Item{}, masterDataWriteError("create item", err)
	}
	return item, nil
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

func (s *Store) CreateProject(ctx context.Context, project masterdata.Project) (masterdata.Project, error) {
	project = project.Normalize()
	if err := project.Validate(); err != nil {
		return masterdata.Project{}, err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO projects (id, company_id, name, code, active, version, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, project.ID, project.CompanyID, project.Name, project.Code, project.Active,
		project.Version, timeString(project.CreatedAt), timeString(project.UpdatedAt))
	if err != nil {
		return masterdata.Project{}, masterDataWriteError("create project", err)
	}
	return project, nil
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

func (s *Store) CreateCategory(ctx context.Context, category masterdata.Category) (masterdata.Category, error) {
	category = category.Normalize()
	if err := category.Validate(); err != nil {
		return masterdata.Category{}, err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO categories (id, company_id, name, code, account_mapping, active,
		mapping_valid_from, mapping_valid_to, version, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		category.ID, category.CompanyID, category.Name, category.Code, category.AccountMapping, category.Active,
		dateString(category.MappingValidFrom), dateString(category.MappingValidTo), category.Version,
		timeString(category.CreatedAt), timeString(category.UpdatedAt))
	if err != nil {
		return masterdata.Category{}, masterDataWriteError("create category", err)
	}
	return category, nil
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

func (s *Store) CreatePaymentAccount(ctx context.Context, account masterdata.PaymentAccount) (masterdata.PaymentAccount, error) {
	account = account.Normalize()
	if err := account.Validate(); err != nil {
		return masterdata.PaymentAccount{}, err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO payment_accounts (id, company_id, display_name, method_type,
		bank_details, version, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, account.ID, account.CompanyID,
		account.DisplayName, account.MethodType, account.BankDetails, account.Version,
		timeString(account.CreatedAt), timeString(account.UpdatedAt))
	if err != nil {
		return masterdata.PaymentAccount{}, masterDataWriteError("create payment account", err)
	}
	return account, nil
}

func masterDataWriteError(operation string, err error) error {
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
