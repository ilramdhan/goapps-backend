package mbcomparisonfill

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mblegacyfill"
)

// Dozing-sync mode: MB_SP_DOZING of every product in scope <- the LDR of the spin its MB_SP_CODE
// pointer (cpp_value_mb_spin_id) names, read through mbspin.NumericFillReaders["mbs_run_ldr_pct"]
// (the same reader Lookup Sync uses). Writes only MB_SP_DOZING and never clears a value.

// Dozing-sync decisions.
const (
	DozingChange  Decision = "CHANGE"
	DozingAlready Decision = "ALREADY"
	DozingSkip    Decision = "SKIP"
)

// DozingParam is the only parameter dozing-sync writes.
const DozingParam = "MB_SP_DOZING"

// Dozing-sync SKIP reasons.
const (
	DozingNoPointer       = "no_pointer"
	DozingSpinNotFound    = "spin_not_found"
	DozingSpinInactive    = "spin_inactive" // also superseded
	DozingTargetNullOrLE0 = "target_null_or_le0"
	DozingProductLocked   = "product_locked"
	DozingProductInactive = "product_inactive"
	// DozingOldNull: MB_SP_DOZING is empty/absent. User decision 2026-11-30: dozing-sync only
	// corrects existing values; filling empties (495 downstream products on prod) would change cost.
	DozingOldNull = "old_null"
)

// DozingRow is one product in scope. Old/New are numeric text ("" = NULL / no row).
type DozingRow struct {
	ProductID             int64
	Item, Shade           string
	SpinID, SpinOrion     string
	RunLDR, Calc, Adj     *float64
	Old                   string
	OldExisted            bool // a MB_SP_DOZING CPP row existed (value may be NULL)
	New                   string
	Decision              Decision
	Reason                string
	ProductActive, Locked bool     // planner input, not in the CSV
	SpinFound, SpinActive bool     // planner input, not in the CSV
	Target                *float64 // reader output (nil = reader returned !ok), planner input
}

// DozingResult is the outcome of one CHANGE row (also the revert input).
type DozingResult struct {
	DozingRow
	Result, Detail string
}

// DozingFilter narrows the scope; empty = all.
type DozingFilter struct {
	ProductIDs []int64
	SpinIDs    []string
}

// DozingStore is the DB port of the dozing-sync mode.
type DozingStore interface {
	// Candidates lists products with an MB_SP_DOZING CAPP or CPP row, hydrated with pointer + spin (read-only).
	Candidates(ctx context.Context, f DozingFilter) ([]DozingRow, error)
	// ApplyBatch writes in ONE tx (product FOR UPDATE + guard + savepoint per row); commit=false rolls back.
	ApplyBatch(ctx context.Context, actor string, rows []DozingRow, commit bool) ([]DozingResult, error)
	Revert(ctx context.Context, actor string, r DozingResult) (DozingResult, error)
}

// DozingValue formats a target at the numeric(20,6) scale of cpp_value_numeric.
func DozingValue(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64)
}

// DozingEqual compares two numeric texts exactly (both already at numeric(20,6) scale).
func DozingEqual(a, b string) bool { return mblegacyfill.Equal(mblegacyfill.KindNum, a, b) }

func dozingSkipReason(r DozingRow) string {
	switch {
	case !r.ProductActive:
		return DozingProductInactive
	case r.Locked:
		return DozingProductLocked
	case r.SpinID == "":
		return DozingNoPointer
	case !r.SpinFound:
		return DozingSpinNotFound
	case !r.SpinActive:
		return DozingSpinInactive
	case r.Target == nil || math.Round(*r.Target*1e6) <= 0:
		return DozingTargetNullOrLE0
	case strings.TrimSpace(r.Old) == "":
		return DozingOldNull
	}
	return ""
}

// PlanDozing decides each candidate. Pure.
func PlanDozing(rows []DozingRow) []DozingRow {
	out := make([]DozingRow, len(rows))
	for i, r := range rows {
		r.New = ""
		switch why := dozingSkipReason(r); {
		case why != "":
			r.Decision, r.Reason = DozingSkip, why
		default:
			r.New = DozingValue(*r.Target)
			if DozingEqual(r.Old, r.New) {
				r.Decision, r.Reason = DozingAlready, ""
			} else {
				r.Decision, r.Reason = DozingChange, ""
			}
		}
		out[i] = r
	}
	return out
}

// dozingConsistent: a CHANGE row must carry a positive target and a spin; the store re-derives the
// target from the live spin, so the CSV cannot widen what is written.
func dozingConsistent(r DozingRow) bool {
	v, err := strconv.ParseFloat(strings.TrimSpace(r.New), 64)
	if err != nil || v <= 0 || r.SpinID == "" || r.ProductID <= 0 {
		return false
	}
	if _, err := strconv.ParseFloat(strings.TrimSpace(r.Old), 64); err != nil {
		return false // empty or non-numeric old: dozing-sync never fills or overwrites text
	}
	return !DozingEqual(r.Old, r.New)
}

// dozingRevertable: apply only ever writes over an existing positive numeric old, so a revert row
// without one was edited by hand; refusing it keeps revert from clearing or deleting a value.
func dozingRevertable(r DozingRow) bool {
	v, err := strconv.ParseFloat(strings.TrimSpace(r.Old), 64)
	return err == nil && v > 0 && r.OldExisted && r.ProductID > 0
}

