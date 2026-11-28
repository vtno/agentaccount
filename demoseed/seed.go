package demoseed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agentaccount/accounting"
	"agentaccount/document"
	"agentaccount/expense"
	"agentaccount/masterdata"
	"agentaccount/money"
	"agentaccount/party"
	"agentaccount/payment"
	"agentaccount/purchase"
	"agentaccount/sales"
	"agentaccount/tax"
)

const (
	// CompanyID is the seeded fictional Thai company ID.
	CompanyID = "company-demo-th"
	// SeedVersion versions the deterministic fictional seed dataset.
	SeedVersion = "v1"

	demoPrefix           = "demo_"
	demoCompanyLegalName = "บริษัท สยาม เดโม สตูดิโอ จำกัด (Siam Demo Studio Co., Ltd.)"
)

// ErrNonDemoData indicates the target database already contains records not created by demo seeding.
var ErrNonDemoData = errors.New("database already contains non-demo data")

var (
	actorOwner      = party.Actor{UserID: "user-owner", CompanyID: CompanyID, Role: party.RoleOwner}
	actorPreparer   = party.Actor{UserID: "user-ploy-preparer", CompanyID: CompanyID, Role: party.RolePreparer}
	actorApprover   = party.Actor{UserID: "user-arthit-approver", CompanyID: CompanyID, Role: party.RoleApprover}
	actorAccountant = party.Actor{UserID: "user-accountant", CompanyID: CompanyID, Role: party.RoleAccountant}
)

// Store defines the persistence ports consumed by the deterministic demo seeder.
type Store interface {
	accounting.CompanySettingsStore
	party.ContactStore
	masterdata.ItemStore
	masterdata.ProjectStore
	masterdata.CategoryStore
	masterdata.PaymentAccountStore
	accounting.PurchaseStore
	accounting.ExpenseStore
	accounting.PaymentStore
	accounting.SalesStore
	accounting.IncomingPaymentStore
	accounting.AttachmentStore
	accounting.ExportReader
	accounting.ExportJobStore
	accounting.DashboardReader
}

// Dependencies provides the store, attachment file store, and XLSX renderer for seeding.
type Dependencies struct {
	Store          Store
	Files          document.FileStore
	ExportRenderer accounting.ExportRenderer
}

// Counts records the resulting entity totals in the seeded company.
type Counts struct {
	Contacts        int `json:"contacts"`
	Items           int `json:"items"`
	Projects        int `json:"projects"`
	Categories      int `json:"categories"`
	PaymentAccounts int `json:"payment_accounts"`
	PurchaseOrders  int `json:"purchase_orders"`
	GoodsReceipts   int `json:"goods_receipts"`
	Expenses        int `json:"expenses"`
	SalesDocuments  int `json:"sales_documents"`
	Payments        int `json:"payments"`
	Attachments     int `json:"attachments"`
	ExportJobs      int `json:"export_jobs"`
}

// SampleRecords highlights representative seeded record IDs and document numbers for verification.
type SampleRecords struct {
	CompanyLegalName    string `json:"company_legal_name"`
	AcceptedQuotationID string `json:"accepted_quotation_id"`
	SentQuotationID     string `json:"sent_quotation_id"`
	SettledInvoiceID    string `json:"settled_invoice_id"`
	PartialInvoiceID    string `json:"partial_invoice_id"`
	OverdueInvoiceID    string `json:"overdue_invoice_id"`
	ReceiptID           string `json:"receipt_id"`
	TaxInvoiceID        string `json:"tax_invoice_id"`
	CreditNoteID        string `json:"credit_note_id"`
	DebitNoteID         string `json:"debit_note_id"`
	OpenPurchaseOrderID string `json:"open_purchase_order_id"`
	LinkedExpenseID     string `json:"linked_expense_id"`
	SubmittedExpenseID  string `json:"submitted_expense_id"`
	DraftExpenseID      string `json:"draft_expense_id"`
	ReversedPaymentID   string `json:"reversed_payment_id"`
	ExportJobID         string `json:"export_job_id"`
}

// Report summarizes a completed Seed call.
type Report struct {
	CompanyID      string        `json:"company_id"`
	SeedVersion    string        `json:"seed_version"`
	AlreadySeeded  bool          `json:"already_seeded"`
	SourceRevision string        `json:"source_revision"`
	Counts         Counts        `json:"counts"`
	Samples        SampleRecords `json:"samples"`
}

type seedClock struct {
	current time.Time
}

func (c *seedClock) Set(at time.Time) {
	c.current = at.UTC()
}

func (c *seedClock) Now() time.Time {
	now := c.current
	c.current = c.current.Add(time.Second)
	return now
}

type scopedIDs struct {
	prefix string
	counts map[string]int
}

func newScopedIDs() *scopedIDs {
	return &scopedIDs{counts: map[string]int{}}
}

func (g *scopedIDs) Use(prefix string) {
	g.prefix = prefix
}

func (g *scopedIDs) NewID() (string, error) {
	if g.prefix == "" {
		return "", errors.New("demo seed ID prefix is not set")
	}
	g.counts[g.prefix]++
	n := g.counts[g.prefix]
	if n == 1 {
		return g.prefix, nil
	}
	return fmt.Sprintf("%s_%02d", g.prefix, n), nil
}

type seeder struct {
	ctx        context.Context
	clock      *seedClock
	ids        *scopedIDs
	settings   *accounting.CompanySettings
	contacts   *party.Contacts
	items      *masterdata.Items
	projects   *masterdata.Projects
	categories *masterdata.Categories
	accounts   *masterdata.PaymentAccounts
	purchases  *accounting.Purchases
	expenses   *accounting.Expenses
	payments   *accounting.Payments
	sales      *accounting.Sales
	incoming   *accounting.IncomingPayments
	attach     *accounting.Attachments
	exports    *accounting.AccountingExports
	store      Store
}

// Seed populates company-demo-th with deterministic fictional Thai/English accounting data.
// Repeating Seed on a database containing only demo records is idempotent; non-demo data returns ErrNonDemoData.
func Seed(ctx context.Context, deps Dependencies) (Report, error) {
	if deps.Store == nil || deps.Files == nil || deps.ExportRenderer == nil {
		return Report{}, errors.New("store, file store, and export renderer are required")
	}
	clock := &seedClock{current: dayUTC(2026, 9, 1, 2, 0)}
	ids := newScopedIDs()
	s := &seeder{
		ctx:        ctx,
		clock:      clock,
		ids:        ids,
		settings:   accounting.NewCompanySettings(deps.Store, clock, ids),
		contacts:   party.NewContacts(deps.Store, clock, ids),
		items:      masterdata.NewItems(deps.Store, clock, ids),
		projects:   masterdata.NewProjects(deps.Store, clock, ids),
		categories: masterdata.NewCategories(deps.Store, clock, ids),
		accounts:   masterdata.NewPaymentAccounts(deps.Store, clock, ids),
		purchases:  accounting.NewPurchases(deps.Store, clock, ids),
		expenses:   accounting.NewExpensesWithPurchase(deps.Store, deps.Store, clock, ids),
		payments:   accounting.NewPayments(deps.Store, clock, ids),
		sales:      accounting.NewSales(deps.Store, clock, ids),
		incoming:   accounting.NewIncomingPayments(deps.Store, clock, ids),
		attach:     accounting.NewAttachments(deps.Store, deps.Files, clock, ids),
		exports:    accounting.NewAccountingExports(deps.Store, deps.ExportRenderer, deps.Store, clock, ids),
		store:      deps.Store,
	}

	alreadySeeded, err := s.verifyDemoOnly()
	if err != nil {
		return Report{}, err
	}

	profile, err := s.seedCompanyAndAssets()
	if err != nil {
		return Report{}, err
	}

	refs, err := s.seedMasterData()
	if err != nil {
		return Report{}, err
	}

	samples, err := s.seedTransactions(refs)
	if err != nil {
		return Report{}, err
	}
	samples.CompanyLegalName = profile.LegalName

	s.clock.Set(dayUTC(2026, 11, 28, 16, 0))
	s.ids.Use("demo_export_nov_2026")
	exportJob, err := s.exports.Create(s.ctx, actorAccountant, accounting.ExportFilter{
		PeriodStart: "2026-11-01",
		PeriodEnd:   "2026-11-28",
		DateBasis:   "document_date",
		TimeZone:    party.CompanyTimeZoneBangkok,
	}, idKey("export-nov-2026"))
	if err != nil {
		return Report{}, fmt.Errorf("seed export job: %w", err)
	}
	samples.ExportJobID = exportJob.ID

	counts, err := s.collectCounts()
	if err != nil {
		return Report{}, err
	}
	normalizedFilter, err := accounting.ExportFilter{
		PeriodStart: "2026-09-01",
		PeriodEnd:   "2026-11-30",
		DateBasis:   "document_date",
		TimeZone:    party.CompanyTimeZoneBangkok,
	}.Normalized(s.clock.Now(), party.CompanyTimeZoneBangkok)
	if err != nil {
		return Report{}, err
	}
	exportData, err := s.store.ReadExport(s.ctx, CompanyID, normalizedFilter)
	if err != nil {
		return Report{}, fmt.Errorf("read seeded source revision: %w", err)
	}

	return Report{
		CompanyID:      CompanyID,
		SeedVersion:    SeedVersion,
		AlreadySeeded:  alreadySeeded,
		SourceRevision: exportData.Metadata.SourceRevision,
		Counts:         counts,
		Samples:        samples,
	}, nil
}

