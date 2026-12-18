package empsync

import (
	"fmt"
	"unicode/utf8"
)

// Report categories added by Prepare (T183): nothing is written for these.
const (
	CatTooLong = "TOO_LONG"        // HRIS value longer than the pyr_employee column: change/draft skipped
	CatNIKHeld = "NIK_CHANGE_HELD" // HRIS NIK change not applied: NIK is still part of the employee keys (D-110)
)

// colLimits are the varchar sizes of the pyr_employee columns a change or draft writes (000002, 000027).
var colLimits = map[string]int{
	FieldNIK: 15, FieldName: 255, FieldEmail: 255, FieldHRISSysID: 30,
	FieldBank: 50, FieldBankAcntName: 50, FieldBankBranch: 50, "orion_sub_acnt": 30,
}

// tooLong returns a report note when v does not fit field ("" = fits). The note never echoes the value.
func tooLong(field, v string) string {
	limit, ok := colLimits[field]
	if !ok {
		return ""
	}
	if n := utf8.RuneCountInString(v); n > limit {
		return fmt.Sprintf("%d > %d karakter", n, limit)
	}
	return ""
}

// Prepare makes a plan safe to apply: changes and drafts that do not fit the pyr_employee columns (pe_nama
// NOT NULL, pe_nik varchar(15), pe_bank* varchar(50), pe_hris_sys_id varchar(30)) are dropped and reported
// (TOO_LONG / INVALID_HRIS), and NIK changes are held and reported (NIK_CHANGE_HELD, D-110 PROPOSED). The
// input plan is not modified.
func Prepare(p Plan) Plan {
	out := Plan{Matched: p.Matched, Report: append([]Item(nil), p.Report...)}
	for _, u := range p.Updates {
		if v, ok := prepareUpdate(u, &out); ok {
			out.Updates = append(out.Updates, v)
		}
	}
	for _, c := range p.Creates {
		if prepareCreate(c, &out) {
			out.Creates = append(out.Creates, c)
		}
	}
	return out
}

func prepareUpdate(u Update, out *Plan) (Update, bool) {
	base := Item{NIK: u.NIK, Division: u.Division, HRISSysID: u.HRISSysID, EmpID: u.EmpID}
	kept := make([]Change, 0, len(u.Changes))
	for _, c := range u.Changes {
		it := base
		it.Field = c.Field
		switch {
		case c.Field == FieldNIK:
			it.Category, it.Note = CatNIKHeld, "HRIS "+c.New
		case tooLong(c.Field, c.New) != "":
			it.Category, it.Note = CatTooLong, tooLong(c.Field, c.New)
		default:
			kept = append(kept, c)
			continue
		}
		out.Report = append(out.Report, it)
	}
	u.Changes = kept
	return u, len(kept) > 0
}

func prepareCreate(c Create, out *Plan) bool {
	base := Item{NIK: c.NIK, Division: c.Division, HRISSysID: c.HRISSysID}
	if c.Name == "" {
		base.Category, base.Field, base.Note = CatInvalid, FieldName, "nama kosong, draft tidak dibuat"
		out.Report = append(out.Report, base)
		return false
	}
	for _, f := range []struct{ field, v string }{
		{FieldNIK, c.NIK}, {FieldHRISSysID, c.HRISSysID}, {FieldName, c.Name}, {FieldEmail, c.Email},
		{FieldBank, c.Bank}, {FieldBankAcntName, c.BankAcntName}, {FieldBankBranch, c.BankBranch},
		{"orion_sub_acnt", c.OrionSubAcnt},
	} {
		if note := tooLong(f.field, f.v); note != "" {
			base.Category, base.Field, base.Note = CatTooLong, f.field, note+", draft tidak dibuat"
			out.Report = append(out.Report, base)
			return false
		}
	}
	return true
}

// ForDivision keeps only the updates, drafts and report items of division div ("" = all). Planning runs on the
// whole company first so NIK/sys_id duplicates across divisions are still detected. Matched stays company-wide.
func (p Plan) ForDivision(div string) Plan {
	if div == "" {
		return p
	}
	out := Plan{Matched: p.Matched}
	for _, u := range p.Updates {
		if u.Division == div {
			out.Updates = append(out.Updates, u)
		}
	}
	for _, c := range p.Creates {
		if c.Division == div {
			out.Creates = append(out.Creates, c)
		}
	}
	for _, it := range p.Report {
		if it.Division == div {
			out.Report = append(out.Report, it)
		}
	}
	return out
}
