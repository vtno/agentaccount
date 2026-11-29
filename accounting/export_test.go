package accounting_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"agentaccount/accounting"
	"agentaccount/party"
)

type exportTestClock struct{ now time.Time }

func (c *exportTestClock) Now() time.Time { return c.now }

type exportTestReader struct {
	data     accounting.ExportData
	timeZone string
}

func (r exportTestReader) ExportTimeZone(_ context.Context, companyID string) (string, error) {
	if companyID != r.data.Metadata.CompanyID {
		return "", accounting.ErrNotFound
	}
	if r.timeZone != "" {
		return r.timeZone, nil
	}
	return "Asia/Bangkok", nil
}

func (r exportTestReader) ReadExport(_ context.Context, companyID string, filter accounting.ExportFilter) (accounting.ExportData, error) {
	if companyID != r.data.Metadata.CompanyID {
		return accounting.ExportData{}, accounting.ErrNotFound
	}
	r.data.Filter = filter
	return r.data, nil
}

type exportTestRenderer struct {
	content []byte
	err     error
	render  func(context.Context, accounting.ExportData) ([]byte, error)
}

func (r exportTestRenderer) Render(ctx context.Context, data accounting.ExportData) ([]byte, error) {
	if r.render != nil {
		return r.render(ctx, data)
	}
	if err := data.Validate(); err != nil {
		return nil, err
	}
	return r.content, r.err
}

type exportTestJobs struct {
	jobs         map[string]accounting.ExportJob
	keys         map[string]string
	events       []accounting.AuditEvent
	content      []byte
	startErr     error
	completeErr  error
	failErr      error
	createReplay *accounting.ExportJob
}

func newExportTestJobs() *exportTestJobs {
	return &exportTestJobs{jobs: map[string]accounting.ExportJob{}, keys: map[string]string{}}
}

func (s *exportTestJobs) FindExportJob(_ context.Context, companyID string, key accounting.Idempotency) (accounting.ExportJob, bool, error) {
	if key.Key == "" {
		return accounting.ExportJob{}, false, nil
	}
	fingerprint, ok := s.keys[companyID+"/"+key.Key]
	if !ok {
		return accounting.ExportJob{}, false, nil
	}
	if fingerprint != key.Fingerprint {
		return accounting.ExportJob{}, false, accounting.ErrIdempotencyConflict
	}
	for _, job := range s.jobs {
		if job.CompanyID == companyID {
			return job, true, nil
		}
	}
	return accounting.ExportJob{}, false, accounting.ErrNotFound
}
func (s *exportTestJobs) CreateExportJob(_ context.Context, job accounting.ExportJob, event accounting.AuditEvent, key accounting.Idempotency) (accounting.ExportJob, error) {
	if s.createReplay != nil {
		return *s.createReplay, nil
	}
	s.jobs[job.CompanyID+"/"+job.ID] = job
	s.events = append(s.events, event)
	if key.Key != "" {
		s.keys[job.CompanyID+"/"+key.Key] = key.Fingerprint
	}
	return job, nil
}
func (s *exportTestJobs) StartExportJob(_ context.Context, job accounting.ExportJob, event accounting.AuditEvent) error {
	if s.startErr != nil {
		return s.startErr
	}
	current := s.jobs[job.CompanyID+"/"+job.ID]
	if current.Status != accounting.ExportQueued {
		return accounting.ErrConflict
	}
	s.jobs[job.CompanyID+"/"+job.ID] = job
	s.events = append(s.events, event)
	return nil
}
func (s *exportTestJobs) CompleteExportJob(_ context.Context, job accounting.ExportJob, workbook []byte, event accounting.AuditEvent) error {
	if s.completeErr != nil {
		return s.completeErr
	}
	current := s.jobs[job.CompanyID+"/"+job.ID]
	if current.Status != accounting.ExportRunning {
		return accounting.ErrConflict
	}
	s.jobs[job.CompanyID+"/"+job.ID] = job
	s.content = append([]byte(nil), workbook...)
	s.events = append(s.events, event)
	return nil
}
func (s *exportTestJobs) FailExportJob(ctx context.Context, job accounting.ExportJob, event accounting.AuditEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.failErr != nil {
		return s.failErr
	}
	current := s.jobs[job.CompanyID+"/"+job.ID]
	if current.Status != accounting.ExportQueued && current.Status != accounting.ExportRunning {
		return accounting.ErrConflict
	}
	s.jobs[job.CompanyID+"/"+job.ID] = job
	s.events = append(s.events, event)
	return nil
}
func (s *exportTestJobs) ExportJob(_ context.Context, companyID, id string) (accounting.ExportJob, error) {
	job, ok := s.jobs[companyID+"/"+id]
	if !ok {
		return accounting.ExportJob{}, accounting.ErrNotFound
	}
	return job, nil
}
func (s *exportTestJobs) DownloadExportJob(_ context.Context, companyID, id string, event accounting.AuditEvent) (accounting.ExportJob, []byte, error) {
	job, err := s.ExportJob(context.Background(), companyID, id)
	if err != nil {
		return job, nil, err
	}
	job.DownloadedAt = event.OccurredAt
	s.jobs[companyID+"/"+id] = job
	s.events = append(s.events, event)
	return job, append([]byte(nil), s.content...), nil
}
func (s *exportTestJobs) ExportAuditEvents(_ context.Context, companyID, id string) ([]accounting.AuditEvent, error) {
	var result []accounting.AuditEvent
	for _, event := range s.events {
		if event.CompanyID == companyID && event.AggregateID == id {
			result = append(result, event)
		}
	}
	return result, nil
}

