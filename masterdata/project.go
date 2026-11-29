package masterdata

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agentaccount/party"
)

type Project struct {
	ID        string
	CompanyID string
	Name      string
	Code      string
	Active    bool
	CreatedAt time.Time
	UpdatedAt time.Time
	Version   uint64
}

func (p Project) Normalize() Project {
	p.ID = strings.TrimSpace(p.ID)
	p.CompanyID = strings.TrimSpace(p.CompanyID)
	p.Name = strings.TrimSpace(p.Name)
	p.Code = strings.TrimSpace(p.Code)
	return p
}

func (p Project) Validate() error {
	p = p.Normalize()
	if err := validateIdentity(p.ID, p.CompanyID, p.Version, p.CreatedAt, p.UpdatedAt); err != nil {
		return err
	}
	if p.Name == "" {
		return invalid("name", "name is required")
	}
	if p.Code == "" {
		return invalid("code", "code is required")
	}
	return nil
}

func NewProject(id string, actor party.Actor, input Project, now time.Time) (Project, error) {
	if !actor.CanPrepare() {
		return Project{}, party.ErrPermission
	}
	project := input.Normalize()
	project.ID = strings.TrimSpace(id)
	project.CompanyID = actor.CompanyID
	project.CreatedAt = now.UTC()
	project.UpdatedAt = project.CreatedAt
	project.Version = 1
	if err := project.Validate(); err != nil {
		return Project{}, err
	}
	return project, nil
}

type ProjectStore interface {
	ListProjects(ctx context.Context, companyID string) ([]Project, error)
	CreateProject(ctx context.Context, project Project, key CreateIdempotency) (Project, error)
}

type Projects struct {
	store ProjectStore
	clock Clock
	ids   IDGenerator
}

func NewProjects(store ProjectStore, clock Clock, ids IDGenerator) *Projects {
	return &Projects{store: store, clock: clock, ids: ids}
}

func (s *Projects) List(ctx context.Context, actor party.Actor) ([]Project, error) {
	if !actor.Authenticated() {
		return nil, party.ErrPermission
	}
	return s.store.ListProjects(ctx, actor.CompanyID)
}

func (s *Projects) Create(ctx context.Context, actor party.Actor, input Project, idempotencyKey string) (Project, error) {
	if !actor.CanPrepare() {
		return Project{}, party.ErrPermission
	}
	key := createIdempotency(actor.CompanyID, "project.create", input.Normalize(), idempotencyKey)
	id, err := s.ids.NewID()
	if err != nil {
		return Project{}, fmt.Errorf("generate project ID: %w", err)
	}
	project, err := NewProject(id, actor, input, s.clock.Now())
	if err != nil {
		return Project{}, err
	}
	return s.store.CreateProject(ctx, project, key)
}
