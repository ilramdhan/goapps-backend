// Package rmgroup — V2 Excel export handler. Produces a 2-sheet workbook
// (Groups + Items) using the V2 schema:
//
//   - Decimal-stored percent fields (cost_percentage, anti-dumping) are
//     converted to whole-percent on export so the round-trip with the form UI
//     is consistent.
//   - V2 selection flags are emitted as string codes (AUTO / SL / FP / etc.)
//     instead of legacy integer enums.
//   - Three export modes share one entry point: All (no filter), Filtered
//     (active_filter and/or search), Selected (explicit group_head_ids).
package rmgroup

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/xuri/excelize/v2"
)

// ExportQuery selects which groups to export. All filters are optional;
// when GroupHeadIDs is non-empty it overrides IsActive/Search. Period is
// YYYYMM; empty = latest calculated period. With no calculated period (or
// none for the requested one) groups and items are still exported, value cells blank.
type ExportQuery struct {
	IsActive     *bool
	Search       string
	GroupHeadIDs []uuid.UUID
	Period       string
}

// ExportResult is the export bytes + filename.
type ExportResult struct {
	FileContent []byte
	FileName    string
}

// ExportHandler produces the Finance-format single-sheet Excel.
type ExportHandler struct {
	reader ExportReader
}

// NewExportHandler builds an ExportHandler.
func NewExportHandler(reader ExportReader) *ExportHandler {
	return &ExportHandler{reader: reader}
}

// Sheet names + column orderings shared with import + template handlers.
const (
	sheetGroups = "Groups"
	sheetItems  = "Items"
	sheetNotes  = "Notes"
)

// groupsHeaders defines the V2 Groups sheet column order.
var groupsHeaders = []string{
	"group_code", "group_name", "description", "colourant", "ci_name",
	"duty_pct", "transport_rate",
	"mkt_freight", "mkt_anti_pct", "mkt_default_value",
	"valuation_flag", "marketing_flag", "is_active",
}

// itemsHeaders defines the V2 Items sheet column order.
var itemsHeaders = []string{
	"group_code", "item_code", "item_name", "item_type_code",
	"grade_code", "item_grade", "uom_code", "sort_order",
	"val_freight", "val_anti_pct", "val_duty_pct", "val_transport", "val_default_value",
	"is_active",
}

// Handle executes the export: one bulk read, one flat sheet.
func (h *ExportHandler) Handle(ctx context.Context, q ExportQuery) (result *ExportResult, err error) {
	period := q.Period
	if period == "" {
		if period, err = h.reader.LatestExportPeriod(ctx); err != nil {
			return nil, err
		}
	}
	rows, err := h.reader.ListExportRows(ctx, ExportFilter{
		Period: period, IsActive: q.IsActive, Search: q.Search, GroupHeadIDs: q.GroupHeadIDs,
	})
	if err != nil {
		return nil, err
	}

	f := excelize.NewFile()
	defer func() {
		if cerr := f.Close(); cerr != nil {
			log.Warn().Err(cerr).Msg("close excel")
			if err == nil {
				err = fmt.Errorf("close file: %w", cerr)
			}
		}
	}()
	if err := buildFinanceSheet(f, rows); err != nil {
		return nil, err
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, fmt.Errorf("write buffer: %w", err)
	}
	name := "rm_groups.xlsx"
	if period != "" {
		name = "rm_groups_" + period + ".xlsx"
	}
	return &ExportResult{FileContent: buf.Bytes(), FileName: name}, nil
}

// buildNotesSheet emits a small reference page documenting the conventions
// the import handler enforces.
func buildNotesSheet(f *excelize.File) error {
	if _, err := f.NewSheet(sheetNotes); err != nil {
		return err
	}
	notes := [][2]string{
		{"A1", "RM Group Export / Import — Notes"},
		{"A3", "• duty_pct, mkt_anti_pct, val_anti_pct, val_duty_pct are WHOLE PERCENT (4 means 4%)."},
		{"A4", "• Other rate fields (freight, transport, default_value) are absolute decimal numbers."},
		{"A5", "• valuation_flag accepts: AUTO, CR, SR, PR, CL, SL, FL"},
		{"A6", "• marketing_flag accepts: AUTO, SP, PP, FP"},
		{"A7", "• is_active accepts: TRUE / FALSE (case-insensitive)."},
		{"A8", "• On import, group_code in the Items sheet must already exist in the Groups sheet OR in the database."},
		{"A9", "• Items already active in another group are reported as errors; same group/item is silently skipped."},
		{"A10", "• Empty cells = leave existing value unchanged when updating, or use defaults when creating."},
		{"A12", "Items sheet — item & grade resolution:"},
		{"A13", "• item_code is required; grade_code is required when an item has multiple variants in the sync feed."},
		{"A14", "  Backend will reject the row with the list of valid grade_code choices."},
		{"A15", "• When the item has a single variant, grade_code may be omitted — backend autofills from the sync feed."},
		{"A16", "• item_name, item_grade (grade name), and uom_code auto-fill from the sync feed when grade_code matches."},
		{"A17", "• item_type_code is a snapshot field — not used by the calculation engine, safe to leave empty."},
	}
	for _, kv := range notes {
		if err := f.SetCellValue(sheetNotes, kv[0], kv[1]); err != nil {
			return err
		}
	}
	return nil
}

func writeHeaderRow(f *excelize.File, sheet string, headers []string) error {
	for col, h := range headers {
		cell, err := excelize.CoordinatesToCellName(col+1, 1)
		if err != nil {
			return fmt.Errorf("cell name: %w", err)
		}
		if err := f.SetCellValue(sheet, cell, h); err != nil {
			return fmt.Errorf("set header: %w", err)
		}
	}
	style, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"4472C4"}, Pattern: 1},
	})
	if err == nil {
		lastCol, colErr := excelize.CoordinatesToCellName(len(headers), 1)
		if colErr == nil {
			_ = f.SetCellStyle(sheet, "A1", lastCol, style) //nolint:errcheck // best-effort styling
		}
	}
	return nil
}

func writeRow(f *excelize.File, sheet string, row int, values []any) error {
	for col, v := range values {
		cell, err := excelize.CoordinatesToCellName(col+1, row)
		if err != nil {
			return err
		}
		if err := f.SetCellValue(sheet, cell, v); err != nil {
			return err
		}
	}
	return nil
}