func (s *seeder) verifyDemoOnly() (bool, error) {
	profile, err := s.settings.Profile(s.ctx, actorOwner)
	if err != nil {
		return false, fmt.Errorf("check company profile: %w", err)
	}
	if profile.Version > 2 || (profile.Version == 2 && profile.LegalName != demoCompanyLegalName) {
		return false, fmt.Errorf("%w: company profile %q was customized", ErrNonDemoData, profile.LegalName)
	}
	alreadySeeded := profile.Version == 2 && profile.LegalName == demoCompanyLegalName

	contacts, err := s.contacts.List(s.ctx, actorOwner)
	if err != nil {
		return false, err
	}
	for _, c := range contacts {
		if !isDemoID(c.ID) {
			return false, fmt.Errorf("%w: contact %s", ErrNonDemoData, c.ID)
		}
	}
	items, err := s.items.List(s.ctx, actorOwner)
	if err != nil {
		return false, err
	}
	for _, item := range items {
		if !isDemoID(item.ID) {
			return false, fmt.Errorf("%w: item %s", ErrNonDemoData, item.ID)
		}
	}
	projects, err := s.projects.List(s.ctx, actorOwner)
	if err != nil {
		return false, err
	}
	for _, p := range projects {
		if !isDemoID(p.ID) {
			return false, fmt.Errorf("%w: project %s", ErrNonDemoData, p.ID)
		}
	}
	categories, err := s.categories.List(s.ctx, actorOwner)
	if err != nil {
		return false, err
	}
	for _, c := range categories {
		if !isDemoID(c.ID) {
			return false, fmt.Errorf("%w: category %s", ErrNonDemoData, c.ID)
		}
	}
	accounts, err := s.accounts.List(s.ctx, actorOwner)
	if err != nil {
		return false, err
	}
	for _, a := range accounts {
		if !isDemoID(a.ID) {
			return false, fmt.Errorf("%w: payment account %s", ErrNonDemoData, a.ID)
		}
	}
	for page := 1; ; page++ {
		res, err := s.purchases.List(s.ctx, actorOwner, accounting.PurchaseFilter{Page: page, PageSize: 100})
		if err != nil {
			return false, err
		}
		for _, po := range res.Orders {
			if !isDemoID(po.ID) {
				return false, fmt.Errorf("%w: purchase order %s", ErrNonDemoData, po.ID)
			}
		}
		if page >= res.TotalPages {
			break
		}
	}
	for page := 1; ; page++ {
		res, err := s.expenses.List(s.ctx, actorOwner, accounting.ExpenseFilter{Page: page, PageSize: 100})
		if err != nil {
			return false, err
		}
		for _, exp := range res.Expenses {
			if !isDemoID(exp.ID) {
				return false, fmt.Errorf("%w: expense %s", ErrNonDemoData, exp.ID)
			}
		}
		if page >= res.TotalPages {
			break
		}
	}
	for page := 1; ; page++ {
		res, err := s.sales.List(s.ctx, actorOwner, accounting.SalesFilter{Scope: "all", Page: page, PageSize: 100})
		if err != nil {
			return false, err
		}
		for _, doc := range res.Documents {
			if !isDemoID(doc.ID) {
				return false, fmt.Errorf("%w: sales document %s", ErrNonDemoData, doc.ID)
			}
		}
		if page >= res.TotalPages {
			break
		}
	}
	_, payments, err := s.store.ReadPaymentActivity(s.ctx, CompanyID, accounting.PaymentActivityFilter{
		PeriodStart: "1900-01-01",
		PeriodEnd:   "2100-01-01",
		TimeZone:    party.CompanyTimeZoneBangkok,
	})
	if err != nil {
		return false, err
	}
	for _, p := range payments {
		if !isDemoID(p.PaymentID) {
			return false, fmt.Errorf("%w: payment %s", ErrNonDemoData, p.PaymentID)
		}
	}
	snap, err := s.store.ReadDashboardSnapshot(s.ctx, CompanyID, accounting.DashboardFilter{
		PeriodStart: "1900-01-01",
		PeriodEnd:   "2100-01-01",
		DateBasis:   "document_date",
		TimeZone:    party.CompanyTimeZoneBangkok,
	}, "2026-11-28", true)
	if err != nil {
		return false, err
	}
	if snap.RecentExports != nil {
		for _, job := range snap.RecentExports.Jobs {
			if !isDemoID(job.ID) {
				return false, fmt.Errorf("%w: export job %s", ErrNonDemoData, job.ID)
			}
		}
	}
	return alreadySeeded, nil
}

func (s *seeder) seedCompanyAndAssets() (party.CompanyProfile, error) {
	s.clock.Set(dayUTC(2026, 9, 1, 2, 0))
	s.ids.Use("demo_audit_company")
	profileInput := party.CompanyProfile{
		LegalName:        demoCompanyLegalName,
		Address:          "888 อาคารจำลอง ชั้น 12 ถนนสุขุมวิท แขวงคลองเตย เขตคลองเตย กรุงเทพมหานคร 10110 (888 Fictional Tower, 12F, Sukhumvit Rd, Khlong Toei, Bangkok 10110)",
		TaxID:            "0105599000001",
		Branch:           "00000",
		OutputLanguage:   "th",
		Currency:         party.CompanyCurrencyTHB,
		TimeZone:         party.CompanyTimeZoneBangkok,
		ContactEmail:     "finance@siamdemo.example",
		Website:          "https://siamdemo.example",
		IncludeSignature: true,
		IncludeStamp:     true,
	}
	if _, err := s.settings.UpdateProfile(s.ctx, actorOwner, 1, profileInput, idKey("company-profile")); err != nil {
		return party.CompanyProfile{}, fmt.Errorf("update company profile: %w", err)
	}
	current, err := s.settings.Profile(s.ctx, actorOwner)
	if err != nil {
		return party.CompanyProfile{}, fmt.Errorf("reload company profile: %w", err)
	}
	existingAssets, err := s.attach.ListCompanyAssets(s.ctx, actorOwner)
	if err != nil {
		return party.CompanyProfile{}, fmt.Errorf("list company assets: %w", err)
	}
	byID := make(map[string]document.Attachment, len(existingAssets))
	for _, a := range existingAssets {
		byID[a.ID] = a
	}

	assetSpecs := []struct {
		kind      document.AssetKind
		currentID string
		idPrefix  string
		filename  string
		data      []byte
	}{
		{document.AssetLogo, current.LogoAssetID, "demo_asset_logo", "demo-logo.png", SyntheticLogoPNG()},
		{document.AssetSignature, current.SignatureAssetID, "demo_asset_signature", "demo-signature.png", SyntheticSignaturePNG()},
		{document.AssetStamp, current.StampAssetID, "demo_asset_stamp", "demo-stamp.png", SyntheticStampPNG()},
	}
	for _, spec := range assetSpecs {
		existing, ok := byID[spec.currentID]
		if ok && existing.AssetKind == spec.kind && existing.Filename == spec.filename && existing.SHA256 == sha256Hex(spec.data) {
			continue
		}
		s.ids.Use(spec.idPrefix)
		if _, err := s.attach.ReplaceCompanyAsset(s.ctx, actorOwner, spec.kind, spec.filename, bytes.NewReader(spec.data)); err != nil {
			return party.CompanyProfile{}, fmt.Errorf("upload company asset %s: %w", spec.kind, err)
		}
	}
	return s.settings.Profile(s.ctx, actorOwner)
}

type masterRefs struct {
	chaoPhraya party.Contact
	andaman    party.Contact
	lanna      party.Contact
	mekong     party.Contact
	srinakarin party.Contact
	bangkok    party.Contact

	projCommerce masterdata.Project
	projBooking  masterdata.Project
	projInternal masterdata.Project

	catCloud  masterdata.Category
	catProf   masterdata.Category
	catOffice masterdata.Category
	catEquip  masterdata.Category
	catPrint  masterdata.Category
	catTravel masterdata.Category

	acctKBank     masterdata.PaymentAccount
	acctSCB       masterdata.PaymentAccount
	acctPettyCash masterdata.PaymentAccount
}

