// Package kypmaster holds the application services of the KYP master data
// (process types, classifications, material types).
package kypmaster

import (
	"context"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

// ListResult is one page of items plus the total match count.
type ListResult[T any] struct {
	Items []T
	Total int64
}

// ProcessTypeService is the process type use-case set.
type ProcessTypeService struct{ repo kyp.ProcessTypeRepository }

// NewProcessTypeService creates a ProcessTypeService.
func NewProcessTypeService(repo kyp.ProcessTypeRepository) *ProcessTypeService {
	return &ProcessTypeService{repo: repo}
}

// Create adds a process type with its parameter template.
func (s *ProcessTypeService) Create(ctx context.Context, code, name string, sort int32, params []kyp.ParamTemplate, actor string) (*kyp.ProcessType, error) {
	p, err := kyp.NewProcessType(code, name, sort, params, actor)
	if err != nil {
		return nil, err
	}
	if err := s.repo.Create(ctx, p); err != nil {
		return nil, err
	}
	return p, nil
}

// Get returns one process type.
func (s *ProcessTypeService) Get(ctx context.Context, id int64) (*kyp.ProcessType, error) {
	return s.repo.GetByID(ctx, id)
}

// List returns a page of process types.
func (s *ProcessTypeService) List(ctx context.Context, f kyp.ListFilter) (*ListResult[*kyp.ProcessType], error) {
	f.Normalize()
	items, total, err := s.repo.List(ctx, f)
	if err != nil {
		return nil, err
	}
	return &ListResult[*kyp.ProcessType]{Items: items, Total: total}, nil
}

// Update changes the name, sort order, active flag and/or the whole template.
func (s *ProcessTypeService) Update(ctx context.Context, id int64, patch kyp.MasterPatch, replaceParams bool, params []kyp.ParamTemplate, actor string) (*kyp.ProcessType, error) {
	p, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := p.Update(patch, replaceParams, params, actor); err != nil {
		return nil, err
	}
	if err := s.repo.Update(ctx, p, replaceParams); err != nil {
		return nil, err
	}
	return p, nil
}

// Delete soft-deletes (is_active = false).
func (s *ProcessTypeService) Delete(ctx context.Context, id int64, actor string) error {
	off := false
	_, err := s.Update(ctx, id, kyp.MasterPatch{IsActive: &off}, false, nil, actor)
	return err
}

// ClassificationService is the classification use-case set.
type ClassificationService struct{ repo kyp.ClassificationRepository }

// NewClassificationService creates a ClassificationService.
func NewClassificationService(repo kyp.ClassificationRepository) *ClassificationService {
	return &ClassificationService{repo: repo}
}

// Create adds a classification.
func (s *ClassificationService) Create(ctx context.Context, code, name string, sort int32, actor string) (*kyp.Classification, error) {
	c, err := kyp.NewClassification(code, name, sort, actor)
	if err != nil {
		return nil, err
	}
	if err := s.repo.Create(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

// Get returns one classification.
func (s *ClassificationService) Get(ctx context.Context, id int64) (*kyp.Classification, error) {
	return s.repo.GetByID(ctx, id)
}

// List returns a page of classifications.
func (s *ClassificationService) List(ctx context.Context, f kyp.ListFilter) (*ListResult[*kyp.Classification], error) {
	f.Normalize()
	items, total, err := s.repo.List(ctx, f)
	if err != nil {
		return nil, err
	}
	return &ListResult[*kyp.Classification]{Items: items, Total: total}, nil
}

// Update changes the name, sort order and/or active flag.
func (s *ClassificationService) Update(ctx context.Context, id int64, patch kyp.MasterPatch, actor string) (*kyp.Classification, error) {
	c, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := c.Update(patch, actor); err != nil {
		return nil, err
	}
	if err := s.repo.Update(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

// Delete soft-deletes (is_active = false).
func (s *ClassificationService) Delete(ctx context.Context, id int64, actor string) error {
	off := false
	_, err := s.Update(ctx, id, kyp.MasterPatch{IsActive: &off}, actor)
	return err
}

// MaterialTypeService is the material type use-case set.
type MaterialTypeService struct{ repo kyp.MaterialTypeRepository }

// NewMaterialTypeService creates a MaterialTypeService.
func NewMaterialTypeService(repo kyp.MaterialTypeRepository) *MaterialTypeService {
	return &MaterialTypeService{repo: repo}
}

// Create adds a material type.
func (s *MaterialTypeService) Create(ctx context.Context, code, name string, sort int32, fields []string, actor string) (*kyp.MaterialType, error) {
	m, err := kyp.NewMaterialType(code, name, sort, fields, actor)
	if err != nil {
		return nil, err
	}
	if err := s.repo.Create(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

// Get returns one material type.
func (s *MaterialTypeService) Get(ctx context.Context, id int64) (*kyp.MaterialType, error) {
	return s.repo.GetByID(ctx, id)
}

// List returns a page of material types.
func (s *MaterialTypeService) List(ctx context.Context, f kyp.ListFilter) (*ListResult[*kyp.MaterialType], error) {
	f.Normalize()
	items, total, err := s.repo.List(ctx, f)
	if err != nil {
		return nil, err
	}
	return &ListResult[*kyp.MaterialType]{Items: items, Total: total}, nil
}

// Update changes the name, sort order, active flag and/or the relevant fields.
func (s *MaterialTypeService) Update(ctx context.Context, id int64, patch kyp.MasterPatch, replaceFields bool, fields []string, actor string) (*kyp.MaterialType, error) {
	m, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := m.Update(patch, replaceFields, fields, actor); err != nil {
		return nil, err
	}
	if err := s.repo.Update(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

// Delete soft-deletes (is_active = false).
func (s *MaterialTypeService) Delete(ctx context.Context, id int64, actor string) error {
	off := false
	_, err := s.Update(ctx, id, kyp.MasterPatch{IsActive: &off}, false, nil, actor)
	return err
}