// ApplyDozing runs the CHANGE rows in batches. limit 0 = all, batch 0 = one batch.
func ApplyDozing(ctx context.Context, s DozingStore, actor string, rows []DozingRow, limit, batch int, commit bool) ([]DozingResult, error) {
	if err := ValidateActor(actor); err != nil {
		return nil, err
	}
	todo := make([]DozingRow, 0, len(rows))
	var out []DozingResult
	for _, r := range rows {
		if r.Decision != DozingChange {
			continue
		}
		if !dozingConsistent(r) {
			out = append(out, DozingResult{DozingRow: r, Result: ResultFailed, Detail: "plan_tampered"})
			continue
		}
		todo = append(todo, r)
	}
	if limit > 0 && len(todo) > limit {
		todo = todo[:limit]
	}
	if batch <= 0 {
		batch = len(todo)
	}
	for i := 0; i < len(todo); i += batch {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		res, err := s.ApplyBatch(ctx, actor, todo[i:min(i+batch, len(todo))], commit)
		if err != nil {
			return out, err
		}
		out = append(out, res...)
	}
	return out, nil
}

// RevertDozing restores APPLIED rows, newest first.
func RevertDozing(ctx context.Context, s DozingStore, actor string, items []DozingResult) ([]DozingResult, error) {
	if err := ValidateActor(actor); err != nil {
		return nil, err
	}
	var out []DozingResult
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Result != ResultApplied {
			continue
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if !dozingRevertable(items[i].DozingRow) {
			r := items[i]
			r.Result, r.Detail = ResultFailed, "result_tampered"
			out = append(out, r)
			continue
		}
		r, err := s.Revert(ctx, actor, items[i])
		if err != nil {
			r = items[i]
			r.Result, r.Detail = ResultFailed, err.Error()
		}
		out = append(out, r)
	}
	return out, nil
}

// ---- CSV ----

var dozingPlanHeader = []string{"product_sys_id", "item", "shade", "spin_id", "spin_orion", "run_ldr", "calc", "adj",
	"old_mb_sp_dozing", "old_existed", "new_mb_sp_dozing", "decision", "reason"}

// DozingResultHeader is the result CSV header.
var DozingResultHeader = append(append([]string{}, dozingPlanHeader...), "result", "detail")

func dozingRecord(r DozingRow) []string {
	return []string{strconv.FormatInt(r.ProductID, 10), r.Item, r.Shade, r.SpinID, r.SpinOrion, fmtOpt(r.RunLDR), fmtOpt(r.Calc), fmtOpt(r.Adj),
		r.Old, strconv.FormatBool(r.OldExisted), r.New, string(r.Decision), r.Reason}
}

func dozingFromRecord(c []string) (r DozingRow, err error) {
	if r.ProductID, err = strconv.ParseInt(strings.TrimSpace(c[0]), 10, 64); err != nil {
		return r, fmt.Errorf("bad product_sys_id %q", c[0])
	}
	r.Item, r.Shade, r.SpinID, r.SpinOrion = c[1], c[2], strings.TrimSpace(c[3]), c[4]
	for i, dst := range []**float64{&r.RunLDR, &r.Calc, &r.Adj} {
		if *dst, err = parseOpt(c[5+i]); err != nil {
			return r, fmt.Errorf("product %d: %w", r.ProductID, err)
		}
	}
	r.Old, r.OldExisted, r.New = strings.TrimSpace(c[8]), strings.EqualFold(c[9], "true"), strings.TrimSpace(c[10])
	r.Decision, r.Reason = Decision(c[11]), c[12]
	return r, nil
}

// WriteDozingPlanCSV writes the plan.
func WriteDozingPlanCSV(w io.Writer, rows []DozingRow) error {
	return writeAdjCSV(w, dozingPlanHeader, len(rows), func(i int) []string { return dozingRecord(rows[i]) })
}

// WriteDozingResultCSV writes results.
func WriteDozingResultCSV(w io.Writer, rs []DozingResult) error {
	return writeAdjCSV(w, DozingResultHeader, len(rs), func(i int) []string {
		return append(dozingRecord(rs[i].DozingRow), rs[i].Result, rs[i].Detail)
	})
}

func readDozing(path string, header []string) ([][]string, error) {
	recs, err := readCSV(path)
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 || !slices.Equal(recs[0], header) {
		return nil, fmt.Errorf("%s: not a dozing-sync csv of this kind (header mismatch)", path)
	}
	for _, c := range recs[1:] {
		if len(c) != len(header) {
			return nil, errors.New("row column count mismatch in " + path)
		}
	}
	return recs[1:], nil
}

// ReadDozingCSV reads a dozing-sync plan CSV.
func ReadDozingCSV(path string) ([]DozingRow, error) {
	recs, err := readDozing(path, dozingPlanHeader)
	if err != nil {
		return nil, err
	}
	out := make([]DozingRow, 0, len(recs))
	for _, c := range recs {
		r, err := dozingFromRecord(c)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// ReadDozingResultCSVs loads result CSVs in order.
func ReadDozingResultCSVs(paths []string) ([]DozingResult, error) {
	var out []DozingResult
	n := len(dozingPlanHeader)
	for _, p := range paths {
		recs, err := readDozing(p, DozingResultHeader)
		if err != nil {
			return nil, err
		}
		for _, c := range recs {
			r, err := dozingFromRecord(c[:n])
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			out = append(out, DozingResult{DozingRow: r, Result: c[n], Detail: c[n+1]})
		}
	}
	return out, nil
}
