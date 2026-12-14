// Package tqmsamplemaster holds the application services for TQM sample master data.
package tqmsamplemaster

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mutugading/goapps-backend/services/shared/excel"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
)

// Duplicate actions for imports.
const (
	DupSkip   = "skip"
	DupUpdate = "update"
	DupError  = "error"
)

// Import column names used in error reports (goconst).
const (
	fieldCode      = "code"
	fieldName      = "name"
	fieldColorCode = "color_code"
	fieldBaseColor = "base_color_code"
	fieldCategory  = "category"
	timeLayout     = "2006-01-02 15:04:05"
)

// ErrImportRolledBack is returned (inside ImportResult.Errors context) when duplicate_action=error aborts the file.
var ErrImportRolledBack = errors.New("import rolled back: duplicate_action=error and at least one row failed")

// ImportCommand is the shared import input.
type ImportCommand struct {
	FileContent     []byte
	FileName        string
	DuplicateAction string
	Actor           string
}

// ImportResult is the shared import outcome.
type ImportResult struct {
	SuccessCount int32
	SkippedCount int32
	UpdatedCount int32
	FailedCount  int32
	Errors       []excel.ImportError
}

// ExportResult is a generated workbook.
type ExportResult struct {
	FileContent []byte
	FileName    string
}

func (r *ImportResult) fail(row int32, field, msg string) {
	r.FailedCount++
	r.Errors = append(r.Errors, excel.ImportError{RowNumber: row, Field: field, Message: msg})
}

// count records an upsert/create outcome.
func (r *ImportResult) count(o tqm.UpsertOutcome) {
	switch o {
	case tqm.OutcomeInserted:
		r.SuccessCount++
	case tqm.OutcomeUpdated:
		r.UpdatedCount++
	default:
		r.SkippedCount++
	}
}

// Column limits mirror the VARCHAR sizes of migration 20261212031116. The proto max_len
// only guards the Create RPCs, so imports must check them before touching SQL.
const (
	maxLookupCode  = 30
	maxBaseCode    = 20
	maxColorCode   = 30
	maxSupplierCde = 30
	maxName        = 100
	maxSupplierNm  = 200
)

// tooLong reports a row error when v exceeds max characters (VARCHAR counts runes).
func (r *ImportResult) tooLong(row int32, field, v string, limit int) bool {
	if utf8.RuneCountInString(v) <= limit {
		return false
	}
	r.fail(row, field, fmt.Sprintf("%s must be at most %d characters", field, limit))
	return true
}

func parseBool(s string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		return def
	case "true", "yes", "y", "1", "active":
		return true
	default:
		return false
	}
}

func templateOf(sheet string, cols []excel.Column, sample excel.SampleRow, note string) (*ExportResult, error) {
	data, err := excel.Template(sheet, cols, []excel.SampleRow{sample}, []excel.Instruction{{Cell: "A1", Text: note}})
	if err != nil {
		return nil, fmt.Errorf("generate template: %w", err)
	}
	return &ExportResult{FileContent: data, FileName: strings.ToLower(strings.ReplaceAll(sheet, " ", "_")) + "_template.xlsx"}, nil
}

func yesNo(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}
