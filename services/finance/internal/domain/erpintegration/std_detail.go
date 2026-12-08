package erpintegration

import "github.com/shopspring/decimal"

// StdDetailFilter selects the std rows of one batch for the detail list
// (ListErpStdCost). Empty strings mean "no filter". Search is a
// case-insensitive contains match on item code or item name.
type StdDetailFilter struct {
	BatchID       int64
	Source        string
	Basis         string
	Status        string
	ReconStatus   string
	BacktestClass string
	Search        string
	Limit         int
	Offset        int
}

// StdDetailRow is one std row with its read-back and comparison context:
// the ERP recon read-back (after push + recon), the legacy backtest line
// (cst_erp_backtest_line, SHADOW batches) and the batch demand quantity
// summed over transaction codes (cst_erp_adj_demand).
type StdDetailRow struct {
	StdRow
	ID             int64
	ReconStatus    string
	ErpRate        decimal.NullDecimal
	BacktestClass  string
	LegacyRate     decimal.NullDecimal
	LegacyDelta    decimal.NullDecimal
	LegacyDeltaPct decimal.NullDecimal
	QtyKg          decimal.NullDecimal
}