func (s *seeder) seedMasterData() (masterRefs, error) {
	s.clock.Set(dayUTC(2026, 9, 1, 2, 30))
	var refs masterRefs
	var err error

	createContact := func(idPrefix, keySuffix string, input party.Contact) (party.Contact, error) {
		s.ids.Use(idPrefix)
		return s.contacts.Create(s.ctx, actorPreparer, input, idKey("contact-"+keySuffix))
	}
	if refs.chaoPhraya, err = createContact("demo_cnt_cust_chaophraya", "chaophraya", party.Contact{
		Role: party.ContactRoleCustomer, LegalName: "บริษัท เจ้าพระยา รีเทล จำลอง จำกัด (Chao Phraya Retail Demo Co., Ltd.)",
		DisplayName: "Chao Phraya Retail (เจ้าพระยา รีเทล)", TaxID: "0105599000101", Branch: "00000",
		Address: "45 ถนนสีลม แขวงสุริยวงศ์ เขตบางรัก กรุงเทพมหานคร 10500", Email: "ap@chaophraya-demo.example", Phone: "02-000-0101",
		DefaultPaymentTerms: "Net 30",
	}); err != nil {
		return refs, fmt.Errorf("seed contact chaophraya: %w", err)
	}
	if refs.andaman, err = createContact("demo_cnt_cust_andaman", "andaman", party.Contact{
		Role: party.ContactRoleCustomer, LegalName: "บริษัท อันดามัน ฮอสพิทาลิตี้ จำลอง จำกัด (Andaman Hospitality Demo Co., Ltd.)",
		DisplayName: "Andaman Hospitality (อันดามัน)", TaxID: "0835599000202", Branch: "00001",
		Address: "199 ถนนราษฎร์อุทิศ 200 ปี ต.ป่าตอง อ.กะทู้ จ.ภูเก็ต 83150", Email: "finance@andaman-demo.example", Phone: "076-000-0202",
		DefaultPaymentTerms: "Net 15",
	}); err != nil {
		return refs, fmt.Errorf("seed contact andaman: %w", err)
	}
	if refs.lanna, err = createContact("demo_cnt_cust_lanna", "lanna", party.Contact{
		Role: party.ContactRoleCustomer, LegalName: "ห้างหุ้นส่วนจำกัด ล้านนา คาเฟ่ จำลอง (Lanna Cafe Demo Ltd., Part.)",
		DisplayName: "Lanna Cafe (ล้านนา คาเฟ่)", TaxID: "0503599000303", Branch: "00000",
		Address: "12 ถนนนิมมานเหมินท์ ต.สุเทพ อ.เมือง จ.เชียงใหม่ 50200", Email: "accounts@lannacafe-demo.example", Phone: "053-000-0303",
		DefaultPaymentTerms: "Net 30",
	}); err != nil {
		return refs, fmt.Errorf("seed contact lanna: %w", err)
	}
	if refs.mekong, err = createContact("demo_cnt_sup_mekong", "mekong", party.Contact{
		Role: party.ContactRoleSupplier, LegalName: "บริษัท แม่โขง คลาวด์ เซอร์วิส จำลอง จำกัด (Mekong Cloud Services Demo Co., Ltd.)",
		DisplayName: "Mekong Cloud Services (แม่โขง คลาวด์)", TaxID: "0105599000404", Branch: "00000",
		Address: "777 อาคารจำลองทาวเวอร์ ถนนพระราม 9 เขตห้วยขวาง กรุงเทพมหานคร 10310", Email: "billing@mekongcloud-demo.example", Phone: "02-000-0404",
		DefaultPaymentTerms: "Net 30",
	}); err != nil {
		return refs, fmt.Errorf("seed contact mekong: %w", err)
	}
	if refs.srinakarin, err = createContact("demo_cnt_sup_srinakarin", "srinakarin", party.Contact{
		Role: party.ContactRoleSupplier, LegalName: "บริษัท ศรีนครินทร์ ออฟฟิศ ซัพพลาย จำลอง จำกัด (Srinakarin Office Supply Demo Co., Ltd.)",
		DisplayName: "Srinakarin Office Supply (ศรีนครินทร์)", TaxID: "0105599000505", Branch: "00000",
		Address: "308 ถนนศรีนครินทร์ แขวงหนองบอน เขตประเวศ กรุงเทพมหานคร 10250", Email: "sales@srinakarin-demo.example", Phone: "02-000-0505",
		DefaultPaymentTerms: "Net 15",
	}); err != nil {
		return refs, fmt.Errorf("seed contact srinakarin: %w", err)
	}
	if refs.bangkok, err = createContact("demo_cnt_both_bangkok", "bangkok", party.Contact{
		Role: party.ContactRoleBoth, LegalName: "บริษัท บางกอก ครีเอทีฟ พริ้นท์ จำลอง จำกัด (Bangkok Creative Print Demo Co., Ltd.)",
		DisplayName: "Bangkok Creative Print (บางกอก ครีเอทีฟ)", TaxID: "0105599000606", Branch: "00000",
		Address: "92 ซอยอารีย์ 4 ถนนพหลโยธิน เขตพญาไท กรุงเทพมหานคร 10400", Email: "desk@bkkprint-demo.example", Phone: "02-000-0606",
		DefaultPaymentTerms: "Net 30",
	}); err != nil {
		return refs, fmt.Errorf("seed contact bangkok: %w", err)
	}

	createProject := func(idPrefix, keySuffix string, input masterdata.Project) (masterdata.Project, error) {
		s.ids.Use(idPrefix)
		return s.projects.Create(s.ctx, actorPreparer, input, idKey("project-"+keySuffix))
	}
	if refs.projCommerce, err = createProject("demo_proj_web_2026", "web-2026", masterdata.Project{
		Name: "Chao Phraya Commerce Platform (แพลตฟอร์มค้าปลีกเจ้าพระยา)", Code: "PRJ-2026-01", Active: true,
	}); err != nil {
		return refs, fmt.Errorf("seed project 1: %w", err)
	}
	if refs.projBooking, err = createProject("demo_proj_mobile_2026", "mobile-2026", masterdata.Project{
		Name: "Andaman Booking Portal (ระบบจองที่พักอันดามัน)", Code: "PRJ-2026-02", Active: true,
	}); err != nil {
		return refs, fmt.Errorf("seed project 2: %w", err)
	}
	if refs.projInternal, err = createProject("demo_proj_ops_2026", "ops-2026", masterdata.Project{
		Name: "Studio Internal Operations (งานปฏิบัติการภายใน)", Code: "PRJ-2026-INT", Active: true,
	}); err != nil {
		return refs, fmt.Errorf("seed project 3: %w", err)
	}
	if _, err = createProject("demo_proj_brand_q3", "brand-q3", masterdata.Project{
		Name: "Lanna Rebrand Phase 1 (ปิดโครงการแล้ว)", Code: "PRJ-2026-Q3", Active: false,
	}); err != nil {
		return refs, fmt.Errorf("seed project 4: %w", err)
	}

	validFrom, validTo := dayUTC(2026, 1, 1, 0, 0), dayUTC(2026, 12, 31, 0, 0)
	createCategory := func(idPrefix, code, name, mapping string) (masterdata.Category, error) {
		s.ids.Use(idPrefix)
		return s.categories.Create(s.ctx, actorPreparer, masterdata.Category{
			Name: name, Code: code, AccountMapping: mapping, Active: true,
			MappingValidFrom: validFrom, MappingValidTo: validTo,
		}, idKey("category-"+strings.ToLower(code)))
	}
	if refs.catCloud, err = createCategory("demo_cat_cloud", "CLOUD", "Cloud & Infrastructure", "5110-CLOUD"); err != nil {
		return refs, err
	}
	if refs.catProf, err = createCategory("demo_cat_prof", "PROF", "Professional Services", "5210-PROF"); err != nil {
		return refs, err
	}
	if refs.catOffice, err = createCategory("demo_cat_office", "OFFICE", "Office Supplies", "5310-OFFICE"); err != nil {
		return refs, err
	}
	if refs.catEquip, err = createCategory("demo_cat_equip", "EQUIP", "Hardware & Equipment", "5410-EQUIP"); err != nil {
		return refs, err
	}
	if refs.catPrint, err = createCategory("demo_cat_print", "PRINT", "Printing & Production", "5510-PRINT"); err != nil {
		return refs, err
	}
	if refs.catTravel, err = createCategory("demo_cat_travel", "TRAVEL", "Travel & Delivery", "5610-TRAVEL"); err != nil {
		return refs, err
	}

	itemSpecs := []struct {
		idPrefix string
		key      string
		item     masterdata.Item
	}{
		{"demo_item_sprint", "sprint", masterdata.Item{Description: "Web Architecture Sprint (บริการออกแบบสถาปัตยกรรมเว็บ)", Unit: "sprint", DefaultSellPrice: money.THB(8500000), DefaultPurchasePrice: money.THB(4500000), DefaultVATTreatment: tax.VATExcluded, StockTracked: false}},
		{"demo_item_retainer", "retainer", masterdata.Item{Description: "Managed Cloud Retainer (ดูแลระบบคลาวด์รายเดือน)", Unit: "month", DefaultSellPrice: money.THB(3200000), DefaultPurchasePrice: money.THB(1800000), DefaultVATTreatment: tax.VATExcluded, StockTracked: false}},
		{"demo_item_workshop", "workshop", masterdata.Item{Description: "UX Design Workshop (เวิร์กชอปออกแบบประสบการณ์ผู้ใช้)", Unit: "day", DefaultSellPrice: money.THB(800000), DefaultPurchasePrice: money.THB(0), DefaultVATTreatment: tax.VATExcluded, StockTracked: false}},
		{"demo_item_monitor", "monitor", masterdata.Item{Description: "27-inch Studio Monitor (จอมอนิเตอร์สตูดิโอ 27 นิ้ว)", Unit: "unit", DefaultSellPrice: money.THB(1690000), DefaultPurchasePrice: money.THB(1450000), DefaultVATTreatment: tax.VATExcluded, StockTracked: true}},
		{"demo_item_printbox", "printbox", masterdata.Item{Description: "Packaging Proof Box (กล่องตัวอย่างบรรจุภัณฑ์)", Unit: "box", DefaultSellPrice: money.THB(15000), DefaultPurchasePrice: money.THB(9500), DefaultVATTreatment: tax.VATExcluded, StockTracked: true}},
		{"demo_item_courier", "courier", masterdata.Item{Description: "Bangkok Messenger Delivery (ค่าจัดส่งเอกสารและพัสดุ)", Unit: "trip", DefaultSellPrice: money.THB(45000), DefaultPurchasePrice: money.THB(35000), DefaultVATTreatment: tax.VATNone, StockTracked: false}},
	}
	for _, spec := range itemSpecs {
		s.ids.Use(spec.idPrefix)
		if _, err := s.items.Create(s.ctx, actorPreparer, spec.item, idKey("item-"+spec.key)); err != nil {
			return refs, fmt.Errorf("seed item %s: %w", spec.key, err)
		}
	}

	createAccount := func(idPrefix, key string, input masterdata.PaymentAccount) (masterdata.PaymentAccount, error) {
		s.ids.Use(idPrefix)
		return s.accounts.Create(s.ctx, actorPreparer, input, idKey("account-"+key))
	}
	if refs.acctKBank, err = createAccount("demo_acct_kbank", "kbank", masterdata.PaymentAccount{
		DisplayName: "Kasikorn Operating THB (บัญชีกระแสรายวันจำลอง)", MethodType: masterdata.PaymentMethodBank,
		BankDetails: "KBANK Demo Branch · xxx-x-00101-x",
	}); err != nil {
		return refs, fmt.Errorf("seed account kbank: %w", err)
	}
	if refs.acctSCB, err = createAccount("demo_acct_scb", "scb", masterdata.PaymentAccount{
		DisplayName: "Siam Commercial Savings THB (บัญชีออมทรัพย์จำลอง)", MethodType: masterdata.PaymentMethodBank,
		BankDetails: "SCB Demo Branch · xxx-x-00202-x",
	}); err != nil {
		return refs, fmt.Errorf("seed account scb: %w", err)
	}
	if refs.acctPettyCash, err = createAccount("demo_acct_petty", "petty", masterdata.PaymentAccount{
		DisplayName: "Studio Petty Cash (เงินสดย่อยสำนักงาน)", MethodType: masterdata.PaymentMethodCash,
		BankDetails: "Office safe box",
	}); err != nil {
		return refs, fmt.Errorf("seed account petty: %w", err)
	}

	return refs, nil
}

