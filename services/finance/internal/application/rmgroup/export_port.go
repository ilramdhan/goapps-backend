package rmgroup

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// ExportFilter narrows the Finance-format export. Period must be YYYYMM
// (the handler resolves an empty period before calling the reader).
type ExportFilter struct {
	Period       string
	IsActive     *bool
	Search       string
	GroupHeadIDs []uuid.UUID
}

// ExportRow is one flat export row: head + period group cost + (optional)
// one active item with its period snapshot. Item == "" means a group with no
// active items. Nil pointers mean "no value", never zero.
type ExportRow struct {
	GroupHeadID uuid.UUID
	GroupCode   string
	GroupName   string
	GroupDesc   string // description; may carry a "[legacy_code=X]" tag from the Oracle seed

	// cst_rm_cost (rm_type='GROUP') for the period; all nil when not calculated.
	ConsRate, StoresRate, PORate1, CostVal, CostMark            *float64
	MktFreightRate, MktDutyPct, MktDefaultValue, SPRate, FPRate *float64
	PPRate                                                      *float64

	// Item identity (cst_rm_group_detail).
	ItemCode, ItemName, GradeCode, GradeName, UOM string

	// cst_rm_cost_detail snapshot for the period.
	ConsVal, ConsQty, ItemConsRate, DutyPct, FreightRate *float64
	StockRate, StockQty, PORate, POQty, FixFreightRate   *float64
	ConsDutyRate, StockDutyRate, FixDutyRate             *float64
	ConsLanded, StockLanded, FixLanded                   *float64
	LastPODate1                                          *time.Time // cst_item_cons_stk_po.last_po_dt1
}

// ExportReader is the bulk read port for the Finance-format export.
type ExportReader interface {
	// ListExportRows returns rows ordered by group code, item sort order. One query, no N+1.
	ListExportRows(ctx context.Context, f ExportFilter) ([]ExportRow, error)
	// LatestExportPeriod returns the newest period in cst_rm_cost (rm_type='GROUP'), "" when none.
	LatestExportPeriod(ctx context.Context) (string, error)
}
