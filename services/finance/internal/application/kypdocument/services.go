// Package kypdocument holds the application services of KYP documents and their
// revisions (K004: list, get, create, get/save DRAFT revision; K005: release, new revision, duplicate, delete draft).
package kypdocument

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/customer"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

// CustomerReader is the part of customer.Repository the service needs (KD-08 snapshot).
type CustomerReader interface {
	GetByCode(ctx context.Context, code string) (*customer.Customer, error)
}

// ListResult is one page of KYPs plus the total match count.
type ListResult struct {
	Items []*kyp.Document
	Total int64
}

// Service is the KYP document use-case set.
type Service struct {
	repo      kyp.DocumentRepository
	customers CustomerReader
}

// NewService creates a Service.
func NewService(repo kyp.DocumentRepository, customers CustomerReader) *Service {
	return &Service{repo: repo, customers: customers}
}

// List returns a page of KYPs (PRD F2.5).
func (s *Service) List(ctx context.Context, f kyp.DocumentFilter) (*ListResult, error) {
	f.Normalize()
	items, total, err := s.repo.List(ctx, f)
	if err != nil {
		return nil, err
	}
	return &ListResult{Items: items, Total: total}, nil
}

// Get returns one KYP with its revision history, newest first.
func (s *Service) Get(ctx context.Context, kypID int64) (*kyp.Document, []kyp.RevisionSummary, error) {
	return s.repo.Get(ctx, kypID)
}

// Create adds a KYP with an empty DRAFT revision 0 and returns both.
func (s *Service) Create(ctx context.Context, name string, header kyp.Header, actor string) (*kyp.Document, *kyp.Revision, error) {
	n, c, err := kyp.NewDocument(name, header, actor)
	if err != nil {
		return nil, nil, err
	}
	if err := s.resolveCustomer(ctx, &c.Header); err != nil {
		return nil, nil, err
	}
	doc, err := s.repo.Create(ctx, n, c.Header, actor)
	if err != nil {
		return nil, nil, err
	}
	rev, err := s.repo.GetRevision(ctx, doc.ID, 0)
	if err != nil {
		return nil, nil, err
	}
	return doc, rev, nil
}

// GetRevision returns the full content of one revision.
func (s *Service) GetRevision(ctx context.Context, kypID int64, revNo int32) (*kyp.Revision, error) {
	return s.repo.GetRevision(ctx, kypID, revNo)
}

// SaveRevision validates the content (PRD F3.4) and replaces the whole content of
// the DRAFT revision in one transaction (KD-03). Returns the saved revision.
func (s *Service) SaveRevision(ctx context.Context, kypID int64, revNo int32, c kyp.Content, actor string) (*kyp.Revision, error) {
	if actor == "" {
		return nil, kyp.ErrEmptyActor
	}
	if err := c.Normalize(); err != nil {
		return nil, err
	}
	if err := s.resolveCustomer(ctx, &c.Header); err != nil {
		return nil, err
	}
	// The repository reads the revision back inside the save transaction, so the
	// response is exactly what was committed even under concurrent saves.
	return s.repo.SaveDraft(ctx, kypID, revNo, c, actor)
}

// Release releases the DRAFT revision (PRD F2.2): the previous RELEASED one becomes SUPERSEDED.
func (s *Service) Release(ctx context.Context, kypID int64, revNo int32, actor string) (*kyp.Revision, error) {
	if strings.TrimSpace(actor) == "" {
		return nil, kyp.ErrEmptyActor
	}
	return s.repo.Release(ctx, kypID, revNo, actor)
}

// CreateRevision copies the newest RELEASED revision into a new DRAFT (PRD F2.3).
func (s *Service) CreateRevision(ctx context.Context, kypID int64, actor string) (*kyp.Revision, error) {
	if strings.TrimSpace(actor) == "" {
		return nil, kyp.ErrEmptyActor
	}
	return s.repo.CreateRevision(ctx, kypID, actor)
}

// Duplicate copies a revision into a new KYP (PRD F2.4); srcRevNo nil = newest RELEASED, else newest.
// Returns the new KYP and its DRAFT rev 0.
func (s *Service) Duplicate(ctx context.Context, kypID int64, srcRevNo *int32, newName, note, actor string) (*kyp.Document, *kyp.Revision, error) {
	name, err := kyp.NormalizeKypName(newName)
	if err != nil {
		return nil, nil, err
	}
	n, err := kyp.NormalizeDuplicateNote(note)
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(actor) == "" {
		return nil, nil, kyp.ErrEmptyActor
	}
	doc, err := s.repo.Duplicate(ctx, kypID, srcRevNo, name, n, actor)
	if err != nil {
		return nil, nil, err
	}
	rev, err := s.repo.GetRevision(ctx, doc.ID, 0)
	if err != nil {
		return nil, nil, err
	}
	return doc, rev, nil
}

// DeleteDraft deletes a DRAFT revision; reports whether the KYP head went with it (sole revision).
func (s *Service) DeleteDraft(ctx context.Context, kypID int64, revNo int32, actor string) (bool, error) {
	if strings.TrimSpace(actor) == "" {
		return false, kyp.ErrEmptyActor
	}
	return s.repo.DeleteDraft(ctx, kypID, revNo, actor)
}

// resolveCustomer applies KD-08: a master code must exist and be active, and its
// name is snapshotted; without a code the typed name is kept as free text.
func (s *Service) resolveCustomer(ctx context.Context, h *kyp.Header) error {
	if h.CustomerCode == "" {
		return nil
	}
	if s.customers == nil {
		return fmt.Errorf("%w: customer master is not available", kyp.ErrUnknownMasterCode)
	}
	c, err := s.customers.GetByCode(ctx, h.CustomerCode)
	if errors.Is(err, customer.ErrNotFound) {
		return fmt.Errorf("%w: customer %q not found", kyp.ErrUnknownMasterCode, h.CustomerCode)
	}
	if err != nil {
		return fmt.Errorf("get customer: %w", err)
	}
	if !c.IsActive() {
		return fmt.Errorf("%w: customer %q is inactive", kyp.ErrUnknownMasterCode, h.CustomerCode)
	}
	h.CustomerCode, h.CustomerName = c.Code(), c.Name()
	return nil
}