func (s *seeder) seedTransactions(refs masterRefs) (SampleRecords, error) {
	var samples SampleRecords

	// --- September 2026 ---
	s.clock.Set(dayUTC(2026, 9, 12, 3, 0))
	sepInv, err := s.createAndIssueSale("demo_sale_inv_sep", "sep-inv", sales.Draft{
		Type: sales.TypeInvoice, Customer: customerFrom(refs.chaoPhraya),
		DocumentDate: dateOnly(2026, 9, 12), DueDate: dateOnly(2026, 10, 12),
		ProjectID: refs.projCommerce.ID, Reference: "CP-PO-2026-09",
		Remarks: "Phase 1 discovery & technical blueprint (ระยะที่ 1 งานสำรวจและออกแบบระบบ)", WithholdingRate: tax.MustRate("3"),
		Lines: []sales.Line{saleLine(1, "Discovery & Architecture Blueprint", "1", "sprint", money.THB(5500000), 0, tax.VATExcluded, "7")},
	})
	if err != nil {
		return samples, fmt.Errorf("sep invoice: %w", err)
	}

	s.clock.Set(dayUTC(2026, 9, 25, 4, 0))
	sepExp, err := s.createAndApproveExpense("demo_exp_sep_cloud", "sep-cloud", expense.Draft{
		Supplier: supplierFrom(refs.mekong), DocumentDate: dateOnly(2026, 9, 25), SupplierDocumentNumber: "MK-2026-0901",
		Project: refs.projCommerce.Name, Reference: "CLOUD-SEP", Remarks: "September cloud cluster and SRE support",
		WithholdingRate: tax.MustRate("3"),
		Lines: []expense.Line{
			expLine(1, "Production Kubernetes cluster", refs.catCloud, "1", "month", money.THB(1800000), tax.VATExcluded, "7"),
			expLine(2, "Managed SRE advisory", refs.catProf, "1", "month", money.THB(600000), tax.VATExcluded, "7"),
		},
	}, nil, "")
	if err != nil {
		return samples, fmt.Errorf("sep expense: %w", err)
	}

	s.clock.Set(dayUTC(2026, 9, 28, 7, 0))
	sepTotals, err := sepInv.Totals()
	if err != nil {
		return samples, err
	}
	sepCashDue := sepTotals.Gross - sepTotals.Withholding
	s.ids.Use("demo_pay_in_sep")
	sepPay, err := s.incoming.Record(s.ctx, actorApprover, accounting.RecordIncomingPaymentInput{
		PaymentDate: dateOnly(2026, 9, 28), Method: "bank_transfer", PaymentAccountID: refs.acctKBank.ID,
		Reference: "KBANK-IN-20260928-01", Cash: sepCashDue,
		Allocations: []accounting.IncomingPaymentAllocationInput{{
			InvoiceID: sepInv.ID, Cash: sepCashDue, ConfirmedWithholding: sepTotals.Withholding, WithholdingReference: "WHT-CP-2026-0901",
		}},
	}, idKey("pay-in-sep"))
	if err != nil {
		return samples, fmt.Errorf("sep incoming payment: %w", err)
	}
	if _, err := s.createAndIssueReceipt("demo_sale_rc_sep", "sep-rc", sales.ReceiptDraft{
		SourceInvoiceID: sepInv.ID, AllocationIDs: []string{sepPay.Allocations[0].ID},
		DocumentDate: dateOnly(2026, 9, 28), Reference: "RC-CP-202609", Remarks: "Full settlement for Phase 1 blueprint",
	}); err != nil {
		return samples, fmt.Errorf("sep receipt: %w", err)
	}

	// --- October 2026 ---
	s.clock.Set(dayUTC(2026, 10, 2, 3, 0))
	s.ids.Use("demo_po_oct_void")
	voidPO, err := s.purchases.Create(s.ctx, actorPreparer, purchase.Draft{
		Supplier: supplierFrom(refs.srinakarin), Buyer: "Ploy Preparer",
		DocumentDate: dateOnly(2026, 10, 2), DueDate: dateOnly(2026, 10, 17), CreditDays: 15,
		Project: refs.projInternal.Name, Reference: "REQ-HW-00", Remarks: "Initial workstation request", Warehouse: "Bangkok HQ",
		WithholdingRate: tax.Rate(0),
		Lines:           []purchase.Line{poLine(1, "27-inch Studio Monitor", refs.catEquip, "2", "unit", money.THB(1450000), tax.VATExcluded, "7")},
	}, idKey("po-oct-void-create"))
	if err != nil {
		return samples, fmt.Errorf("oct void po create: %w", err)
	}
	s.ids.Use("demo_po_oct_void_issue")
	voidPO, err = s.purchases.Issue(s.ctx, actorPreparer, voidPO.ID, voidPO.Version, "", "", idKey("po-oct-void-issue"))
	if err != nil {
		return samples, fmt.Errorf("oct void po issue: %w", err)
	}
	s.ids.Use("demo_po_oct_void_act")
	if _, err = s.purchases.Void(s.ctx, actorApprover, voidPO.ID, voidPO.Version, "Superseded by consolidated workstation PO", idKey("po-oct-void-act")); err != nil {
		return samples, fmt.Errorf("oct void po void: %w", err)
	}

	s.clock.Set(dayUTC(2026, 10, 5, 4, 0))
	overdueInv, err := s.createAndIssueSale("demo_sale_inv_oct_overdue", "oct-overdue", sales.Draft{
		Type: sales.TypeInvoice, Customer: customerFrom(refs.lanna),
		DocumentDate: dateOnly(2026, 10, 5), DueDate: dateOnly(2026, 11, 4),
		ProjectID: "", Reference: "LN-POS-2026-10",
		Remarks: "POS menu localization & seasonal rollout (งานปรับเมนู POS ล้านนา คาเฟ่)", WithholdingRate: tax.MustRate("3"),
		Lines: []sales.Line{saleLine(1, "POS Menu Localization Package", "1", "job", money.THB(4800000), 0, tax.VATExcluded, "7")},
	})
	if err != nil {
		return samples, fmt.Errorf("oct overdue invoice: %w", err)
	}
	samples.OverdueInvoiceID = overdueInv.ID

	s.clock.Set(dayUTC(2026, 10, 5, 6, 0))
	sepExpTotals, err := sepExp.Totals()
	if err != nil {
		return samples, err
	}
	s.ids.Use("demo_pay_out_sep")
	if _, err := s.payments.RecordCash(s.ctx, actorApprover, accounting.RecordPaymentInput{
		PaymentDate: dateOnly(2026, 10, 5), Method: "bank_transfer", Reference: "KBANK-OUT-20261005-01",
		Cash: sepExpTotals.Gross - sepExpTotals.Withholding,
		Allocations: []accounting.PaymentAllocationInput{{
			ExpenseID: sepExp.ID, Cash: sepExpTotals.Gross - sepExpTotals.Withholding,
			ConfirmedWithholding: sepExpTotals.Withholding, WithholdingReference: "50T-2026-0901",
		}},
	}, idKey("pay-out-sep")); err != nil {
		return samples, fmt.Errorf("sep expense payment: %w", err)
	}

	s.clock.Set(dayUTC(2026, 10, 8, 3, 0))
	s.ids.Use("demo_po_oct_closed")
	closedPO, err := s.purchases.Create(s.ctx, actorPreparer, purchase.Draft{
		Supplier: supplierFrom(refs.srinakarin), Buyer: "Ploy Preparer",
		DocumentDate: dateOnly(2026, 10, 8), DueDate: dateOnly(2026, 10, 23), CreditDays: 15,
		Project: refs.projInternal.Name, Reference: "REQ-HW-01", Remarks: "Consolidated studio workstation hardware (อุปกรณ์คอมพิวเตอร์สตูดิโอ)",
		Warehouse: "Bangkok HQ", WithholdingRate: tax.Rate(0),
		Lines: []purchase.Line{
			poLine(1, "27-inch Studio Monitor", refs.catEquip, "4", "unit", money.THB(1450000), tax.VATExcluded, "7"),
			poLine(2, "Ergonomic Desk & Chair Kit", refs.catOffice, "2", "set", money.THB(820000), tax.VATIncluded, "7"),
		},
	}, idKey("po-oct-closed-create"))
	if err != nil {
		return samples, fmt.Errorf("oct closed po create: %w", err)
	}
	s.ids.Use("demo_po_oct_closed_issue")
	closedPO, err = s.purchases.Issue(s.ctx, actorPreparer, closedPO.ID, closedPO.Version, "", "", idKey("po-oct-closed-issue"))
	if err != nil {
		return samples, fmt.Errorf("oct closed po issue: %w", err)
	}
	s.clock.Set(dayUTC(2026, 10, 12, 5, 0))
	s.ids.Use("demo_po_oct_closed_rc1")
	recv1, err := s.purchases.Receive(s.ctx, actorPreparer, closedPO.ID, closedPO.Version, purchase.ReceiptInput{
		ReceiptDate: dateOnly(2026, 10, 12), Warehouse: "Bangkok HQ", Note: "First batch delivery",
		Lines: []purchase.GoodsReceiptLine{
			{LineNumber: 1, Quantity: mustDecimal("2"), Warehouse: "Bangkok HQ"},
			{LineNumber: 2, Quantity: mustDecimal("2"), Warehouse: "Bangkok HQ"},
		},
	}, idKey("po-oct-closed-rc1"))
	if err != nil {
		return samples, fmt.Errorf("oct closed po receive 1: %w", err)
	}
	closedPO = recv1.Order
	s.clock.Set(dayUTC(2026, 10, 16, 5, 0))
	s.ids.Use("demo_po_oct_closed_rc2")
	recv2, err := s.purchases.Receive(s.ctx, actorPreparer, closedPO.ID, closedPO.Version, purchase.ReceiptInput{
		ReceiptDate: dateOnly(2026, 10, 16), Warehouse: "Bangkok HQ", Note: "Remaining monitors delivered",
		Lines: []purchase.GoodsReceiptLine{{LineNumber: 1, Quantity: mustDecimal("2"), Warehouse: "Bangkok HQ"}},
	}, idKey("po-oct-closed-rc2"))
	if err != nil {
		return samples, fmt.Errorf("oct closed po receive 2: %w", err)
	}
	closedPO = recv2.Order
	s.ids.Use("demo_po_oct_closed_close")
	if _, err = s.purchases.Close(s.ctx, actorApprover, closedPO.ID, closedPO.Version, "All ordered hardware received and billed", idKey("po-oct-closed-close")); err != nil {
		return samples, fmt.Errorf("oct closed po close: %w", err)
	}

	s.clock.Set(dayUTC(2026, 10, 10, 4, 0))
	voidInv, err := s.createAndIssueSale("demo_sale_inv_oct_void", "oct-void-inv", sales.Draft{
		Type: sales.TypeInvoice, Customer: customerFrom(refs.andaman),
		DocumentDate: dateOnly(2026, 10, 10), DueDate: dateOnly(2026, 10, 25),
		ProjectID: refs.projBooking.ID, Reference: "AD-TMP-01", Remarks: "Issued with wrong branch code", WithholdingRate: tax.MustRate("3"),
		Lines: []sales.Line{saleLine(1, "Initial Booking Mockup", "1", "job", money.THB(1200000), 0, tax.VATExcluded, "7")},
	})
	if err != nil {
		return samples, fmt.Errorf("oct void inv: %w", err)
	}
	s.ids.Use("demo_sale_inv_oct_void_act")
	if _, err := s.sales.Void(s.ctx, actorApprover, voidInv.ID, voidInv.Version, "Issued with wrong branch code", idKey("sale-oct-void-act")); err != nil {
		return samples, fmt.Errorf("oct void inv action: %w", err)
	}

	s.clock.Set(dayUTC(2026, 10, 14, 4, 0))
	rejQuote, err := s.createAndIssueSale("demo_sale_qt_oct_rej", "oct-rej-qt", sales.Draft{
		Type: sales.TypeQuotation, Customer: customerFrom(refs.lanna),
		DocumentDate: dateOnly(2026, 10, 14), DueDate: dateOnly(2026, 11, 14),
		ProjectID: "", Reference: "QT-LN-LOYALTY", Remarks: "Mobile loyalty app proposal", WithholdingRate: tax.MustRate("3"),
		Lines: []sales.Line{saleLine(1, "Loyalty Mobile App Scope", "1", "job", money.THB(9500000), 0, tax.VATExcluded, "7")},
	})
	if err != nil {
		return samples, fmt.Errorf("oct rejected quotation: %w", err)
	}
	s.ids.Use("demo_sale_qt_oct_rej_act")
	if _, err := s.sales.Reject(s.ctx, actorApprover, rejQuote.ID, rejQuote.Version, "Customer deferred mobile loyalty phase to 2027", idKey("sale-oct-rej-act")); err != nil {
		return samples, fmt.Errorf("oct reject quotation: %w", err)
	}

	s.clock.Set(dayUTC(2026, 10, 18, 4, 0))
	hwPDF := SyntheticSupplierBillPDF("Srinakarin Office Supply Bill SR-2026-1018", "PO linked hardware delivery - synthetic demo PDF")
	hwExp, err := s.createAndApproveExpense("demo_exp_oct_hw", "oct-hw", expense.Draft{
		Supplier: supplierFrom(refs.srinakarin), PurchaseOrderID: closedPO.ID,
		DocumentDate: dateOnly(2026, 10, 18), SupplierDocumentNumber: "SR-2026-1018",
		Project: refs.projInternal.Name, Reference: "BILL-HW-01", Remarks: "Hardware invoice fulfilling closed workstation PO",
		WithholdingRate: tax.Rate(0),
		Lines: []expense.Line{
			expLine(1, "27-inch Studio Monitor (4 units)", refs.catEquip, "4", "unit", money.THB(1450000), tax.VATExcluded, "7"),
			expLine(2, "Ergonomic Desk & Chair Kit (2 sets)", refs.catOffice, "2", "set", money.THB(820000), tax.VATIncluded, "7"),
		},
	}, hwPDF, "srinakarin-bill-202610.pdf")
	if err != nil {
		return samples, fmt.Errorf("oct hardware expense: %w", err)
	}
	s.clock.Set(dayUTC(2026, 10, 25, 6, 0))
	hwTotals, err := hwExp.Totals()
	if err != nil {
		return samples, err
	}
	s.ids.Use("demo_pay_out_oct_hw")
	hwPay, err := s.payments.RecordCash(s.ctx, actorApprover, accounting.RecordPaymentInput{
		PaymentDate: dateOnly(2026, 10, 25), Method: "bank_transfer", Reference: "KBANK-OUT-20261025-01",
		Cash: hwTotals.Gross,
		Allocations: []accounting.PaymentAllocationInput{{
			ExpenseID: hwExp.ID, Cash: hwTotals.Gross,
		}},
	}, idKey("pay-out-oct-hw"))
	if err != nil {
		return samples, fmt.Errorf("oct hw payment: %w", err)
	}
	if err := s.ensurePaymentAttachment("demo_att_pay_out_hw", hwPay.ID, payment.DirectionOutgoing, "transfer-slip-out-01.png", SyntheticReceiptPNG(1)); err != nil {
		return samples, fmt.Errorf("oct hw payment attachment: %w", err)
	}

	// --- November 2026 (Default Dashboard Window) ---
	// Sell Chain #1: Quotation -> Accepted -> Converted Invoice -> Tax Invoice -> 2 Partial Payments -> 2 Receipts (Settled)
	s.clock.Set(dayUTC(2026, 11, 1, 3, 0))
	accQuote, err := s.createAndIssueSale("demo_sale_qt_nov_acc", "nov-qt-acc", sales.Draft{
		Type: sales.TypeQuotation, Customer: customerFrom(refs.chaoPhraya),
		DocumentDate: dateOnly(2026, 11, 1), DueDate: dateOnly(2026, 12, 1),
		ProjectID: refs.projCommerce.ID, Reference: "CP-RFP-2026-11",
		Remarks:       "Q4 Commerce Architecture & Managed Cloud (งานพัฒนาแพลตฟอร์มและดูแลระบบคลาวด์)",
		InternalNotes: "Key retail account renewal", WithholdingRate: tax.MustRate("3"),
		Lines: []sales.Line{
			saleLine(1, "Web Architecture Sprint (ออกแบบสถาปัตยกรรมเว็บ)", "1", "sprint", money.THB(8500000), money.THB(200000), tax.VATExcluded, "7"),
			saleLine(2, "Managed Cloud Retainer (ดูแลระบบคลาวด์)", "1", "month", money.THB(3200000), 0, tax.VATExcluded, "7"),
		},
	})
	if err != nil {
		return samples, fmt.Errorf("nov accepted quotation: %w", err)
	}
	s.ids.Use("demo_sale_qt_nov_acc_accept")
	accQuote, err = s.sales.Accept(s.ctx, actorOwner, accQuote.ID, accQuote.Version, idKey("nov-qt-acc-accept"))
	if err != nil {
		return samples, fmt.Errorf("nov accept quotation: %w", err)
	}
	samples.AcceptedQuotationID = accQuote.ID

	s.clock.Set(dayUTC(2026, 11, 3, 3, 0))
	s.ids.Use("demo_sale_inv_nov_settled")
	settledInv, err := s.sales.Convert(s.ctx, actorPreparer, accQuote.ID, accQuote.Version, idKey("nov-qt-convert"))
	if err != nil {
		return samples, fmt.Errorf("nov convert quotation: %w", err)
	}
	s.ids.Use("demo_sale_inv_nov_settled_upd")
	settledInv, err = s.sales.Update(s.ctx, actorPreparer, settledInv.ID, settledInv.Version, sales.Draft{
		Type: sales.TypeInvoice, Customer: settledInv.Customer,
		DocumentDate: dateOnly(2026, 11, 3), DueDate: dateOnly(2026, 12, 3),
		ProjectID: settledInv.ProjectID, Reference: settledInv.Reference,
		Remarks: settledInv.Remarks, InternalNotes: settledInv.InternalNotes,
		WithholdingRate: settledInv.WithholdingRate, Lines: settledInv.Lines,
	}, idKey("nov-inv-settled-upd"))
	if err != nil {
		return samples, fmt.Errorf("nov update converted invoice: %w", err)
	}
	s.ids.Use("demo_sale_inv_nov_settled_issue")
	settledInv, err = s.sales.Issue(s.ctx, actorPreparer, settledInv.ID, settledInv.Version, "", "", idKey("nov-inv-settled-issue"))
	if err != nil {
		return samples, fmt.Errorf("nov issue converted invoice: %w", err)
	}
	samples.SettledInvoiceID = settledInv.ID

	s.ids.Use("demo_sale_tiv_nov_01")
	tiv1, err := s.sales.CreateTaxInvoice(s.ctx, actorApprover, sales.TaxInvoiceDraft{
		SourceInvoiceID: settledInv.ID, DocumentDate: dateOnly(2026, 11, 3), TaxDate: dateOnly(2026, 11, 3),
		Reference: "TIV-CP-2026-11", Remarks: "Tax invoice issued on delivery milestone",
	}, idKey("nov-tiv-01-create"))
	if err != nil {
		return samples, fmt.Errorf("nov tiv 1 create: %w", err)
	}
	s.ids.Use("demo_sale_tiv_nov_01_issue")
	if _, err := s.sales.Issue(s.ctx, actorPreparer, tiv1.ID, tiv1.Version, "", "", idKey("nov-tiv-01-issue")); err != nil {
		return samples, fmt.Errorf("nov tiv 1 issue: %w", err)
	}

	s.clock.Set(dayUTC(2026, 11, 8, 5, 0))
	s.ids.Use("demo_pay_in_nov_01")
	inPay1, err := s.incoming.Record(s.ctx, actorApprover, accounting.RecordIncomingPaymentInput{
		PaymentDate: dateOnly(2026, 11, 8), Method: "bank_transfer", PaymentAccountID: refs.acctKBank.ID,
		Reference: "KBANK-IN-20261108-01", Cash: money.THB(6000000),
		Allocations: []accounting.IncomingPaymentAllocationInput{{
			InvoiceID: settledInv.ID, Cash: money.THB(6000000), ConfirmedWithholding: money.THB(180000), WithholdingReference: "WHT-CP-2026-1101",
		}},
	}, idKey("pay-in-nov-01"))
	if err != nil {
		return samples, fmt.Errorf("nov incoming payment 1: %w", err)
	}
	if err := s.ensurePaymentAttachment("demo_att_pay_in_cp", inPay1.ID, payment.DirectionIncoming, "incoming-slip-cp-01.png", SyntheticReceiptPNG(2)); err != nil {
		return samples, fmt.Errorf("nov incoming payment attachment: %w", err)
	}
	rc1, err := s.createAndIssueReceipt("demo_sale_rc_nov_01", "nov-rc-01", sales.ReceiptDraft{
		SourceInvoiceID: settledInv.ID, AllocationIDs: []string{inPay1.Allocations[0].ID},
		DocumentDate: dateOnly(2026, 11, 8), Reference: "RC-CP-202611-1", Remarks: "Partial payment installment 1",
	})
	if err != nil {
		return samples, fmt.Errorf("nov receipt 1: %w", err)
	}
	samples.ReceiptID = rc1.ID

	s.clock.Set(dayUTC(2026, 11, 18, 5, 0))
	settledTotals, err := settledInv.Totals()
	if err != nil {
		return samples, err
	}
	remCash1 := settledTotals.Gross - settledTotals.Withholding - money.THB(6000000)
	remWHT1 := settledTotals.Withholding - money.THB(180000)
	s.ids.Use("demo_pay_in_nov_02")
	inPay2, err := s.incoming.Record(s.ctx, actorApprover, accounting.RecordIncomingPaymentInput{
		PaymentDate: dateOnly(2026, 11, 18), Method: "bank_transfer", PaymentAccountID: refs.acctKBank.ID,
		Reference: "KBANK-IN-20261118-02", Cash: remCash1,
		Allocations: []accounting.IncomingPaymentAllocationInput{{
			InvoiceID: settledInv.ID, Cash: remCash1, ConfirmedWithholding: remWHT1, WithholdingReference: "WHT-CP-2026-1102",
		}},
	}, idKey("pay-in-nov-02"))
	if err != nil {
		return samples, fmt.Errorf("nov incoming payment 2: %w", err)
	}
	if _, err := s.createAndIssueReceipt("demo_sale_rc_nov_02", "nov-rc-02", sales.ReceiptDraft{
		SourceInvoiceID: settledInv.ID, AllocationIDs: []string{inPay2.Allocations[0].ID},
		DocumentDate: dateOnly(2026, 11, 18), Reference: "RC-CP-202611-2", Remarks: "Final settlement receipt",
	}); err != nil {
		return samples, fmt.Errorf("nov receipt 2: %w", err)
	}

	// Expense #3 (Nov): Multi-category 3-line split + attachment + partial payment + reversed duplicate payment
	s.clock.Set(dayUTC(2026, 11, 4, 4, 0))
	novCloudExp, err := s.createAndApproveExpense("demo_exp_nov_cloud", "nov-cloud", expense.Draft{
		Supplier: supplierFrom(refs.mekong), DocumentDate: dateOnly(2026, 11, 4), SupplierDocumentNumber: "MK-2026-1104",
		Project: refs.projCommerce.Name, Reference: "CLOUD-NOV", Remarks: "November cloud hosting, advisory, and courier",
		InternalNotes: "Includes annual failover drill surcharge - internal note", WithholdingRate: tax.MustRate("3"),
		Lines: []expense.Line{
			expLine(1, "Production Kubernetes & DB hosting", refs.catCloud, "1", "month", money.THB(2200000), tax.VATExcluded, "7"),
			expLine(2, "Disaster recovery architecture review", refs.catProf, "1", "job", money.THB(850000), tax.VATExcluded, "7"),
			expLine(3, "Hardware token courier fee", refs.catTravel, "1", "trip", money.THB(35000), tax.VATNone, "0"),
		},
	}, SyntheticReceiptPNG(3), "mekong-cloud-nov-bill.png")
	if err != nil {
		return samples, fmt.Errorf("nov cloud expense: %w", err)
	}

	s.clock.Set(dayUTC(2026, 11, 10, 5, 0))
	s.ids.Use("demo_pay_out_nov_01")
	if _, err := s.payments.RecordCash(s.ctx, actorApprover, accounting.RecordPaymentInput{
		PaymentDate: dateOnly(2026, 11, 10), Method: "bank_transfer", Reference: "KBANK-OUT-20261110-01",
		Cash: money.THB(1000000),
		Allocations: []accounting.PaymentAllocationInput{{
			ExpenseID: novCloudExp.ID, Cash: money.THB(1000000), ConfirmedWithholding: money.THB(50000), WithholdingReference: "50T-2026-1101",
		}},
	}, idKey("pay-out-nov-01")); err != nil {
		return samples, fmt.Errorf("nov cloud partial payment: %w", err)
	}

	s.clock.Set(dayUTC(2026, 11, 12, 5, 0))
	s.ids.Use("demo_pay_out_nov_rev")
	dupOutPay, err := s.payments.RecordCash(s.ctx, actorApprover, accounting.RecordPaymentInput{
		PaymentDate: dateOnly(2026, 11, 12), Method: "bank_transfer", Reference: "KBANK-OUT-20261112-DUP",
		Cash: money.THB(500000),
		Allocations: []accounting.PaymentAllocationInput{{
			ExpenseID: novCloudExp.ID, Cash: money.THB(500000),
		}},
	}, idKey("pay-out-nov-dup"))
	if err != nil {
		return samples, fmt.Errorf("nov dup outgoing payment: %w", err)
	}
	s.ids.Use("demo_pay_out_nov_rev_act")
	if _, err := s.payments.Reverse(s.ctx, actorApprover, dupOutPay.ID, "Duplicate transfer reference entered by mistake", idKey("pay-out-nov-rev")); err != nil {
		return samples, fmt.Errorf("nov reverse outgoing payment: %w", err)
	}

	// Open PO #2 (Nov): Issued + Partial Receiving -> stays open commitment
	s.clock.Set(dayUTC(2026, 11, 6, 3, 0))
	s.ids.Use("demo_po_nov_open")
	openPO, err := s.purchases.Create(s.ctx, actorPreparer, purchase.Draft{
		Supplier: supplierFrom(refs.bangkok), Buyer: "Ploy Preparer",
		DocumentDate: dateOnly(2026, 11, 6), DueDate: dateOnly(2026, 12, 6), CreditDays: 30,
		Project: refs.projBooking.Name, Reference: "REQ-PRT-02", Remarks: "Event collateral and packaging proofs (งานพิมพ์สื่อประชาสัมพันธ์และกล่องตัวอย่าง)",
		Warehouse: "Phuket Partner Hub", WithholdingRate: tax.MustRate("3"),
		Lines: []purchase.Line{
			poLine(1, "Packaging Proof Box (กล่องตัวอย่างบรรจุภัณฑ์)", refs.catPrint, "500", "box", money.THB(9500), tax.VATExcluded, "7"),
			poLine(2, "Display Banner Kit (ชุดป้ายแสดงผล)", refs.catPrint, "10", "set", money.THB(185000), tax.VATExcluded, "7"),
		},
	}, idKey("po-nov-open-create"))
	if err != nil {
		return samples, fmt.Errorf("nov open po create: %w", err)
	}
	s.ids.Use("demo_po_nov_open_issue")
	openPO, err = s.purchases.Issue(s.ctx, actorPreparer, openPO.ID, openPO.Version, "", "", idKey("po-nov-open-issue"))
	if err != nil {
		return samples, fmt.Errorf("nov open po issue: %w", err)
	}
	s.clock.Set(dayUTC(2026, 11, 12, 4, 0))
	s.ids.Use("demo_po_nov_open_rc1")
	openRecv, err := s.purchases.Receive(s.ctx, actorPreparer, openPO.ID, openPO.Version, purchase.ReceiptInput{
		ReceiptDate: dateOnly(2026, 11, 12), Warehouse: "Phuket Partner Hub", Note: "Partial first delivery of 250 boxes and 5 kits",
		Lines: []purchase.GoodsReceiptLine{
			{LineNumber: 1, Quantity: mustDecimal("250"), Warehouse: "Phuket Partner Hub"},
			{LineNumber: 2, Quantity: mustDecimal("5"), Warehouse: "Phuket Partner Hub"},
		},
	}, idKey("po-nov-open-rc1"))
	if err != nil {
		return samples, fmt.Errorf("nov open po receive: %w", err)
	}
	samples.OpenPurchaseOrderID = openRecv.Order.ID

	// Sell Chain #2 (Nov): Partially paid overdue invoice -> Tax Invoice (tax_date) -> Partial Payment -> Receipt -> Credit Note (different tax_date)
	s.clock.Set(dayUTC(2026, 11, 7, 3, 0))
	partialInv, err := s.createAndIssueSale("demo_sale_inv_nov_partial", "nov-inv-partial", sales.Draft{
		Type: sales.TypeInvoice, Customer: customerFrom(refs.andaman),
		DocumentDate: dateOnly(2026, 11, 7), DueDate: dateOnly(2026, 11, 22),
		ProjectID: refs.projBooking.ID, Reference: "AD-MILESTONE-01",
		Remarks: "Andaman Booking Portal Milestone 1 & UX Workshop (งวดที่ 1 ระบบจองอันดามัน)", WithholdingRate: tax.MustRate("3"),
		Lines: []sales.Line{
			saleLine(1, "Booking Portal Milestone 1", "1", "job", money.THB(6400000), 0, tax.VATExcluded, "7"),
			saleLine(2, "UX Design Workshop (เวิร์กชอปออกแบบ)", "2", "day", money.THB(800000), 0, tax.VATExcluded, "7"),
		},
	})
	if err != nil {
		return samples, fmt.Errorf("nov partial inv: %w", err)
	}
	samples.PartialInvoiceID = partialInv.ID

	s.ids.Use("demo_sale_tiv_nov_02")
	tiv2, err := s.sales.CreateTaxInvoice(s.ctx, actorApprover, sales.TaxInvoiceDraft{
		SourceInvoiceID: partialInv.ID, DocumentDate: dateOnly(2026, 11, 7), TaxDate: dateOnly(2026, 11, 7),
		Reference: "TIV-AD-2026-11", Remarks: "Tax invoice for Milestone 1 & Workshop",
	}, idKey("nov-tiv-02-create"))
	if err != nil {
		return samples, fmt.Errorf("nov tiv 2 create: %w", err)
	}
	s.ids.Use("demo_sale_tiv_nov_02_issue")
	tiv2, err = s.sales.Issue(s.ctx, actorPreparer, tiv2.ID, tiv2.Version, "", "", idKey("nov-tiv-02-issue"))
	if err != nil {
		return samples, fmt.Errorf("nov tiv 2 issue: %w", err)
	}
	samples.TaxInvoiceID = tiv2.ID

	s.clock.Set(dayUTC(2026, 11, 14, 5, 0))
	s.ids.Use("demo_pay_in_nov_03")
	inPay3, err := s.incoming.Record(s.ctx, actorApprover, accounting.RecordIncomingPaymentInput{
		PaymentDate: dateOnly(2026, 11, 14), Method: "bank_transfer", PaymentAccountID: refs.acctSCB.ID,
		Reference: "SCB-IN-20261114-01", Cash: money.THB(4000000),
		Allocations: []accounting.IncomingPaymentAllocationInput{{
			InvoiceID: partialInv.ID, Cash: money.THB(4000000), ConfirmedWithholding: money.THB(120000), WithholdingReference: "WHT-AD-2026-1101",
		}},
	}, idKey("pay-in-nov-03"))
	if err != nil {
		return samples, fmt.Errorf("nov incoming payment 3: %w", err)
	}
	if _, err := s.createAndIssueReceipt("demo_sale_rc_nov_03", "nov-rc-03", sales.ReceiptDraft{
		SourceInvoiceID: partialInv.ID, AllocationIDs: []string{inPay3.Allocations[0].ID},
		DocumentDate: dateOnly(2026, 11, 14), Reference: "RC-AD-202611", Remarks: "Partial deposit receipt",
	}); err != nil {
		return samples, fmt.Errorf("nov receipt 3: %w", err)
	}

	s.clock.Set(dayUTC(2026, 11, 16, 4, 0))
	s.ids.Use("demo_sale_cn_nov_01")
	cn1, err := s.sales.CreateAdjustment(s.ctx, actorPreparer, sales.AdjustmentDraft{
		Type: sales.TypeCreditNote, SourceDocumentID: tiv2.ID,
		DocumentDate: dateOnly(2026, 11, 16), TaxDate: dateOnly(2026, 11, 20),
		Reference: "CN-AD-2026-11", Remarks: "Credit note for 1 canceled UX workshop day",
		Reason: "Reduced UX workshop scope from 2 days to 1 day (ปรับลดขอบเขตเวิร์กชอป)",
		Lines: []sales.AdjustmentLineDraft{{
			SourceLineNumber: 2,
			Line:             saleLine(1, "UX Design Workshop (เวิร์กชอปออกแบบ)", "1", "day", money.THB(800000), 0, tax.VATExcluded, "7"),
		}},
	}, idKey("nov-cn-01-create"))
	if err != nil {
		return samples, fmt.Errorf("nov credit note create: %w", err)
	}
	s.ids.Use("demo_sale_cn_nov_01_issue")
	cn1, err = s.sales.Issue(s.ctx, actorPreparer, cn1.ID, cn1.Version, "", "", idKey("nov-cn-01-issue"))
	if err != nil {
		return samples, fmt.Errorf("nov credit note issue: %w", err)
	}
	samples.CreditNoteID = cn1.ID

	// Sell Chain #3 (Nov): Dual-role contact invoice + reversed incoming payment + Debit Note
	s.clock.Set(dayUTC(2026, 11, 11, 3, 0))
	unpaidInv, err := s.createAndIssueSale("demo_sale_inv_nov_unpaid", "nov-inv-unpaid", sales.Draft{
		Type: sales.TypeInvoice, Customer: customerFrom(refs.bangkok),
		DocumentDate: dateOnly(2026, 11, 11), DueDate: dateOnly(2026, 12, 11),
		ProjectID: refs.projCommerce.ID, Reference: "BKK-PRINT-WEB",
		Remarks: "Brand Portal Integration Services (บริการเชื่อมต่อระบบพอร์ทัล)", WithholdingRate: tax.MustRate("3"),
		Lines: []sales.Line{saleLine(1, "Brand Portal API Integration", "1", "job", money.THB(4200000), 0, tax.VATExcluded, "7")},
	})
	if err != nil {
		return samples, fmt.Errorf("nov unpaid inv: %w", err)
	}

	s.clock.Set(dayUTC(2026, 11, 15, 5, 0))
	s.ids.Use("demo_pay_in_nov_rev")
	revInPay, err := s.incoming.Record(s.ctx, actorApprover, accounting.RecordIncomingPaymentInput{
		PaymentDate: dateOnly(2026, 11, 15), Method: "bank_transfer", PaymentAccountID: refs.acctKBank.ID,
		Reference: "KBANK-IN-20261115-RET", Cash: money.THB(1500000),
		Allocations: []accounting.IncomingPaymentAllocationInput{{
			InvoiceID: unpaidInv.ID, Cash: money.THB(1500000),
		}},
	}, idKey("pay-in-nov-rev-create"))
	if err != nil {
		return samples, fmt.Errorf("nov reversed incoming create: %w", err)
	}
	s.ids.Use("demo_pay_in_nov_rev_act")
	revInPay, err = s.incoming.Reverse(s.ctx, actorApprover, revInPay.ID, "Customer transfer returned by bank", idKey("pay-in-nov-rev-act"))
	if err != nil {
		return samples, fmt.Errorf("nov reversed incoming reverse: %w", err)
	}
	samples.ReversedPaymentID = revInPay.ID

	s.clock.Set(dayUTC(2026, 11, 19, 4, 0))
	s.ids.Use("demo_sale_dn_nov_01")
	dn1, err := s.sales.CreateAdjustment(s.ctx, actorPreparer, sales.AdjustmentDraft{
		Type: sales.TypeDebitNote, SourceDocumentID: unpaidInv.ID,
		DocumentDate: dateOnly(2026, 11, 19), TaxDate: dateOnly(2026, 11, 19),
		Reference: "DN-BKK-2026-11", Remarks: "Additional rush deployment support charge",
		Reason: "Additional rush holiday deployment support (ค่าบริการติดตั้งด่วนนอกเวลา)",
		Lines: []sales.AdjustmentLineDraft{{
			SourceLineNumber: 0,
			Line:             saleLine(1, "Rush Holiday Deployment Support", "1", "job", money.THB(650000), 0, tax.VATExcluded, "7"),
		}},
	}, idKey("nov-dn-01-create"))
	if err != nil {
		return samples, fmt.Errorf("nov debit note create: %w", err)
	}
	s.ids.Use("demo_sale_dn_nov_01_issue")
	dn1, err = s.sales.Issue(s.ctx, actorPreparer, dn1.ID, dn1.Version, "", "", idKey("nov-dn-01-issue"))
	if err != nil {
		return samples, fmt.Errorf("nov debit note issue: %w", err)
	}
	samples.DebitNoteID = dn1.ID

	// Expense #4 (Nov): Linked to open PO #2, approved, UNPAID payable
	s.clock.Set(dayUTC(2026, 11, 14, 4, 0))
	linkedExp, err := s.createAndApproveExpense("demo_exp_nov_print_po", "nov-print-po", expense.Draft{
		Supplier: supplierFrom(refs.bangkok), PurchaseOrderID: openPO.ID,
		DocumentDate: dateOnly(2026, 11, 14), SupplierDocumentNumber: "BKK-2026-1114",
		Project: refs.projBooking.Name, Reference: "BILL-PRT-01", Remarks: "First partial billing against open print PO",
		WithholdingRate: tax.MustRate("3"),
		Lines: []expense.Line{
			expLine(1, "Packaging Proof Box (250 boxes)", refs.catPrint, "250", "box", money.THB(9500), tax.VATExcluded, "7"),
			expLine(2, "Display Banner Kit (5 sets)", refs.catPrint, "5", "set", money.THB(185000), tax.VATExcluded, "7"),
		},
	}, nil, "")
	if err != nil {
		return samples, fmt.Errorf("nov linked po expense: %w", err)
	}
	samples.LinkedExpenseID = linkedExp.ID

	// Expense #8 (Nov): Rejected expense
	s.clock.Set(dayUTC(2026, 11, 15, 4, 0))
	s.ids.Use("demo_exp_nov_rejected")
	rejExp, err := s.expenses.Create(s.ctx, actorPreparer, expense.Draft{
		Supplier: supplierFrom(refs.srinakarin), DocumentDate: dateOnly(2026, 11, 15), SupplierDocumentNumber: "SR-2026-1115",
		Project: refs.projInternal.Name, Reference: "MISC-01", Remarks: "Uncategorized office hardware request",
		WithholdingRate: tax.Rate(0),
		Lines:           []expense.Line{expLine(1, "Office accessory bundle", refs.catOffice, "1", "lot", money.THB(240000), tax.VATExcluded, "7")},
	}, idKey("exp-nov-rej-create"))
	if err != nil {
		return samples, fmt.Errorf("nov rejected expense create: %w", err)
	}
	s.ids.Use("demo_exp_nov_rejected_sub")
	rejExp, err = s.expenses.Submit(s.ctx, actorPreparer, rejExp.ID, rejExp.Version, idKey("exp-nov-rej-submit"))
	if err != nil {
		return samples, fmt.Errorf("nov rejected expense submit: %w", err)
	}
	s.ids.Use("demo_exp_nov_rejected_act")
	if _, err := s.expenses.Reject(s.ctx, actorApprover, rejExp.ID, rejExp.Version, "Missing itemized VAT breakdown on supplier tax invoice", idKey("exp-nov-rej-act")); err != nil {
		return samples, fmt.Errorf("nov rejected expense reject: %w", err)
	}

	// Expense #5 (Nov): Approved petty cash expense paid in full via cash
	s.clock.Set(dayUTC(2026, 11, 18, 4, 0))
	pettyExp, err := s.createAndApproveExpense("demo_exp_nov_petty", "nov-petty", expense.Draft{
		Supplier: supplierFrom(refs.srinakarin), DocumentDate: dateOnly(2026, 11, 18), SupplierDocumentNumber: "SR-2026-1118",
		Project: refs.projInternal.Name, Reference: "PETTY-11", Remarks: "Stationery & local messenger dispatch",
		WithholdingRate: tax.Rate(0),
		Lines: []expense.Line{
			expLine(1, "A4 paper & printer toner", refs.catOffice, "1", "lot", money.THB(195000), tax.VATIncluded, "7"),
			expLine(2, "Messenger delivery Bangkok", refs.catTravel, "2", "trip", money.THB(35000), tax.VATNone, "0"),
		},
	}, nil, "")
	if err != nil {
		return samples, fmt.Errorf("nov petty expense: %w", err)
	}
	s.clock.Set(dayUTC(2026, 11, 19, 6, 0))
	pettyTotals, err := pettyExp.Totals()
	if err != nil {
		return samples, err
	}
	s.ids.Use("demo_pay_out_nov_petty")
	if _, err := s.payments.RecordCash(s.ctx, actorApprover, accounting.RecordPaymentInput{
		PaymentDate: dateOnly(2026, 11, 19), Method: "cash", Reference: "PETTY-20261119-01",
		Cash:        pettyTotals.Gross,
		Allocations: []accounting.PaymentAllocationInput{{ExpenseID: pettyExp.ID, Cash: pettyTotals.Gross}},
	}, idKey("pay-out-nov-petty")); err != nil {
		return samples, fmt.Errorf("nov petty payment: %w", err)
	}

	// Sent Quotation (ready for interactive Accept -> Convert -> Issue in E2E)
	s.clock.Set(dayUTC(2026, 11, 20, 4, 0))
	sentQuote, err := s.createAndIssueSale("demo_sale_qt_nov_sent", "nov-qt-sent", sales.Draft{
		Type: sales.TypeQuotation, Customer: customerFrom(refs.andaman),
		DocumentDate: dateOnly(2026, 11, 20), DueDate: dateOnly(2026, 12, 20),
		ProjectID: refs.projBooking.ID, Reference: "AD-PHASE2-QT",
		Remarks: "Phase 2 Mobile Check-in Module Proposal (ข้อเสนองานระยะที่ 2)", WithholdingRate: tax.MustRate("3"),
		Lines: []sales.Line{saleLine(1, "Mobile Check-in Feature Sprint", "1", "sprint", money.THB(7800000), 0, tax.VATExcluded, "7")},
	})
	if err != nil {
		return samples, fmt.Errorf("nov sent quotation: %w", err)
	}
	samples.SentQuotationID = sentQuote.ID

	// Expense #6 (Nov): Submitted expense awaiting review
	s.clock.Set(dayUTC(2026, 11, 22, 4, 0))
	s.ids.Use("demo_exp_nov_submitted")
	subExp, err := s.expenses.Create(s.ctx, actorPreparer, expense.Draft{
		Supplier: supplierFrom(refs.mekong), DocumentDate: dateOnly(2026, 11, 22), SupplierDocumentNumber: "MK-2026-1122",
		Project: refs.projBooking.Name, Reference: "CDN-NOV", Remarks: "Edge CDN burst capacity for booking launch",
		WithholdingRate: tax.MustRate("3"),
		Lines:           []expense.Line{expLine(1, "Edge CDN bandwidth add-on", refs.catCloud, "1", "month", money.THB(1250000), tax.VATExcluded, "7")},
	}, idKey("exp-nov-sub-create"))
	if err != nil {
		return samples, fmt.Errorf("nov submitted expense create: %w", err)
	}
	s.ids.Use("demo_exp_nov_submitted_act")
	subExp, err = s.expenses.Submit(s.ctx, actorPreparer, subExp.ID, subExp.Version, idKey("exp-nov-sub-submit"))
	if err != nil {
		return samples, fmt.Errorf("nov submitted expense submit: %w", err)
	}
	samples.SubmittedExpenseID = subExp.ID

	// Drafts for Operational Queue (Draft PO, Draft Expense, Draft Invoice)
	s.clock.Set(dayUTC(2026, 11, 24, 4, 0))
	s.ids.Use("demo_po_nov_draft")
	if _, err := s.purchases.Create(s.ctx, actorPreparer, purchase.Draft{
		Supplier: supplierFrom(refs.mekong), Buyer: "Ploy Preparer",
		DocumentDate: dateOnly(2026, 11, 24), DueDate: dateOnly(2026, 12, 24), CreditDays: 30,
		Project: refs.projCommerce.Name, Reference: "REQ-CLOUD-DEC", Remarks: "December reserved capacity draft PO",
		Warehouse: "Cloud", WithholdingRate: tax.MustRate("3"),
		Lines: []purchase.Line{poLine(1, "Reserved Compute Nodes (3 months)", refs.catCloud, "1", "lot", money.THB(5400000), tax.VATExcluded, "7")},
	}, idKey("po-nov-draft")); err != nil {
		return samples, fmt.Errorf("nov draft po: %w", err)
	}

	s.clock.Set(dayUTC(2026, 11, 25, 4, 0))
	s.ids.Use("demo_exp_nov_draft")
	draftExp, err := s.expenses.Create(s.ctx, actorPreparer, expense.Draft{
		Supplier: supplierFrom(refs.bangkok), DocumentDate: dateOnly(2026, 11, 25), SupplierDocumentNumber: "BKK-DRAFT-01",
		Project: refs.projCommerce.Name, Reference: "PRINT-DRAFT", Remarks: "Draft stationery and brochure proof",
		WithholdingRate: tax.MustRate("3"),
		Lines:           []expense.Line{expLine(1, "Sales brochure proof print", refs.catPrint, "100", "box", money.THB(15000), tax.VATExcluded, "7")},
	}, idKey("exp-nov-draft"))
	if err != nil {
		return samples, fmt.Errorf("nov draft expense: %w", err)
	}
	samples.DraftExpenseID = draftExp.ID

	s.clock.Set(dayUTC(2026, 11, 26, 4, 0))
	s.ids.Use("demo_sale_inv_nov_draft")
	if _, err := s.sales.Create(s.ctx, actorPreparer, sales.Draft{
		Type: sales.TypeInvoice, Customer: customerFrom(refs.chaoPhraya),
		DocumentDate: dateOnly(2026, 11, 26), DueDate: dateOnly(2026, 12, 26),
		ProjectID: refs.projCommerce.ID, Reference: "CP-DEC-PREP",
		Remarks: "Draft December retainer invoice awaiting review", WithholdingRate: tax.MustRate("3"),
		Lines: []sales.Line{saleLine(1, "Managed Cloud Retainer (December prep)", "1", "month", money.THB(3200000), 0, tax.VATExcluded, "7")},
	}, idKey("sale-inv-nov-draft")); err != nil {
		return samples, fmt.Errorf("nov draft invoice: %w", err)
	}

	return samples, nil
}

