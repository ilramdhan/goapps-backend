package mbcomparisonfill

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mblegacyfill"
)

// PlanRow is the verdict for one Excel row.
type PlanRow struct {
	ExcelRow  int
	ItemCode  string
	Shade     string
	ProductID int64
	Decision  Decision
	Reason    string
	Before    map[string]string // current value of each changed param ("" = no CPP row)
	After     map[string]string // value to write per changed param
	CAPP      []string          // params whose CAPP row is missing and must be inserted
	// BeforeExisted: whether a CPP row existed per changed param (distinguishes "no row" from "empty value").
	BeforeExisted map[string]bool
	// SpinPtr is the cpp_value_mb_spin_id of MB_SP_CODE that is cleared when the code changes ("" = none).
	SpinPtr string
}

// Plan is the planner output.
type Plan struct {
	Rows           []PlanRow
	CPPWithoutCAPP int // products having any written-param CPP without its CAPP
	SpinPtrCleared int // products whose MB_SP_CODE changes and had a non-NULL spin pointer
}

// Counts returns rows per decision.
func (p *Plan) Counts() map[Decision]int {
	m := map[Decision]int{}
	for _, r := range p.Rows {
		m[r.Decision]++
	}
	return m
}

// Reasons of rows pinned by PRODUCT_SYS_ID.
const (
	ReasonProductSysIDNotFound     = "product_sysid_not_found"
	ReasonProductSysIDItemMismatch = "product_sysid_item_mismatch"
	ReasonDuplicateProductSysID    = "duplicate_product_sysid"
)

// BuildPlan classifies every Excel row against the active products (key -> products).
// A row with ProductSysID > 0 is matched by that sysid instead of the item + shade key.
// orion maps the legacy SYSID to CMBH_ORION_ITEM_CODE (fallback for an empty MB_SP_CODE cell).
func BuildPlan(rows []ExcelRow, products map[string][]Product, orion map[string]string) *Plan {
	dup, dupSys := map[string]int{}, map[int64]int{}
	for _, r := range rows {
		dup[ProductKey(r.ItemCode, r.Shade)]++
		dupSys[r.ProductSysID]++
	}
	bySys := map[int64]Product{}
	for _, ps := range products {
		for _, p := range ps {
			bySys[p.SysID] = p
		}
	}
	plan := &Plan{}
	seen := map[int64]bool{}
	for _, r := range rows {
		pr := PlanRow{ExcelRow: r.Row, ItemCode: r.ItemCode, Shade: r.Shade}
		var p Product
		var ok bool
		if r.ProductSysID > 0 {
			p, ok = matchBySysID(&pr, r, bySys, dupSys)
		} else {
			p, ok = matchByKey(&pr, r, products, dup)
		}
		if ok {
			classify(&pr, r, p, orion)
			plan.countProduct(p, pr, seen)
		}
		plan.Rows = append(plan.Rows, pr)
	}
	return plan
}

// countProduct adds the per-product counters once per product.
func (p *Plan) countProduct(prod Product, pr PlanRow, seen map[int64]bool) {
	if seen[prod.SysID] {
		return
	}
	seen[prod.SysID] = true
	if cppWithoutCAPP(prod) {
		p.CPPWithoutCAPP++
	}
	if pr.SpinPtr != "" {
		p.SpinPtrCleared++
	}
}

// rowIssue sets the verdict for a #N/A or malformed row.
func rowIssue(pr *PlanRow, r ExcelRow) bool {
	switch {
	case r.HasNA:
		pr.Decision, pr.Reason = DecisionReport, "excel_na"
	case r.Malformed != "":
		pr.Decision, pr.Reason = DecisionReport, "excel_malformed: "+r.Malformed
	default:
		return false
	}
	return true
}

