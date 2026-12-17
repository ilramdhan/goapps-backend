package rmgroup

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

const sheetFinance = "Sheet1"

// financeHeaders is the exact Finance sheet header (A–AQ), duplicates included.
var financeHeaders = []string{
	"No", "Group Sys id", "Group Code", "Group Name",
	"Valuation Consump", "Valuation Stock", "Valuation Last PO 1", "Valuation Last PO Adjust",
	"Valuation Duty P.Kg", "Valuation Duty Fix", "Valuation Landed Cost",
	"Marketing Rate", "Marketing duty", "Marketing Freight/EMKL", "Marketing Landed Cost",
	"Marketing Fix Rate", "Marketing Fix Landed Cost",
	"No", "Item Code", "Item name", "Grade Code", "Grade Name", "UOM",
	"Value", "Qty", "Rate", "Duty(%)", "EMKL/FREIGHT", "Kurs",
	"Stock Rate", "Stock Qty", "Last PO 1", "Qty PO 1", "Date PO 1",
	"Duty P.Kg", "Fix Val P.Kg", "Landed Cost",
	"Marketing Rate", "Marketing Value", "Marketing Duty P.Kg", "Marketing Fix Val P.Kg", "Marketing Landed Cost",
	"CGI_SYS_ID",
}

type mktStage int

const (
	stagePO mktStage = iota
	stageStock
	stageCons
)

// mktItem is the per-item marketing result (columns AL–AP).
type mktItem struct{ Rate, Value, Duty, Fix, Landed float64 }