func validExportData() accounting.ExportData {
	filter := accounting.ExportFilter{PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30", DateBasis: "document_date", TimeZone: "Asia/Bangkok", SchemaVersion: "1.0", Granularity: "document_and_lines"}
	return accounting.ExportData{
		Filter:       filter,
		Metadata:     accounting.ExportMetadata{CompanyID: "company-a", CompanyLegalName: "Fictional Co.", CompanyTaxID: "0105551111111", SourceTimestamp: time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC), SourceRevision: "source-hash"},
		Expenses:     []accounting.ExportExpense{{DocumentID: "exp-1", DocumentNumber: "exp-1", DocumentDate: "2026-11-14", SupplierName: "บริษัท สมมุติ จำกัด", SupplierTaxID: "0105550000000", TaxableBaseSatang: 10000, VATSatang: 700, GrossSatang: 10700, OutstandingSatang: 10700, InternalNotes: "private"}},
		ExpenseLines: []accounting.ExportExpenseLine{{DocumentID: "exp-1", DocumentNumber: "exp-1", LineNumber: 1, Description: "Service", TaxableBaseSatang: 10000, VATSatang: 700, GrossSatang: 10700}},
		Summary: []accounting.ExportSummary{
			{Measure: "Issued sales", DateBasis: "document_date", Currency: "THB"}, {Measure: "Approved expenses", DateBasis: "document_date", Count: 1, AmountSatang: 10700, Currency: "THB"},
			{Measure: "Incoming cash", DateBasis: "payment_date", Currency: "THB"}, {Measure: "Outgoing cash", DateBasis: "payment_date", Currency: "THB"},
			{Measure: "Net cash movement", DateBasis: "payment_date", Currency: "THB"}, {Measure: "Confirmed withholding", DateBasis: "payment_date", Currency: "THB"},
			{Measure: "Outstanding receivable", DateBasis: "document_date", Currency: "THB"}, {Measure: "Outstanding payable", DateBasis: "document_date", Count: 1, AmountSatang: 10700, Currency: "THB"},
		},
	}
}

