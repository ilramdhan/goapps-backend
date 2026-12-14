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

// ColorService is the color master use-case set.
type ColorService struct {
	repo  tqm.ColorRepository
	bases tqm.BaseColorRepository
}

// NewColorService creates a ColorService.
func NewColorService(repo tqm.ColorRepository, bases tqm.BaseColorRepository) *ColorService {
	return &ColorService{repo: repo, bases: bases}
}

// Create registers a color under a base color; the code is generated.
func (s *ColorService) Create(ctx context.Context, baseColorID int64, name, actor string) (*tqm.Color, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, tqm.ErrEmptyName
	}
	return s.repo.CreateNext(ctx, baseColorID, name, actor)
}

// Get returns one color.
func (s *ColorService) Get(ctx context.Context, id int64) (*tqm.Color, error) {
	return s.repo.GetByID(ctx, id)
}

// List returns a page of colors.
func (s *ColorService) List(ctx context.Context, f tqm.ListFilter) (*ListResult[*tqm.Color], error) {
	f.Normalize()
	items, total, err := s.repo.List(ctx, f)
	return &ListResult[*tqm.Color]{Items: items, Total: total}, err
}

// Update changes name and/or active flag; nil means unchanged.
func (s *ColorService) Update(ctx context.Context, id int64, name *string, active *bool, actor string) (*tqm.Color, error) {
	c, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := applyColorChanges(c, name, active, actor); err != nil {
		return nil, err
	}
	if err := s.repo.Update(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

func applyColorChanges(c *tqm.Color, name *string, active *bool, actor string) error {
	if name != nil {
		if strings.TrimSpace(*name) == "" {
			return tqm.ErrEmptyName
		}
		c.Name = strings.TrimSpace(*name)
	}
	if active != nil {
		c.IsActive = *active
	}
	now := time.Now()
	c.UpdatedAt, c.UpdatedBy = &now, &actor
	return nil
}

var colorColumns = []excel.Column{{Header: "Base Color Code", Width: 16}, {Header: "Color Code", Width: 16}, {Header: "Name", Width: 30},
	{Header: "Active", Width: 8}, {Header: "Created At", Width: 20}}

// Export writes all matching colors.
func (s *ColorService) Export(ctx context.Context, f tqm.ListFilter) (*ExportResult, error) {
	f.Page, f.PageSize = 0, 0
	items, _, err := s.repo.List(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("list colors for export: %w", err)
	}
	rows := make([]excel.ExportRow, len(items))
	for i, c := range items {
		rows[i] = excel.ExportRow{c.BaseColorCode, c.ColorCode, c.Name, yesNo(c.IsActive), c.CreatedAt.Format(timeLayout)}
	}
	data, err := excel.Export("Colors", colorColumns, rows)
	if err != nil {
		return nil, fmt.Errorf("generate excel: %w", err)
	}
	return &ExportResult{FileContent: data, FileName: "tqm_sample_colors_export.xlsx"}, nil
}

// Template returns the import template.
func (s *ColorService) Template() (*ExportResult, error) {
	return templateOf("Colors", colorColumns[:4], excel.SampleRow{"1", "", "Bright Red", "Yes"},
		"Columns: Base Color Code, Color Code (leave empty: generated), Name, Active (Yes/No, default Yes). A non-empty Color Code must already exist.")
}

// Import loads colors in ONE transaction. An empty color code creates the next
// code under its base color; an existing code follows duplicate_action; an
// unknown code is a row error. With duplicate_action=error any row error rolls
// the whole file back. Row errors never produce a 500.
func (s *ColorService) Import(ctx context.Context, cmd ImportCommand) (*ImportResult, error) {
	rows, err := excel.ParseFile(cmd.FileContent, cmd.FileName)
	if err != nil {
		return nil, err
	}
	res := &ImportResult{Errors: []excel.ImportError{}}
	bases := map[string]*tqm.BaseColor{}
	err = s.repo.InTx(ctx, func(tr tqm.ColorRepository) error {
		for _, row := range rows {
			s.importRow(ctx, tr, bases, row, cmd, res)
		}
		if cmd.DuplicateAction == DupError && res.FailedCount > 0 {
			return ErrImportRolledBack
		}
		return nil
	})
	if errors.Is(err, ErrImportRolledBack) {
		res.SuccessCount, res.SkippedCount, res.UpdatedCount = 0, 0, 0
		return res, nil
	}
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s *ColorService) resolveBase(ctx context.Context, cache map[string]*tqm.BaseColor, code string) (*tqm.BaseColor, error) {
	if b, ok := cache[code]; ok {
		return b, nil
	}
	b, err := s.bases.GetByCode(ctx, code)
	if err != nil {
		return nil, err
	}
	cache[code] = b
	return b, nil
}

func (s *ColorService) importRow(ctx context.Context, tr tqm.ColorRepository, cache map[string]*tqm.BaseColor, row excel.ParsedRow, cmd ImportCommand, res *ImportResult) {
	baseCode, colorCode, name := row.Cell(0), row.Cell(1), row.Cell(2)
	if name == "" {
		res.fail(row.RowNumber, fieldName, "name is required")
		return
	}
	if res.tooLong(row.RowNumber, fieldName, name, maxName) || res.tooLong(row.RowNumber, fieldColorCode, colorCode, maxColorCode) ||
		res.tooLong(row.RowNumber, fieldBaseColor, baseCode, maxBaseCode) {
		return
	}
	// One savepoint per row: an unforeseen DB error fails this row only, never the tx.
	var ok bool
	err := tr.InSavepoint(ctx, func() error {
		var rowErr error
		if colorCode != "" {
			ok, rowErr = s.importExisting(ctx, tr, row, colorCode, name, cmd, res)
		} else {
			ok, rowErr = s.importNew(ctx, tr, cache, baseCode, name, cmd)
		}
		return rowErr
	})
	switch {
	case err != nil:
		res.fail(row.RowNumber, fieldColorCode, err.Error())
	case ok && colorCode == "":
		res.SuccessCount++
	}
}

func (s *ColorService) importNew(ctx context.Context, tr tqm.ColorRepository, cache map[string]*tqm.BaseColor, baseCode, name string, cmd ImportCommand) (bool, error) {
	base, err := s.resolveBase(ctx, cache, baseCode)
	if err != nil {
		return false, fmt.Errorf("base color %q: %w", baseCode, err)
	}
	if _, err := tr.CreateNext(ctx, base.ID, name, cmd.Actor); err != nil {
		return false, err
	}
	return true, nil
}

// importExisting handles a row with a color_code. It records its own counts/row
// errors for the expected outcomes and returns an error only for unexpected failures.
func (s *ColorService) importExisting(ctx context.Context, tr tqm.ColorRepository, row excel.ParsedRow, colorCode, name string, cmd ImportCommand, res *ImportResult) (bool, error) {
	existing, err := tr.GetByCode(ctx, colorCode)
	if errors.Is(err, tqm.ErrColorNotFound) {
		res.fail(row.RowNumber, fieldColorCode, "color_code is generated; leave empty")
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !applyDuplicate(cmd.DuplicateAction, true, row.RowNumber, colorCode, res) {
		return false, nil
	}
	active := parseBool(row.Cell(3), existing.IsActive)
	if err := applyColorChanges(existing, &name, &active, cmd.Actor); err != nil {
		return false, err
	}
	if err := tr.Update(ctx, existing); err != nil {
		return false, err
	}
	res.UpdatedCount++
	return true, nil
}
