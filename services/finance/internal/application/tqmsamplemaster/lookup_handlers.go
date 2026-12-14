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

// LookupService is the lookup use-case set.
type LookupService struct{ repo tqm.LookupRepository }

// NewLookupService creates a LookupService.
func NewLookupService(repo tqm.LookupRepository) *LookupService { return &LookupService{repo: repo} }

// ListResult is a page of items.
type ListResult[T any] struct {
	Items []T
	Total int64
}

// Create adds a lookup (never CURRENCY).
func (s *LookupService) Create(ctx context.Context, category, code, name string, sort int32, actor string) (*tqm.Lookup, error) {
	l, err := tqm.NewLookup(category, code, name, sort, actor)
	if err != nil {
		return nil, err
	}
	if err := s.repo.Create(ctx, l); err != nil {
		return nil, err
	}
	return l, nil
}

// Get returns one lookup.
func (s *LookupService) Get(ctx context.Context, id int64) (*tqm.Lookup, error) {
	return s.repo.GetByID(ctx, id)
}

// List returns a page of lookups.
func (s *LookupService) List(ctx context.Context, f tqm.ListFilter) (*ListResult[*tqm.Lookup], error) {
	f.Normalize()
	items, total, err := s.repo.List(ctx, f)
	return &ListResult[*tqm.Lookup]{Items: items, Total: total}, err
}

// Update changes name, sort order and/or active flag; nil means unchanged.
func (s *LookupService) Update(ctx context.Context, id int64, name *string, sort *int32, active *bool, actor string) (*tqm.Lookup, error) {
	l, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if l.Category == tqm.CategoryCurrency {
		return nil, tqm.ErrCurrencyReadOnly
	}
	if name != nil {
		if strings.TrimSpace(*name) == "" {
			return nil, tqm.ErrEmptyName
		}
		l.Name = strings.TrimSpace(*name)
	}
	if sort != nil {
		l.SortOrder = *sort
	}
	if active != nil {
		l.IsActive = *active
	}
	now := time.Now()
	l.UpdatedAt, l.UpdatedBy = &now, &actor
	if err := s.repo.Update(ctx, l); err != nil {
		return nil, err
	}
	return l, nil
}

var lookupColumns = []excel.Column{{Header: "Category", Width: 20}, {Header: "Code", Width: 20}, {Header: "Name", Width: 30},
	{Header: "Sort Order", Width: 10}, {Header: "Decimal Places", Width: 14}, {Header: "Active", Width: 8}, {Header: "Created At", Width: 20}}

// Export writes all matching lookups.
func (s *LookupService) Export(ctx context.Context, f tqm.ListFilter) (*ExportResult, error) {
	f.Page, f.PageSize = 0, 0
	items, _, err := s.repo.List(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("list lookups for export: %w", err)
	}
	rows := make([]excel.ExportRow, len(items))
	for i, l := range items {
		rows[i] = excel.ExportRow{string(l.Category), l.Code, l.Name, l.SortOrder, l.DecimalPlaces, yesNo(l.IsActive), l.CreatedAt.Format(timeLayout)}
	}
	data, err := excel.Export("Lookups", lookupColumns, rows)
	if err != nil {
		return nil, fmt.Errorf("generate excel: %w", err)
	}
	return &ExportResult{FileContent: data, FileName: "tqm_sample_lookups_export.xlsx"}, nil
}

// Template returns the import template.
func (s *LookupService) Template() (*ExportResult, error) {
	return templateOf("Lookups", lookupColumns[:4], excel.SampleRow{"POLYMER", "PET", "Polyester", "1"},
		"Columns: Category, Code, Name, Sort Order. CURRENCY rows cannot be imported here.")
}

// Import upserts lookups from a workbook (columns: category, code, name, sort order). Row errors never abort other rows.
func (s *LookupService) Import(ctx context.Context, cmd ImportCommand) (*ImportResult, error) {
	rows, err := excel.ParseFile(cmd.FileContent, cmd.FileName)
	if err != nil {
		return nil, err
	}
	res := &ImportResult{Errors: []excel.ImportError{}}
	for _, row := range rows {
		s.importRow(ctx, row, cmd, res)
	}
	return res, nil
}

func (s *LookupService) importRow(ctx context.Context, row excel.ParsedRow, cmd ImportCommand, res *ImportResult) {
	var sort int32
	if v := row.Cell(3); v != "" {
		if _, err := fmt.Sscanf(v, "%d", &sort); err != nil || sort < 0 {
			res.fail(row.RowNumber, "sort_order", "must be a non-negative integer")
			return
		}
	}
	if res.tooLong(row.RowNumber, fieldCategory, row.Cell(0), maxLookupCode) || res.tooLong(row.RowNumber, fieldCode, row.Cell(1), maxLookupCode) ||
		res.tooLong(row.RowNumber, fieldName, row.Cell(2), maxName) {
		return
	}
	l, err := tqm.NewLookup(strings.ToUpper(row.Cell(0)), row.Cell(1), row.Cell(2), sort, cmd.Actor)
	if err != nil {
		res.fail(row.RowNumber, fieldCategory, err.Error())
		return
	}
	existing, err := s.repo.GetByCode(ctx, l.Category, l.Code)
	if err != nil && !errors.Is(err, tqm.ErrLookupNotFound) {
		res.fail(row.RowNumber, fieldCode, err.Error())
		return
	}
	if !applyDuplicate(cmd.DuplicateAction, err == nil, row.RowNumber, l.Code, res) {
		return
	}
	if existing != nil { // the file has no Active column; keep the flag, and the sort order when its cell is blank
		l.IsActive = existing.IsActive
		if row.Cell(3) == "" {
			l.SortOrder = existing.SortOrder
		}
	}
	o, err := s.repo.UpsertByCode(ctx, *l)
	if err != nil {
		res.fail(row.RowNumber, fieldCode, err.Error())
		return
	}
	res.count(o)
}

// applyDuplicate records skip/error for an existing row and reports whether the row should still be written.
func applyDuplicate(action string, exists bool, rowNo int32, code string, res *ImportResult) bool {
	if !exists || action == DupUpdate {
		return true
	}
	if action == DupError {
		res.fail(rowNo, fieldCode, fmt.Sprintf("duplicate code %q already exists", code))
	} else {
		res.SkippedCount++
	}
	return false
}