func TestAccountingExportLifecycleAndAudit(t *testing.T) {
	clock := &exportTestClock{now: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)}
	jobs := newExportTestJobs()
	service := accounting.NewAccountingExports(exportTestReader{data: validExportData()}, exportTestRenderer{content: []byte("xlsx-content")}, jobs, clock, &sequenceIDs{})
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner, AgentID: "agent-export"}
	filter := validExportData().Filter
	job, err := service.Create(context.Background(), owner, filter, "same-export")
	if err != nil || job.Status != accounting.ExportSucceeded {
		t.Fatalf("create = %+v, %v", job, err)
	}
	checksum := fmt.Sprintf("%x", sha256.Sum256([]byte("xlsx-content")))
	if job.ChecksumSHA256 != checksum || job.RowCounts["ExpenseReport"] != 1 || job.RowCounts["Manifest"] != 20 {
		t.Fatalf("job metadata = %+v", job)
	}
	replay, err := service.Create(context.Background(), owner, filter, "same-export")
	if err != nil || replay.ID != job.ID || len(jobs.events) != 3 {
		t.Fatalf("idempotent replay = %+v, events %d, %v", replay, len(jobs.events), err)
	}
	changed := filter
	changed.PeriodStart = "2026-11-02"
	if _, err := service.Create(context.Background(), owner, changed, "same-export"); !errors.Is(err, accounting.ErrIdempotencyConflict) {
		t.Fatalf("changed replay = %v", err)
	}
	_, content, err := service.Download(context.Background(), owner, job.ID)
	if err != nil || string(content) != "xlsx-content" {
		t.Fatalf("download = %q, %v", content, err)
	}
	events, err := service.Audit(context.Background(), owner, job.ID)
	if err != nil || len(events) != 4 || events[3].Action != "export.downloaded" || events[3].AgentID != "agent-export" {
		t.Fatalf("audit = %+v, %v", events, err)
	}
	clock.now = job.ExpiresAt
	if _, _, err := service.Download(context.Background(), owner, job.ID); !errors.Is(err, accounting.ErrExportExpired) {
		t.Fatalf("expired download = %v", err)
	}
	if len(jobs.events) != 4 {
		t.Fatal("expired download wrote an audit event")
	}
}

func TestAccountingExportCreateReturnsConcurrentIdempotentReplay(t *testing.T) {
	now := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)
	existing := accounting.ExportJob{
		ID: "existing-export", CompanyID: "company-a", Status: accounting.ExportSucceeded,
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour),
	}
	jobs := newExportTestJobs()
	jobs.createReplay = &existing
	service := accounting.NewAccountingExports(exportTestReader{data: validExportData()}, exportTestRenderer{content: []byte("unused")}, jobs, &exportTestClock{now: now}, &sequenceIDs{})
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	job, err := service.Create(context.Background(), owner, validExportData().Filter, "concurrent-export")
	if err != nil || job.ID != existing.ID || job.Status != accounting.ExportSucceeded || job.Expired {
		t.Fatalf("concurrent replay = %+v, %v", job, err)
	}
	if len(jobs.events) != 0 {
		t.Fatalf("concurrent replay generated events: %+v", jobs.events)
	}
}

func TestAccountingExportQueuedReplayResumesExactlyOnce(t *testing.T) {
	clock := &exportTestClock{now: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)}
	jobs := newExportTestJobs()
	jobs.startErr = errors.New("start unavailable")
	renders := 0
	renderer := exportTestRenderer{render: func(_ context.Context, data accounting.ExportData) ([]byte, error) {
		renders++
		return []byte("recovered-xlsx"), data.Validate()
	}}
	service := accounting.NewAccountingExports(exportTestReader{data: validExportData()}, renderer, jobs, clock, &sequenceIDs{})
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	filter := validExportData().Filter
	queued, err := service.Create(context.Background(), owner, filter, "queued-recovery")
	if err == nil || queued.Status != accounting.ExportQueued || len(jobs.events) != 1 {
		t.Fatalf("initial queued job = %+v, events %+v, %v", queued, jobs.events, err)
	}
	jobs.startErr = nil
	recovered, err := service.Create(context.Background(), owner, filter, "queued-recovery")
	if err != nil || recovered.ID != queued.ID || recovered.Status != accounting.ExportSucceeded {
		t.Fatalf("recovered queued job = %+v, %v", recovered, err)
	}
	if renders != 1 || string(jobs.content) != "recovered-xlsx" || len(jobs.events) != 3 {
		t.Fatalf("recovery side effects = renders %d, content %q, events %+v", renders, jobs.content, jobs.events)
	}
	for i, action := range []string{"export.create", "export.generate_started", "export.generated"} {
		if jobs.events[i].Action != action {
			t.Fatalf("recovery event %d = %q", i, jobs.events[i].Action)
		}
	}
	if _, err := service.Create(context.Background(), owner, filter, "queued-recovery"); err != nil || renders != 1 || len(jobs.events) != 3 {
		t.Fatalf("successful replay repeated side effects: renders %d, events %+v, %v", renders, jobs.events, err)
	}
}