func (s *seeder) createAndIssueSale(idPrefix, keySuffix string, draft sales.Draft) (sales.Document, error) {
	s.ids.Use(idPrefix)
	doc, err := s.sales.Create(s.ctx, actorPreparer, draft, idKey("sale-create-"+keySuffix))
	if err != nil {
		return sales.Document{}, err
	}
	s.ids.Use(idPrefix + "_issue")
	return s.sales.Issue(s.ctx, actorPreparer, doc.ID, doc.Version, "", "", idKey("sale-issue-"+keySuffix))
}

func (s *seeder) createAndIssueReceipt(idPrefix, keySuffix string, draft sales.ReceiptDraft) (sales.Document, error) {
	s.ids.Use(idPrefix)
	doc, err := s.sales.CreateReceipt(s.ctx, actorPreparer, draft, idKey("rc-create-"+keySuffix))
	if err != nil {
		return sales.Document{}, err
	}
	s.ids.Use(idPrefix + "_issue")
	return s.sales.Issue(s.ctx, actorPreparer, doc.ID, doc.Version, "", "", idKey("rc-issue-"+keySuffix))
}

func (s *seeder) createAndApproveExpense(idPrefix, keySuffix string, draft expense.Draft, attachment []byte, filename string) (expense.Expense, error) {
	s.ids.Use(idPrefix)
	exp, err := s.expenses.Create(s.ctx, actorPreparer, draft, idKey("exp-create-"+keySuffix))
	if err != nil {
		return expense.Expense{}, err
	}
	if len(attachment) > 0 && filename != "" && exp.Status == expense.StatusDraft {
		existing, err := s.attach.ListExpense(s.ctx, actorPreparer, exp.ID)
		if err != nil {
			return expense.Expense{}, err
		}
		if !hasMatchingAttachment(existing, filename, sha256Hex(attachment)) {
			s.ids.Use(idPrefix + "_att")
			if _, err := s.attach.UploadExpense(s.ctx, actorPreparer, exp.ID, filename, bytes.NewReader(attachment)); err != nil {
				return expense.Expense{}, err
			}
		}
	}
	s.ids.Use(idPrefix + "_sub")
	exp, err = s.expenses.Submit(s.ctx, actorPreparer, exp.ID, exp.Version, idKey("exp-submit-"+keySuffix))
	if err != nil {
		return expense.Expense{}, err
	}
	s.ids.Use(idPrefix + "_appr")
	return s.expenses.Approve(s.ctx, actorApprover, exp.ID, exp.Version, idKey("exp-approve-"+keySuffix))
}

