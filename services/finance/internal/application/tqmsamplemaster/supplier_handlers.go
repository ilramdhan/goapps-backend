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

// SupplierService is the supplier use-case set.
type SupplierService struct{ repo tqm.SupplierRepository }

// NewSupplierService creates a SupplierService.
func NewSupplierService(repo tqm.SupplierRepository) *SupplierService {
	return &SupplierService{repo: repo}
}

// Create adds a supplier; the code is upper-cased and immutable.
func (s *SupplierService) Create(ctx context.Context, code, name string, internal bool, actor string) (*tqm.Supplier, error) {
	code, name = strings.ToUpper(strings.TrimSpace(code)), strings.TrimSpace(name)
	if code == "" {
		return nil, tqm.ErrEmptyCode
	}
	if name == "" {
		return nil, tqm.ErrEmptyName
	}
	v := &tqm.Supplier{Code: code, Name: name, IsInternal: internal, IsActive: true, Audit: tqm.Audit{CreatedAt: time.Now(), CreatedBy: actor}}
	if err := s.repo.Create(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

// Get returns one supplier.
func (s *SupplierService) Get(ctx context.Context, id int64) (*tqm.Supplier, error) {
	return s.repo.GetByID(ctx, id)
}

// List returns a page of suppliers.
func (s *SupplierService) List(ctx context.Context, f tqm.ListFilter) (*ListResult[*tqm.Supplier], error) {
	f.Normalize()
	items, total, err := s.repo.List(ctx, f)
	return &ListResult[*tqm.Supplier]{Items: items, Total: total}, err
}

// Update changes name, internal and/or active flag; nil means unchanged.
func (s *SupplierService) Update(ctx context.Context, id int64, name *string, internal, active *bool, actor string) (*tqm.Supplier, error) {
	v, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if name != nil {
		if strings.TrimSpace(*name) == "" {
			return nil, tqm.ErrEmptyName
		}
		v.Name = strings.TrimSpace(*name)
	}
	if internal != nil {
		v.IsInternal = *internal
	}
	if active != nil {
		v.IsActive = *active
	}
	now := time.Now()
	v.UpdatedAt, v.UpdatedBy = &now, &actor
	if err := s.repo.Update(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

var supplierColumns = []excel.Column{{Header: "Code", Width: 15}, {Header: "Name", Width: 40}, {Header: "Internal", Width: 10},
	{Header: "Active", Width: 8}, {Header: "Created At", Width: 20}}

// Export writes all matching suppliers.
func (s *SupplierService) Export(ctx context.Context, f tqm.ListFilter) (*ExportResult, error) {
	f.Page, f.PageSize = 0, 0
	items, _, err := s.repo.List(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("list suppliers for export: %w", err)
	}
	rows := make([]excel.ExportRow, len(items))
	for i, v := range items {
		rows[i] = excel.ExportRow{v.Code, v.Name, yesNo(v.IsInternal), yesNo(v.IsActive), v.CreatedAt.Format(timeLayout)}
	}
	data, err := excel.Export("Suppliers", supplierColumns, rows)
	if err != nil {
		return nil, fmt.Errorf("generate excel: %w", err)
	}
	return &ExportResult{FileContent: data, FileName: "tqm_sample_suppliers_export.xlsx"}, nil
}

// Template returns the import template.
func (s *SupplierService) Template() (*ExportResult, error) {
	return templateOf("Suppliers", supplierColumns[:4], excel.SampleRow{"MGT", "MGT Masterbatch", "Yes", "Yes"},
		"Columns: Code, Name, Internal (Yes/No, default No), Active (Yes/No, default Yes).")
}

// Import upserts suppliers (columns: code, name, internal, active).
func (s *SupplierService) Import(ctx context.Context, cmd ImportCommand) (*ImportResult, error) {
	rows, err := excel.ParseFile(cmd.FileContent, cmd.FileName)
	if err != nil {
		return nil, err
	}
	res := &ImportResult{Errors: []excel.ImportError{}}
	for _, row := range rows {
		code, name := strings.ToUpper(row.Cell(0)), row.Cell(1)
		if code == "" || name == "" {
			res.fail(row.RowNumber, fieldCode, "code and name are required")
			continue
		}
		if res.tooLong(row.RowNumber, fieldCode, code, maxSupplierCde) || res.tooLong(row.RowNumber, fieldName, name, maxSupplierNm) {
			continue
		}
		existing, err := s.repo.GetByCode(ctx, code)
		if err != nil && !errors.Is(err, tqm.ErrSupplierNotFound) {
			res.fail(row.RowNumber, fieldCode, err.Error())
			continue
		}
		if !applyDuplicate(cmd.DuplicateAction, err == nil, row.RowNumber, code, res) {
			continue
		}
		internal, active := false, true // blank cells: new rows get defaults, existing rows keep their flags
		if existing != nil {
			internal, active = existing.IsInternal, existing.IsActive
		}
		o, err := s.repo.UpsertByCode(ctx, tqm.Supplier{Code: code, Name: name, IsInternal: parseBool(row.Cell(2), internal),
			IsActive: parseBool(row.Cell(3), active), Audit: tqm.Audit{CreatedBy: cmd.Actor}})
		if err != nil {
			res.fail(row.RowNumber, fieldCode, err.Error())
			continue
		}
		res.count(o)
	}
	return res, nil
}