// matchByKey finds the single product of the item + shade key, or sets a REPORT/REVIEW verdict.
func matchByKey(pr *PlanRow, r ExcelRow, products map[string][]Product, dup map[string]int) (Product, bool) {
	key := ProductKey(r.ItemCode, r.Shade)
	ps := products[key]
	switch {
	case rowIssue(pr, r):
	case len(ps) == 0:
		pr.Decision, pr.Reason = DecisionReport, "product_not_found"
	case len(ps) > 1:
		pr.Decision, pr.Reason = DecisionReview, fmt.Sprintf("multiple_products(%d)", len(ps))
	case dup[key] > 1:
		pr.Decision, pr.Reason = DecisionReview, "duplicate_excel_key"
	default:
		return ps[0], true
	}
	return Product{}, false
}

// matchBySysID finds the active product of PRODUCT_SYS_ID; the shade is deliberately not checked.
func matchBySysID(pr *PlanRow, r ExcelRow, bySys map[int64]Product, dupSys map[int64]int) (Product, bool) {
	p, found := bySys[r.ProductSysID]
	switch {
	case rowIssue(pr, r):
	case !found:
		pr.Decision, pr.Reason = DecisionReport, ReasonProductSysIDNotFound
	case !strings.EqualFold(strings.TrimSpace(p.ItemCode), strings.TrimSpace(r.ItemCode)):
		pr.Decision, pr.Reason = DecisionReport, ReasonProductSysIDItemMismatch
	case dupSys[r.ProductSysID] > 1:
		pr.Decision, pr.Reason = DecisionReview, ReasonDuplicateProductSysID
	default:
		return p, true
	}
	return Product{}, false
}

func cppWithoutCAPP(p Product) bool {
	for code := range p.Values {
		if !p.HasCAPP[code] {
			return true
		}
	}
	return false
}

// desired returns the values to write from the Excel row (empty cells are never written).
func desired(r ExcelRow, orion map[string]string) map[string]string {
	want := map[string]string{}
	for _, p := range Params {
		c := strings.TrimSpace(r.Cells[p.Code])
		if p.Code == "MB_SP_CODE" && c == "" {
			c = strings.TrimSpace(orion[strings.TrimSpace(r.SysID)])
		}
		if c == "" {
			continue
		}
		if p.Kind == mblegacyfill.KindNum {
			c, _ = NormNum(c) // validated at parse time
		}
		want[p.Code] = c
	}
	return want
}

func classify(pr *PlanRow, r ExcelRow, p Product, orion map[string]string) {
	pr.ProductID = p.SysID
	if p.Locked {
		pr.Decision, pr.Reason = DecisionReport, "product_locked"
		return
	}
	want := desired(r, orion)
	pr.Before, pr.After, pr.BeforeExisted = map[string]string{}, map[string]string{}, map[string]bool{}
	codes := make([]string, 0, len(want))
	for _, pa := range Params {
		if _, ok := want[pa.Code]; ok {
			codes = append(codes, pa.Code)
		}
	}
	sort.Strings(codes)
	for _, code := range codes {
		cur, has := p.Values[code]
		k, _ := ParamKind(code)
		if !has || !mblegacyfill.Equal(k, cur, want[code]) {
			pr.Before[code], pr.After[code], pr.BeforeExisted[code] = cur, want[code], has
		}
		if !p.HasCAPP[code] {
			pr.CAPP = append(pr.CAPP, code)
		}
	}
	if _, ok := pr.After["MB_SP_CODE"]; ok {
		pr.SpinPtr = p.SpinPtr
	}
	switch {
	case len(want) == 0:
		pr.Decision, pr.Reason = DecisionSkipSame, "nothing_to_write"
	case len(pr.After) > 0:
		pr.Decision, pr.Reason = DecisionApply, fmt.Sprintf("changed:%s", strings.Join(sortedKeys(pr.After), ","))
	case len(pr.CAPP) > 0:
		pr.Decision, pr.Reason = DecisionApply, "capp_only"
	default:
		pr.Decision, pr.Reason = DecisionSkipSame, "same"
	}
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