func (s *seeder) ensurePaymentAttachment(idPrefix, paymentID string, direction payment.Direction, filename string, data []byte) error {
	existing, err := s.attach.ListPayment(s.ctx, actorApprover, paymentID, direction)
	if err != nil {
		return err
	}
	if hasMatchingAttachment(existing, filename, sha256Hex(data)) {
		return nil
	}
	s.ids.Use(idPrefix)
	_, err = s.attach.UploadPayment(s.ctx, actorApprover, paymentID, direction, filename, bytes.NewReader(data))
	return err
}

func (s *seeder) collectCounts() (Counts, error) {
	var counts Counts
	contacts, err := s.contacts.List(s.ctx, actorOwner)
	if err != nil {
		return counts, err
	}
	counts.Contacts = len(contacts)
	items, err := s.items.List(s.ctx, actorOwner)
	if err != nil {
		return counts, err
	}
	counts.Items = len(items)
	projects, err := s.projects.List(s.ctx, actorOwner)
	if err != nil {
		return counts, err
	}
	counts.Projects = len(projects)
	categories, err := s.categories.List(s.ctx, actorOwner)
	if err != nil {
		return counts, err
	}
	counts.Categories = len(categories)
	accounts, err := s.accounts.List(s.ctx, actorOwner)
	if err != nil {
		return counts, err
	}
	counts.PaymentAccounts = len(accounts)

	purchases, err := s.purchases.List(s.ctx, actorOwner, accounting.PurchaseFilter{Page: 1, PageSize: 100})
	if err != nil {
		return counts, err
	}
	counts.PurchaseOrders = purchases.Total
	for _, po := range purchases.Orders {
		counts.GoodsReceipts += len(po.Receipts)
	}
	expenses, err := s.expenses.List(s.ctx, actorOwner, accounting.ExpenseFilter{Page: 1, PageSize: 100})
	if err != nil {
		return counts, err
	}
	counts.Expenses = expenses.Total

	salesPage, err := s.sales.List(s.ctx, actorOwner, accounting.SalesFilter{Scope: "all", Page: 1, PageSize: 100})
	if err != nil {
		return counts, err
	}
	counts.SalesDocuments = salesPage.Total

	// Count distinct payments via ReadPaymentActivity across the full seed range.
	_, activity, err := s.store.ReadPaymentActivity(s.ctx, CompanyID, accounting.PaymentActivityFilter{
		PeriodStart: "2026-09-01",
		PeriodEnd:   "2026-11-30",
		TimeZone:    party.CompanyTimeZoneBangkok,
	})
	if err != nil {
		return counts, err
	}
	seenPayments := map[string]bool{}
	for _, row := range activity {
		if row.ReversedPaymentID == "" {
			seenPayments[row.PaymentID] = true
		}
	}
	counts.Payments = len(seenPayments)

	assets, err := s.attach.ListCompanyAssets(s.ctx, actorOwner)
	if err != nil {
		return counts, err
	}
	counts.Attachments = len(assets)
	for _, exp := range expenses.Expenses {
		expAtts, err := s.attach.ListExpense(s.ctx, actorOwner, exp.ID)
		if err != nil {
			return counts, err
		}
		counts.Attachments += len(expAtts)
	}
	for payID := range seenPayments {
		rec, err := s.store.Payment(s.ctx, CompanyID, payID)
		if err != nil {
			return counts, err
		}
		dir := rec.Direction
		if dir == "" {
			dir = payment.DirectionOutgoing
		}
		payAtts, err := s.attach.ListPayment(s.ctx, actorOwner, payID, dir)
		if err != nil {
			return counts, err
		}
		counts.Attachments += len(payAtts)
	}

	dash, err := accounting.NewDashboard(s.store, s.clock).Get(s.ctx, actorOwner, accounting.DashboardFilter{
		PeriodStart: "2026-11-01",
		PeriodEnd:   "2026-11-28",
		DateBasis:   "document_date",
		TimeZone:    party.CompanyTimeZoneBangkok,
	})
	if err != nil {
		return counts, err
	}
	if dash.Queues.RecentExports != nil {
		counts.ExportJobs = dash.Queues.RecentExports.TotalCount
	}
	return counts, nil
}