func fv(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// groupStage picks the marketing stage for a group: cons if any item has a
// consumption rate, else stock if any has a stock rate, else po.
func groupStage(rows []ExportRow) mktStage {
	st := stagePO
	for _, r := range rows {
		if fv(r.ItemConsRate) != 0 {
			return stageCons
		}
		if fv(r.StockRate) != 0 {
			st = stageStock
		}
	}
	return st
}

// marketingItem applies the Finance rule: rate/qty of the group stage,
// duty = rate x duty%, fix freight only for cons stage with non-zero rate.
func marketingItem(r ExportRow, st mktStage) mktItem {
	var rate, qty float64
	switch st {
	case stageCons:
		rate, qty = fv(r.ItemConsRate), fv(r.ConsQty)
	case stageStock:
		rate, qty = fv(r.StockRate), fv(r.StockQty)
	default:
		rate, qty = fv(r.PORate), fv(r.POQty)
	}
	m := mktItem{Rate: rate, Value: rate * qty, Duty: rate * fv(r.DutyPct)}
	if st == stageCons && rate != 0 {
		m.Fix = fv(r.FixFreightRate)
	}
	m.Landed = m.Rate + m.Duty + m.Fix
	return m
}

// itemDuty / itemLanded: duty per kg and landed cost of the stage the item itself has a rate in.
func itemDuty(r ExportRow) float64 {
	switch {
	case fv(r.ItemConsRate) != 0:
		return fv(r.ConsDutyRate)
	case fv(r.StockRate) != 0:
		return fv(r.StockDutyRate)
	}
	return fv(r.PORate) * fv(r.DutyPct)
}

func itemLanded(r ExportRow) *float64 {
	switch {
	case fv(r.ItemConsRate) != 0:
		return r.ConsLanded
	case fv(r.StockRate) != 0:
		return r.StockLanded
	}
	return r.FixLanded
}

// marketingBase is the header "Marketing Rate": the base of the selected projection.
func marketingBase(r ExportRow) *float64 {
	switch {
	case fv(r.SPRate) > 0:
		return r.StoresRate
	case fv(r.PPRate) > 0:
		return r.PORate1
	case fv(r.FPRate) > 0:
		return r.MktDefaultValue
	}
	return nil
}

// buildFinanceSheet writes the flat Finance-format sheet. Nil values are left
// as blank cells.
func buildFinanceSheet(f *excelize.File, rows []ExportRow) error {
	if _, err := f.NewSheet(sheetFinance); err != nil {
		return fmt.Errorf("new sheet: %w", err)
	}
	if err := writeFinanceHeader(f); err != nil {
		return err
	}

	groupNo, r := 0, 2
	for i := 0; i < len(rows); {
		j := i
		for j < len(rows) && rows[j].GroupHeadID == rows[i].GroupHeadID {
			j++
		}
		groupNo++
		n, err := writeFinanceGroup(f, rows[i:j], groupNo, r)
		if err != nil {
			return err
		}
		r += n
		i = j
	}

	last, err := excelize.CoordinatesToCellName(len(financeHeaders), max(r-1, 1))
	if err != nil {
		return err
	}
	return f.AutoFilter(sheetFinance, "A1:"+last, nil)
}

// writeFinanceGroup writes one group's rows starting at row r; returns rows written.
func writeFinanceGroup(f *excelize.File, grp []ExportRow, groupNo, r int) (int, error) {
	st := groupStage(grp)
	var maxDuty, maxFix float64
	for _, x := range grp {
		maxDuty = math.Max(maxDuty, itemDuty(x))
		maxFix = math.Max(maxFix, fv(x.FixFreightRate))
	}
	calculated := grp[0].CostVal != nil || grp[0].CostMark != nil
	itemNo := 0
	for k, x := range grp {
		cells := map[int]any{
			1: groupNo, 2: sysID(x.GroupCode), 3: legacyCode(x), 4: legacyName(x),
			5: x.ConsRate, 6: x.StoresRate, 7: x.PORate1,
			11: x.CostVal, 12: marketingBase(x), 15: x.CostMark,
			16: x.MktDefaultValue, 17: x.FPRate,
		}
		if calculated {
			cells[9], cells[10] = maxDuty, maxFix
		}
		if x.ItemCode != "" {
			itemNo++
			for c, v := range financeItemCells(x, itemNo, st) {
				cells[c] = v
			}
		}
		for c, v := range cells {
			if err := setFinanceCell(f, c, r+k, v); err != nil {
				return 0, err
			}
		}
	}
	return len(grp), nil
}

var legacyTag = regexp.MustCompile(`\s*\[legacy_code=([^\]]*)\].*$`)

// sysID writes the Oracle group sys id (stored as group_code) as a number when it is one.
func sysID(code string) any {
	if n, err := strconv.ParseInt(code, 10, 64); err == nil {
		return n
	}
	return code
}

// legacyCode is the Finance "Group Code": the legacy_code tag kept in the
// description by the Oracle seed, else the group name; Oracle column is 30 chars.
func legacyCode(x ExportRow) string {
	c := x.GroupName
	if m := legacyTag.FindStringSubmatch(x.GroupDesc); m != nil {
		c = strings.TrimSpace(m[1])
	}
	if r := []rune(c); len(r) > 30 {
		c = strings.TrimSpace(string(r[:30]))
	}
	return c
}

// legacyName is the Finance "Group Name": the description without the seed tag.
func legacyName(x ExportRow) string {
	if x.GroupDesc == "" {
		return x.GroupName
	}
	return strings.TrimSpace(legacyTag.ReplaceAllString(x.GroupDesc, ""))
}

func financeItemCells(x ExportRow, itemNo int, st mktStage) map[int]any {
	m := marketingItem(x, st)
	var duty, pct *float64
	if x.ItemConsRate != nil || x.StockRate != nil || x.PORate != nil {
		d := itemDuty(x)
		duty = &d
	}
	if x.DutyPct != nil {
		p := *x.DutyPct * 100
		pct = &p
	}
	cells := map[int]any{
		18: itemNo, 19: x.ItemCode, 20: x.ItemName, 21: x.GradeCode, 22: x.GradeName, 23: x.UOM,
		24: x.ConsVal, 25: x.ConsQty, 26: x.ItemConsRate, 27: pct, 28: x.FreightRate,
		30: x.StockRate, 31: x.StockQty, 32: x.PORate, 33: x.POQty, 34: x.LastPODate1,
		35: duty, 36: x.FixFreightRate, 37: itemLanded(x),
	}
	if duty != nil { // no period snapshot -> marketing cells blank, not 0
		cells[38], cells[39], cells[40], cells[41], cells[42] = m.Rate, m.Value, m.Duty, m.Fix, m.Landed
	}
	return cells
}

func writeFinanceHeader(f *excelize.File) error {
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		return err
	}
	for i, h := range financeHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1) //nolint:errcheck // col >= 1
		if err := f.SetCellValue(sheetFinance, cell, h); err != nil {
			return err
		}
		if err := f.SetCellStyle(sheetFinance, cell, cell, bold); err != nil {
			return err
		}
	}
	return nil
}

var dateStyle = &excelize.Style{CustomNumFmt: strPtr("yyyy-mm-dd")}

func strPtr(s string) *string { return &s }

// setFinanceCell writes v at (col,row); nil pointers and nil values stay blank.
func setFinanceCell(f *excelize.File, col, row int, v any) error {
	cell, err := excelize.CoordinatesToCellName(col, row)
	if err != nil {
		return err
	}
	switch t := v.(type) {
	case nil:
		return nil
	case *float64:
		if t == nil {
			return nil
		}
		return f.SetCellValue(sheetFinance, cell, *t)
	case *time.Time:
		if t == nil {
			return nil
		}
		if err := f.SetCellValue(sheetFinance, cell, *t); err != nil {
			return err
		}
		st, err := f.NewStyle(dateStyle)
		if err != nil {
			return err
		}
		return f.SetCellStyle(sheetFinance, cell, cell, st)
	case string:
		if t == "" {
			return nil
		}
	}
	return f.SetCellValue(sheetFinance, cell, v)
}