func TestAccountingExportConcurrentReplayReturnsRunningWithoutRerendering(t *testing.T) {
	clock := &exportTestClock{now: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)}
	jobs := newExportTestJobs()
	renderStarted := make(chan struct{})
	releaseRenderer := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseRenderer) }) }
	t.Cleanup(release)
	renders := 0
	renderer := exportTestRenderer{render: func(_ context.Context, data accounting.ExportData) ([]byte, error) {
		renders++
		close(renderStarted)
		<-releaseRenderer
		return []byte("single-workbook"), data.Validate()
	}}
	service := accounting.NewAccountingExports(exportTestReader{data: validExportData()}, renderer, jobs, clock, &sequenceIDs{})
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	filter := validExportData().Filter
	type createResult struct {
		job accounting.ExportJob
		err error
	}
	firstResult := make(chan createResult, 1)
	go func() {
		job, err := service.Create(context.Background(), owner, filter, "active-export")
		firstResult <- createResult{job: job, err: err}
	}()
	<-renderStarted

	duplicate, err := service.Create(context.Background(), owner, filter, "active-export")
	if err != nil || duplicate.ID == "" || duplicate.Status != accounting.ExportRunning {
		t.Fatalf("active duplicate = %+v, %v", duplicate, err)
	}
	stored, err := jobs.ExportJob(context.Background(), owner.CompanyID, duplicate.ID)
	if err != nil || stored.Status != accounting.ExportRunning || renders != 1 || len(jobs.events) != 2 || len(jobs.content) != 0 {
		t.Fatalf("active duplicate side effects = stored %+v, renders %d, events %+v, content %q, %v", stored, renders, jobs.events, jobs.content, err)
	}

	release()
	first := <-firstResult
	if first.err != nil || first.job.ID != duplicate.ID || first.job.Status != accounting.ExportSucceeded {
		t.Fatalf("original generation = %+v, %v", first.job, first.err)
	}
	stored, err = jobs.ExportJob(context.Background(), owner.CompanyID, first.job.ID)
	if err != nil || stored.Status != accounting.ExportSucceeded || string(jobs.content) != "single-workbook" || renders != 1 {
		t.Fatalf("completed generation = stored %+v, renders %d, content %q, %v", stored, renders, jobs.content, err)
	}
	if len(jobs.events) != 3 {
		t.Fatalf("completed audit = %+v", jobs.events)
	}
	for index, action := range []string{"export.create", "export.generate_started", "export.generated"} {
		if jobs.events[index].Action != action {
			t.Fatalf("audit %d = %q, want %q", index, jobs.events[index].Action, action)
		}
	}
	replayed, err := service.Create(context.Background(), owner, filter, "active-export")
	if err != nil || replayed.Status != accounting.ExportSucceeded || replayed.ID != first.job.ID || renders != 1 || len(jobs.events) != 3 {
		t.Fatalf("completed replay = %+v, renders %d, events %+v, %v", replayed, renders, jobs.events, err)
	}
}

func TestAccountingExportAbandonedRunningReplayTerminallyFailsWithoutRerendering(t *testing.T) {
	clock := &exportTestClock{now: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)}
	jobs := newExportTestJobs()
	jobs.failErr = errors.New("failure persistence unavailable")
	renders := 0
	renderer := exportTestRenderer{render: func(_ context.Context, data accounting.ExportData) ([]byte, error) {
		renders++
		return nil, errors.New("interrupted")
	}}
	service := accounting.NewAccountingExports(exportTestReader{data: validExportData()}, renderer, jobs, clock, &sequenceIDs{})
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	filter := validExportData().Filter
	running, err := service.Create(context.Background(), owner, filter, "running-recovery")
	if err == nil || running.Status != accounting.ExportFailed || len(jobs.events) != 2 {
		t.Fatalf("unpersisted failure = %+v, events %+v, %v", running, jobs.events, err)
	}
	stored, err := jobs.ExportJob(context.Background(), owner.CompanyID, running.ID)
	if err != nil || stored.Status != accounting.ExportRunning {
		t.Fatalf("stored interrupted job = %+v, %v", stored, err)
	}
	jobs.failErr = nil
	renderer.render = func(_ context.Context, _ accounting.ExportData) ([]byte, error) {
		renders++
		return []byte("must-not-render"), nil
	}
	service = accounting.NewAccountingExports(exportTestReader{data: validExportData()}, renderer, jobs, clock, &sequenceIDs{})
	recovered, err := service.Create(context.Background(), owner, filter, "running-recovery")
	if err != nil || recovered.ID != running.ID || recovered.Status != accounting.ExportFailed {
		t.Fatalf("recovered running job = %+v, %v", recovered, err)
	}
	if renders != 1 || len(jobs.content) != 0 || len(jobs.events) != 3 || jobs.events[2].Action != "export.failed" {
		t.Fatalf("running recovery side effects = renders %d, content %q, events %+v", renders, jobs.content, jobs.events)
	}
	if _, err := service.Create(context.Background(), owner, filter, "running-recovery"); err != nil || len(jobs.events) != 3 {
		t.Fatalf("terminal replay wrote events: %+v, %v", jobs.events, err)
	}
}

