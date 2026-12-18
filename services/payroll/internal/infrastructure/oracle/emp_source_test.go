package oracle

import (
	"database/sql"
	"strings"
	"testing"
	"time"
)

func nt(y int, m time.Month, d int) sql.NullTime {
	// the driver tags the Oracle DATE wall clock as UTC; a non-midnight clock must not move the date
	return sql.NullTime{Time: time.Date(y, m, d, 17, 30, 0, 0, time.UTC), Valid: true}
}

func TestEmpSourceScanEmployee(t *testing.T) {
	f := fakeScanner{vals: []any{
		ns("MGTSLO12"), ns("2026-0213"), ns("Budi"), ns("MGT"), ns("SOLO"), ns("D01"), ns("S02"),
		nt(1990, 5, 17), nt(2020, 1, 2), sql.NullTime{},
		ns("3174000000000001"), ns("123456789012345"), sql.NullString{},
		ns("B1"), ns("BCA"), ns("0011"), ns("BUDI"), ns("Solo"),
		ns("1"), sql.NullString{}, ns("TK1"), ns("KES1"),
	}}
	r, err := scanEmp(f)
	if err != nil {
		t.Fatal(err)
	}
	if r.SysID != "MGTSLO12" || r.NIK != "2026-0213" || r.Division != "SOLO" || r.CompanyID != "MGT" {
		t.Fatalf("bad ids %+v", r)
	}
	if r.BankName != "BCA" || r.BankSysID != "B1" || r.BankAcnt != "0011" || r.BankBranch != "Solo" {
		t.Fatalf("bad bank %+v", r)
	}
	if r.StsPayroll != "1" || r.StsBonus != "" || r.Email != "" || r.BPJSTKNo != "TK1" || r.BPJSKesNo != "KES1" {
		t.Fatalf("bad status/NULL %+v", r)
	}
	if r.BirthDate == nil || r.BirthDate.Format("2006-01-02") != "1990-05-17" || r.JoinDate == nil || r.ResignDate != nil {
		t.Fatalf("bad dates %+v", r)
	}
}

func TestEmpSourceScanAllNull(t *testing.T) {
	vals := make([]any, 22)
	for i := range vals {
		vals[i] = sql.NullString{}
	}
	for _, i := range []int{7, 8, 9} {
		vals[i] = sql.NullTime{}
	}
	r, err := scanEmp(fakeScanner{vals: vals})
	if err != nil {
		t.Fatal(err)
	}
	if r.SysID != "" || r.BirthDate != nil || r.JoinDate != nil || r.NPWP != "" {
		t.Fatalf("NULL must map to zero values: %+v", r)
	}
}

func TestEmpSourceScanColumnMismatch(t *testing.T) {
	if _, err := scanEmp(fakeScanner{vals: []any{ns("x")}}); err == nil {
		t.Fatal("want scan error")
	}
}

func TestEmpSourceQueriesReadOnlyAndBinds(t *testing.T) {
	for name, q := range map[string]string{"all": sqlEmployeesAll, "company": sqlEmployeesCompany} {
		u := strings.ToUpper(q)
		if !strings.HasPrefix(u, "SELECT") || strings.Contains(u, "%S") {
			t.Fatalf("%s: not a plain SELECT: %.40s", name, q)
		}
		for _, w := range []string{"INSERT ", "UPDATE ", "DELETE ", "MERGE "} {
			if strings.Contains(u, w) {
				t.Fatalf("%s: write keyword %s", name, w)
			}
		}
		if !strings.Contains(q, "mgthris.hm_bank") || !strings.Contains(q, "mgthris.hm_division") {
			t.Fatalf("%s: missing joins", name)
		}
	}
	if strings.Contains(sqlEmployeesAll, ":1") || strings.Count(sqlEmployeesCompany, ":1") != 1 {
		t.Fatal("company bind must appear only in the company variant, once")
	}
	// one SELECT item per scanned column
	sel := sqlEmployeesAll[len("SELECT"):strings.Index(sqlEmployeesAll, "FROM")]
	if n := strings.Count(sel, ",") + 1; n != 22 {
		t.Fatalf("select list has %d columns, scanEmp reads 22", n)
	}
}
