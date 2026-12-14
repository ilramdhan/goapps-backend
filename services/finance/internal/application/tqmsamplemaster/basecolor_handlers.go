package tqmsamplemaster

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mutugading/goapps-backend/services/shared/excel"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
)

// BaseColorService is the base color use-case set.
type BaseColorService struct{ repo tqm.BaseColorRepository }

// NewBaseColorService creates a BaseColorService.
func NewBaseColorService(repo tqm.BaseColorRepository) *BaseColorService {
	return &BaseColorService{repo: repo}
}

// Create adds a base color. The code is free text (K10) and immutable.
func (s *BaseColorService) Create(ctx context.Context, code, name, actor string) (*tqm.BaseColor, error) {
	code, name = strings.TrimSpace(code), strings.TrimSpace(name)
	if code == "" {
		return nil, tqm.ErrEmptyCode
	}
	if name == "" {
		return nil, tqm.ErrEmptyName
	}
	b := &tqm.BaseColor{Code: code, Name: name, IsActive: true, Audit: tqm.Audit{CreatedAt: time.Now(), CreatedBy: actor}}
	if err := s.repo.Create(ctx, b); err != nil {
		return nil, err
	}
	return b, nil
}

// Get returns one base color.
func (s *BaseColorService) Get(ctx context.Context, id int64) (*tqm.BaseColor, error) {
	return s.repo.GetByID(ctx, id)
}

// List returns a page of base colors.
func (s *BaseColorService) List(ctx context.Context, f tqm.ListFilter) (*ListResult[*tqm.BaseColor], error) {
	f.Normalize()
	items, total, err := s.repo.List(ctx, f)
	return &ListResult[*tqm.BaseColor]{Items: items, Total: total}, err
}

// Update changes name and/or active flag; nil means unchanged.
func (s *BaseColorService) Update(ctx context.Context, id int64, name *string, active *bool, actor string) (*tqm.BaseColor, error) {
	b, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if name != nil {
		if strings.TrimSpace(*name) == "" {
			return nil, tqm.ErrEmptyName
		}
		b.Name = strings.TrimSpace(*name)
	}
	if active != nil {
		b.IsActive = *active
	}
	now := time.Now()
	b.UpdatedAt, b.UpdatedBy = &now, &actor
	if err := s.repo.Update(ctx, b); err != nil {
		return nil, err
	}
	return b, nil
}

var baseColorColumns = []excel.Column{{Header: "Code", Width: 15}, {Header: "Name", Width: 30}, {Header: "Active", Width: 8}, {Header: "Created At", Width: 20}}

// Export writes all matching base colors.
func (s *BaseColorService) Export(ctx context.Context, f tqm.ListFilter) (*ExportResult, error) {
	f.Page, f.PageSize = 0, 0
	items, _, err := s.repo.List(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("list base colors for export: %w", err)
	}
	rows := make([]excel.ExportRow, len(items))
	for i, b := range items {
		rows[i] = excel.ExportRow{b.Code, b.Name, yesNo(b.IsActive), b.CreatedAt.Format(timeLayout)}
	}
	data, err := excel.Export("Base Colors", baseColorColumns, rows)
	if err != nil {
		return nil, fmt.Errorf("generate excel: %w", err)
	}
	return &ExportResult{FileContent: data, FileName: "tqm_sample_base_colors_export.xlsx"}, nil
}

// Template returns the import template.
func (s *BaseColorService) Template() (*ExportResult, error) {
	return templateOf("Base Colors", baseColorColumns[:3], excel.SampleRow{"1", "RED", "Yes"}, "Columns: Code, Name, Active (Yes/No, default Yes).")
}

// Import upserts base colors (columns: code, name, active).
func (s *BaseColorService) Import(ctx context.Context, cmd ImportCommand) (*ImportResult, error) {
	rows, err := excel.ParseFile(cmd.FileContent, cmd.FileName)
	if err != nil {
		return nil, err
	}
	res := &ImportResult{Errors: []excel.ImportError{}}
	for _, row := range rows {
		code, name := row.Cell(0), row.Cell(1)
		if code == "" || name == "" {
			res.fail(row.RowNumber, fieldCode, "code and name are required")
			continue
		}
		if res.tooLong(row.RowNumber, fieldCode, code, maxBaseCode) || res.tooLong(row.RowNumber, fieldName, name, maxName) {
			continue
		}
		existing, err := s.repo.GetByCode(ctx, code)
		if err != nil && !errors.Is(err, tqm.ErrBaseColorNotFound) {
			res.fail(row.RowNumber, fieldCode, err.Error())
			continue
		}
		if !applyDuplicate(cmd.DuplicateAction, err == nil, row.RowNumber, code, res) {
			continue
		}
		active := true // blank Active cell: new rows default active, existing rows keep their flag
		if existing != nil {
			active = existing.IsActive
		}
		o, err := s.repo.UpsertByCode(ctx, tqm.BaseColor{Code: code, Name: name, IsActive: parseBool(row.Cell(2), active), Audit: tqm.Audit{CreatedBy: cmd.Actor}})
		if err != nil {
			res.fail(row.RowNumber, fieldCode, err.Error())
			continue
		}
		res.count(o)
	}
	return res, nil
}