func TestAccountingExportCancellationPersistsFailureWithoutCancelledContext(t *testing.T) {
	clock := &exportTestClock{now: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)}
	jobs := newExportTestJobs()
	ctx, cancel := context.WithCancel(context.Background())
	renderer := exportTestRenderer{render: func(ctx context.Context, _ accounting.ExportData) ([]byte, error) {
		cancel()
		return nil, ctx.Err()
	}}
	service := accounting.NewAccountingExports(exportTestReader{data: validExportData()}, renderer, jobs, clock, &sequenceIDs{})
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	job, err := service.Create(ctx, owner, validExportData().Filter, "cancelled-export")
	if !errors.Is(err, context.Canceled) || job.Status != accounting.ExportFailed {
		t.Fatalf("cancelled create = %+v, %v", job, err)
	}
	stored, getErr := jobs.ExportJob(context.Background(), owner.CompanyID, job.ID)
	if getErr != nil || stored.Status != accounting.ExportFailed || len(jobs.events) != 3 || jobs.events[2].Action != "export.failed" {
		t.Fatalf("persisted cancellation = %+v, events %+v, %v", stored, jobs.events, getErr)
	}
}

func TestAccountingExportAuthorizationNotesAndFailure(t *testing.T) {
	clock := &exportTestClock{now: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)}
	jobs := newExportTestJobs()
	service := accounting.NewAccountingExports(exportTestReader{data: validExportData()}, exportTestRenderer{err: errors.New("renderer failed")}, jobs, clock, &sequenceIDs{})
	preparer := party.Actor{UserID: "preparer", CompanyID: "company-a", Role: party.RolePreparer}
	if _, err := service.Preview(context.Background(), preparer, accounting.ExportFilter{}); !errors.Is(err, accounting.ErrExportPermission) {
		t.Fatalf("preparer preview = %v", err)
	}
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	if _, err := service.Preview(context.Background(), owner, accounting.ExportFilter{IncludeInternalNotes: true}); !errors.Is(err, accounting.ErrExportInvalid) {
		t.Fatalf("unconfirmed notes = %v", err)
	}
	job, err := service.Create(context.Background(), owner, validExportData().Filter, "failure")
	if err == nil || job.Status != accounting.ExportFailed {
		t.Fatalf("failed create = %+v, %v", job, err)
	}
	stored, getErr := jobs.ExportJob(context.Background(), owner.CompanyID, job.ID)
	if getErr != nil || stored.Status != accounting.ExportFailed || len(jobs.events) != 3 || jobs.events[2].Action != "export.failed" {
		t.Fatalf("stored failure = %+v, events %+v, %v", stored, jobs.events, getErr)
	}
	if _, _, err := service.Download(context.Background(), owner, job.ID); !errors.Is(err, accounting.ErrExportNotReady) {
		t.Fatalf("failed download = %v", err)
	}
}

func TestExportDataRejectsLineMismatch(t *testing.T) {
	data := validExportData()
	data.ExpenseLines[0].GrossSatang++
	if err := data.Validate(); !errors.Is(err, accounting.ErrExportInvalid) {
		t.Fatalf("mismatch validation = %v", err)
	}
}

