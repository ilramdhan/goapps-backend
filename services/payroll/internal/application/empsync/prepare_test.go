package empsync

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/etl"
)

// T183: NIK changes are held (D-110), values that do not fit the column are skipped and reported.
func TestPrepare_HoldsNIKAndTooLong(t *testing.T) {
	h := hrisRow("MGTSLO1", "A1X")
	h.Name = "Nama Baru"
	h.BankBranch = strings.Repeat("B", 51)
	p := Prepare(BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{curEmp(1, "MGTSLO1", "A1")}))
	ch := changes(p, 1)
	if _, ok := ch[FieldNIK]; ok {
		t.Fatalf("NIK change not held: %+v", ch)
	}
	if _, ok := ch[FieldBankBranch]; ok {
		t.Fatalf("too long bank branch kept: %+v", ch)
	}
	if ch[FieldName].New != "Nama Baru" {
		t.Fatalf("name change lost: %+v", ch)
	}
	if !hasItem(p, CatNIKHeld, "A1", FieldNIK) || !hasItem(p, CatTooLong, "A1", FieldBankBranch) {
		t.Fatalf("report %+v", p.Report)
	}
}

func TestPrepare_DropsUpdateWithOnlyHeldChanges(t *testing.T) {
	h := hrisRow("MGTSLO1", "A1X")
	h.Name = "Nama A1"
	p := Prepare(BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{curEmp(1, "MGTSLO1", "A1")}))
	if len(p.Updates) != 0 || p.Matched != 1 {
		t.Fatalf("plan %+v", p)
	}
}

func TestPrepare_Creates(t *testing.T) {
	ok := hrisRow("S1", "A1")
	long := hrisRow("S2", "B2")
	long.BankAcntName = strings.Repeat("N", 51)
	nik := hrisRow("S3", strings.Repeat("9", 16))
	noName := hrisRow("S4", "D4")
	noName.Name = " "
	sys := hrisRow(strings.Repeat("S", 31), "E5")
	p := Prepare(BuildPlan([]etl.HRISEmpRow{ok, long, nik, noName, sys}, nil))
	if len(p.Creates) != 1 || p.Creates[0].NIK != "A1" {
		t.Fatalf("creates %+v", p.Creates)
	}
	for _, want := range []struct{ cat, nik, field string }{
		{CatTooLong, "B2", FieldBankAcntName}, {CatTooLong, nik.NIK, FieldNIK},
		{CatInvalid, "D4", FieldName}, {CatTooLong, "E5", FieldHRISSysID},
	} {
		if !hasItem(p, want.cat, want.nik, want.field) {
			t.Errorf("missing %v in %+v", want, p.Report)
		}
	}
	for _, it := range p.Report {
		if strings.Contains(it.Note, "NNNN") {
			t.Fatalf("note echoes value: %+v", it)
		}
	}
}

func TestPlan_ForDivision(t *testing.T) {
	a := hrisRow("S1", "A1")
	b := hrisRow("S2", "B2")
	b.Division = etl.DivJakarta
	p := BuildPlan([]etl.HRISEmpRow{a, b}, nil)
	if got := p.ForDivision(""); len(got.Creates) != 2 {
		t.Fatalf("all: %+v", got)
	}
	got := p.ForDivision(etl.DivJakarta)
	if len(got.Creates) != 1 || got.Creates[0].NIK != "B2" {
		t.Fatalf("jakarta: %+v", got)
	}
}

func TestPlan_JSONMasksEmailBirthDate(t *testing.T) {
	h := hrisRow("MGTSLO1", "A1")
	h.Email, h.BirthDate = "rahasia@example.test", day("1991-05-06")
	n := hrisRow("MGTSLO2", "B2")
	n.Email = "rahasia@example.test"
	p := BuildPlan([]etl.HRISEmpRow{h, n}, []CurrentEmp{curEmp(1, "MGTSLO1", "A1")})
	b := mustJSON(t, p)
	for _, s := range []string{"rahasia", "1991-05-06", "1990-01-02"} {
		if strings.Contains(b, s) {
			t.Fatalf("JSON leaks %q: %s", s, b)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