func hasMatchingAttachment(list []document.Attachment, filename, sha string) bool {
	for _, item := range list {
		if item.Filename == filename && item.SHA256 == sha {
			return true
		}
	}
	return false
}

func isDemoID(id string) bool {
	return strings.HasPrefix(id, demoPrefix)
}

func idKey(suffix string) string {
	return "demo-seed:" + SeedVersion + ":" + suffix
}

func dayUTC(year int, month time.Month, day, hour, minute int) time.Time {
	return time.Date(year, month, day, hour, minute, 0, 0, time.UTC)
}

func dateOnly(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func mustDecimal(raw string) money.Decimal {
	d, err := money.ParseDecimal(raw)
	if err != nil {
		panic(fmt.Sprintf("invalid decimal %q: %v", raw, err))
	}
	return d
}

func customerFrom(c party.Contact) sales.Customer {
	return sales.Customer{
		CustomerID: c.ID, LegalName: c.LegalName, TaxID: c.TaxID, Branch: c.Branch,
		Address: c.Address, Email: c.Email, Phone: c.Phone,
	}
}

func supplierFrom(c party.Contact) party.SupplierSnapshot {
	return party.SupplierSnapshot{
		SupplierID: c.ID, LegalName: c.LegalName, TaxID: c.TaxID, Branch: c.Branch, Address: c.Address,
	}
}

func saleLine(number int, description, quantity, unit string, unitPrice, discount money.Money, treatment tax.VATTreatment, vatRate string) sales.Line {
	return sales.Line{
		Number: number, Description: description, Quantity: mustDecimal(quantity), Unit: unit,
		UnitPrice: unitPrice, UnitPriceSet: true, Discount: discount,
		VATTreatment: treatment, VATRate: tax.MustRate(vatRate), VATRateSet: true,
	}
}

func poLine(number int, description string, category masterdata.Category, quantity, unit string, unitPrice money.Money, treatment tax.VATTreatment, vatRate string) purchase.Line {
	return purchase.Line{
		Number: number, Description: description, CategoryCode: category.Code, CategoryName: category.Name,
		Quantity: mustDecimal(quantity), Unit: unit, UnitPrice: unitPrice, UnitPriceSet: true,
		Discount: 0, VATTreatment: treatment, VATRate: tax.MustRate(vatRate), VATRateSet: true,
	}
}

func expLine(number int, description string, category masterdata.Category, quantity, unit string, unitPrice money.Money, treatment tax.VATTreatment, vatRate string) expense.Line {
	return expense.Line{
		Number: number, Description: description, CategoryCode: category.Code, CategoryName: category.Name,
		Quantity: mustDecimal(quantity), Unit: unit, UnitPrice: unitPrice, UnitPriceSet: true,
		Discount: 0, VATTreatment: treatment, VATRate: tax.MustRate(vatRate), VATRateSet: true,
	}
}