func TestExportDataRejectsSummaryMismatch(t *testing.T) {
	for name, mutate := range map[string]func(*accounting.ExportData){
		"amount": func(data *accounting.ExportData) { data.Summary[1].AmountSatang++ },
		"count":  func(data *accounting.ExportData) { data.Summary[1].Count++ },
		"basis":  func(data *accounting.ExportData) { data.Summary[2].DateBasis = "document_date" },
		"extra":  func(data *accounting.ExportData) { data.Summary = append(data.Summary, accounting.ExportSummary{}) },
	} {
		t.Run(name, func(t *testing.T) {
			data := validExportData()
			mutate(&data)
			if err := data.Validate(); !errors.Is(err, accounting.ErrExportInvalid) {
				t.Fatalf("summary validation = %v", err)
			}
		})
	}
	data := validExportData()
	data.Payments = []accounting.ExportPayment{{PaymentID: "bad", Direction: "sideways"}}
	if err := data.Validate(); !errors.Is(err, accounting.ErrExportInvalid) {
		t.Fatalf("payment direction validation = %v", err)
	}
}

func TestAccountingExportFailureDoesNotReturnUnavailableWorkbookState(t *testing.T) {
	clock := &exportTestClock{now: time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)}
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	jobs := newExportTestJobs()
	jobs.startErr = errors.New("start unavailable")
	service := accounting.NewAccountingExports(exportTestReader{data: validExportData()}, exportTestRenderer{content: []byte("xlsx")}, jobs, clock, &sequenceIDs{})
	job, err := service.Create(context.Background(), owner, validExportData().Filter, "start-failure")
	if err == nil || job.Status != accounting.ExportQueued || job.ContentURL != "" {
		t.Fatalf("start failure = %+v, %v", job, err)
	}

	jobs = newExportTestJobs()
	jobs.completeErr = errors.New("completion unavailable")
	service = accounting.NewAccountingExports(exportTestReader{data: validExportData()}, exportTestRenderer{content: []byte("xlsx")}, jobs, clock, &sequenceIDs{})
	job, err = service.Create(context.Background(), owner, validExportData().Filter, "completion-failure")
	if err == nil || job.Status != accounting.ExportFailed || job.ContentURL != "" || job.ChecksumSHA256 != "" || len(job.RowCounts) != 0 || job.GeneratedAt.IsZero() == false {
		t.Fatalf("completion failure = %+v, %v", job, err)
	}
	stored, getErr := jobs.ExportJob(context.Background(), owner.CompanyID, job.ID)
	if getErr != nil || stored.Status != accounting.ExportFailed {
		t.Fatalf("stored completion failure = %+v, %v", stored, getErr)
	}
}

func TestExportDefaultPeriodUsesCompanyOrSelectedTimeZone(t *testing.T) {
	clock := &exportTestClock{now: time.Date(2026, 12, 1, 0, 30, 0, 0, time.UTC)}
	service := accounting.NewAccountingExports(exportTestReader{data: validExportData(), timeZone: "America/New_York"}, exportTestRenderer{}, newExportTestJobs(), clock, &sequenceIDs{})
	owner := party.Actor{UserID: "owner", CompanyID: "company-a", Role: party.RoleOwner}
	filter, err := service.DefaultFilter(context.Background(), owner)
	if err != nil || filter.TimeZone != "America/New_York" || filter.PeriodStart != "2026-11-01" || filter.PeriodEnd != "2026-11-30" {
		t.Fatalf("company-zone default = %+v, %v", filter, err)
	}
	preview, err := service.Preview(context.Background(), owner, accounting.ExportFilter{TimeZone: "Asia/Bangkok"})
	if err != nil || preview.Filter.PeriodStart != "2026-12-01" || preview.Filter.PeriodEnd != "2026-12-01" {
		t.Fatalf("selected-zone default = %+v, %v", preview.Filter, err)
	}
}

func TestExportManifestCountMatchesEntries(t *testing.T) {
	data := validExportData()
	entries := data.ManifestEntries()
	if got := data.RowCounts()["Manifest"]; got != len(entries) || entries[len(entries)-1].Key != "Row count: Manifest" || entries[len(entries)-1].Value != fmt.Sprint(len(entries)) {
		t.Fatalf("manifest count = %d, entries = %+v", got, entries)
	}
}
