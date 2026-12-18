package empsync

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/etl"
)

// Synthetic data only (no real NIK/NPWP).
const (
	npwp15  = "01.234.567.8-901.000"
	npwp15D = "012345678901000"
	npwp16  = "3201234567890001"
	ktp16   = "3201234567890002"
)

func day(s string) *time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return &t
}

func i16(v int16) *int16 { return &v }

// hrisRow is an active, fully filled HRIS row matching cur("A1").
func hrisRow(sys, nik string) etl.HRISEmpRow {
	return etl.HRISEmpRow{
		SysID: sys, NIK: nik, Name: "Nama " + nik, CompanyID: "MGT", Division: etl.DivSolo,
		DeptID: "D1", SectionID: "S1", BirthDate: day("1990-01-02"), JoinDate: day("2015-03-04"),
		StsPayroll: "1", StsBonus: "1",
	}
}

func curEmp(id int64, sys, nik string) CurrentEmp {
	return CurrentEmp{
		ID: id, HRISSysID: sys, NIK: nik, Division: etl.DivSolo, Name: "Nama " + nik,
		DeptID: "D1", SectionID: "S1", BirthDate: "1990-01-02", JoinDate: "2015-03-04",
		StsPayroll: StsPayrollActive, StsBonus: i16(1),
	}
}

func changes(p Plan, empID int64) map[string]Change {
	m := map[string]Change{}
	for _, u := range p.Updates {
		if u.EmpID == empID {
			for _, c := range u.Changes {
				m[c.Field] = c
			}
		}
	}
	return m
}

func hasItem(p Plan, cat, nik, field string) bool {
	for _, it := range p.Report {
		if it.Category == cat && it.NIK == nik && (field == "" || it.Field == field) {
			return true
		}
	}
	return false
}

func TestBuildPlan_IdenticalPair_NoUpdate(t *testing.T) {
	p := BuildPlan([]etl.HRISEmpRow{hrisRow("MGTSLO1", "A1")}, []CurrentEmp{curEmp(1, "MGTSLO1", "A1")})
	if len(p.Updates) != 0 || len(p.Creates) != 0 || len(p.Report) != 0 || p.Matched != 1 {
		t.Fatalf("plan %+v", p)
	}
}

// D-109 (8): key pe_hris_sys_id, fallback once on (NIK, division) and then link; duplicates only reported.
func TestBuildPlan_Matching(t *testing.T) {
	tests := []struct {
		name  string
		hris  []etl.HRISEmpRow
		cur   []CurrentEmp
		check func(t *testing.T, p Plan)
	}{
		{
			name: "sys_id wins over NIK (NIK changed in HRIS)",
			hris: []etl.HRISEmpRow{hrisRow("MGTSLO1", "B2")},
			cur:  []CurrentEmp{curEmp(1, "MGTSLO1", "A1")},
			check: func(t *testing.T, p Plan) {
				c := changes(p, 1)[FieldNIK]
				if c.Old != "A1" || c.New != "B2" || len(p.Creates) != 0 {
					t.Fatalf("nik change %+v plan %+v", c, p)
				}
			},
		},
		{
			name: "fallback (NIK, division) links sys_id",
			hris: []etl.HRISEmpRow{hrisRow("MGTSLO1", "A1")},
			cur:  []CurrentEmp{curEmp(1, "", "A1")},
			check: func(t *testing.T, p Plan) {
				ch := changes(p, 1)
				if len(ch) != 1 || ch[FieldHRISSysID].New != "MGTSLO1" || p.Matched != 1 {
					t.Fatalf("changes %+v", ch)
				}
			},
		},
		{
			name: "fallback does not take a sys_id already linked",
			hris: []etl.HRISEmpRow{hrisRow("MGTSLO1", "A1")},
			cur:  []CurrentEmp{curEmp(2, "", "A1"), curEmp(1, "MGTSLO1", "Z9")},
			check: func(t *testing.T, p Plan) {
				if !hasItem(p, CatSysIDClaimed, "A1", "") || len(changes(p, 2)) != 0 {
					t.Fatalf("plan %+v", p)
				}
			},
		},
		{
			name: "NIK duplicated in HRIS: reported, not used, no draft",
			hris: []etl.HRISEmpRow{hrisRow("MGTSLO1", "A1"), hrisRow("MGTSLO2", "A1")},
			cur:  []CurrentEmp{curEmp(1, "", "A1"), curEmp(3, "MGTSLO2", "X3")},
			check: func(t *testing.T, p Plan) {
				if p.Counts()[CatNIKDupHRIS] != 2 || len(p.Updates) != 0 || len(p.Creates) != 0 || p.Matched != 0 {
					t.Fatalf("plan %+v", p)
				}
				if !hasItem(p, CatNoHRISPair, "A1", "") {
					t.Fatalf("A1 should be reported without pair: %+v", p.Report)
				}
			},
		},
		{
			name: "sys_id duplicated in HRIS: reported, not used",
			hris: []etl.HRISEmpRow{hrisRow("MGTSLO1", "A1"), hrisRow("MGTSLO1", "B2")},
			cur:  []CurrentEmp{curEmp(1, "MGTSLO1", "A1")},
			check: func(t *testing.T, p Plan) {
				if p.Counts()[CatSysIDDupHRIS] != 2 || len(p.Updates) != 0 || len(p.Creates) != 0 {
					t.Fatalf("plan %+v", p)
				}
			},
		},
		{
			name: "payroll employee without HRIS row: report only",
			hris: nil,
			cur:  []CurrentEmp{curEmp(1, "MGTSLO1", "A1"), curEmp(2, "", "B2")},
			check: func(t *testing.T, p Plan) {
				if p.Counts()[CatNoHRISPair] != 2 || len(p.Updates) != 0 {
					t.Fatalf("plan %+v", p)
				}
			},
		},
		{
			name: "HRIS NIK change collides with another payroll NIK",
			hris: []etl.HRISEmpRow{hrisRow("MGTSLO1", "B2")},
			cur:  []CurrentEmp{curEmp(1, "MGTSLO1", "A1"), curEmp(2, "", "B2")},
			check: func(t *testing.T, p Plan) {
				if _, ok := changes(p, 1)[FieldNIK]; ok || !hasItem(p, CatNIKTaken, "A1", FieldNIK) {
					t.Fatalf("plan %+v", p)
				}
			},
		},
		{
			name: "division differs: reported, not changed",
			hris: []etl.HRISEmpRow{func() etl.HRISEmpRow { h := hrisRow("MGTSLO1", "A1"); h.Division = etl.DivJakarta; return h }()},
			cur:  []CurrentEmp{curEmp(1, "MGTSLO1", "A1")},
			check: func(t *testing.T, p Plan) {
				if !hasItem(p, CatDivisionDiff, "A1", "division") || len(p.Updates) != 0 {
					t.Fatalf("plan %+v", p)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { tt.check(t, BuildPlan(tt.hris, tt.cur)) })
	}
}

// D-109 (3)(8): NPWP/KTP/bank never overwritten with empty; payroll empty is filled; both filled and different
// is reported; format differences are not differences; invalid HRIS values are reported (cleanNPWP rules).
func TestBuildPlan_NoOverwriteWithEmpty(t *testing.T) {
	h := hrisRow("MGTSLO1", "A1") // NPWP/KTP/bank all empty in HRIS
	h.Name, h.Email = "  ", ""
	h.BirthDate, h.ResignDate = nil, nil
	h.StsBonus = ""
	c := curEmp(1, "MGTSLO1", "A1")
	c.NPWP, c.KTP, c.Bank, c.BankAcnt, c.BankAcntName, c.BankBranch = npwp15, ktp16, "BCA", "123", "NAMA A1", "SOLO"
	c.Email, c.ResignDate = "a1@example.test", "2026-11-30"
	p := BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{c})
	if len(p.Updates) != 0 {
		t.Fatalf("empty HRIS must not overwrite: %+v", p.Updates)
	}
	if !hasItem(p, CatResignCleared, "A1", FieldResignDate) {
		t.Fatalf("resign cleared in HRIS should be reported: %+v", p.Report)
	}
}

func TestBuildPlan_SecretColumns(t *testing.T) {
	tests := []struct {
		name       string
		hNPWP, cur string
		wantChange bool
		wantCat    string
	}{
		{"payroll empty takes HRIS", npwp15, "", true, ""},
		{"same digits other format", npwp15, npwp15D, false, ""},
		{"16-digit NPWP accepted", npwp16, "", true, ""},
		{"both filled and different: report", npwp16, npwp15, false, CatValueDiff},
		{"HRIS 14 digit: invalid", "01234567890123", "", false, CatInvalid},
		{"HRIS placeholder: invalid", "00.000.000.0-000.000", npwp15, false, CatInvalid},
		{"HRIS empty keeps payroll", "", npwp15, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := hrisRow("MGTSLO1", "A1")
			h.NPWP = tt.hNPWP
			c := curEmp(1, "MGTSLO1", "A1")
			c.NPWP = tt.cur
			p := BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{c})
			got, ok := changes(p, 1)[FieldNPWP]
			if ok != tt.wantChange {
				t.Fatalf("change %v, want %v (%+v)", ok, tt.wantChange, p)
			}
			if ok && (!got.PII || got.New != digitsOnly(tt.hNPWP)) {
				t.Fatalf("change %+v: want PII and digits only", got)
			}
			if tt.wantCat != "" && !hasItem(p, tt.wantCat, "A1", FieldNPWP) {
				t.Fatalf("missing %s: %+v", tt.wantCat, p.Report)
			}
			if tt.wantCat == "" && len(p.Report) != 0 {
				t.Fatalf("unexpected report %+v", p.Report)
			}
		})
	}
}

func TestBuildPlan_KTPAndBank(t *testing.T) {
	h := hrisRow("MGTSLO1", "A1")
	h.KTPNo, h.BankName, h.BankAcnt, h.BankAcntName, h.BankBranch = ktp16, "bca", "999", "Nama  A1", "Solo"
	c := curEmp(1, "MGTSLO1", "A1")
	c.Bank, c.BankAcnt, c.BankAcntName = "BCA", "123", "NAMA A1"
	p := BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{c})
	ch := changes(p, 1)
	if ch[FieldKTP].New != ktp16 || !ch[FieldKTP].PII || ch[FieldBankBranch].New != "Solo" {
		t.Fatalf("changes %+v", ch)
	}
	for _, f := range []string{FieldBank, FieldBankAcnt, FieldBankAcntName} {
		if _, ok := ch[f]; ok {
			t.Fatalf("%s must not be overwritten: %+v", f, ch)
		}
	}
	if !hasItem(p, CatValueDiff, "A1", FieldBankAcnt) || len(p.Report) != 1 {
		t.Fatalf("only bank_acnt differs (bank/name differ by case/space only): %+v", p.Report)
	}
	h.KTPNo = "12345"
	if p = BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{c}); !hasItem(p, CatInvalid, "A1", FieldKTP) {
		t.Fatalf("short KTP should be invalid: %+v", p.Report)
	}
}

// D-109 (8): name/dates/email follow HRIS when filled; STS_BONUS 1:1 when filled, NULL/0 never overwrites.
func TestBuildPlan_IdentityAndBonus(t *testing.T) {
	h := hrisRow("MGTSLO1", "A1")
	h.Name, h.Email, h.JoinDate, h.ResignDate, h.StsBonus = "Nama Baru", "A1@Example.test", day("2016-01-01"), day("2026-12-31"), "2"
	c := curEmp(1, "MGTSLO1", "A1")
	c.Email = "a1@example.test"
	ch := changes(BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{c}), 1)
	if ch[FieldName].New != "Nama Baru" || ch[FieldJoinDate].New != "2016-01-01" || ch[FieldResignDate].New != "2026-12-31" ||
		ch[FieldStsBonus].Old != "1" || ch[FieldStsBonus].New != "2" {
		t.Fatalf("changes %+v", ch)
	}
	if _, ok := ch[FieldEmail]; ok {
		t.Fatalf("email differs only by case: %+v", ch)
	}
	for _, sts := range []string{"", "0"} {
		h.StsBonus = sts
		if _, ok := changes(BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{c}), 1)[FieldStsBonus]; ok {
			t.Fatalf("STS_BONUS %q must not overwrite", sts)
		}
	}
	h.StsBonus = "X"
	if p := BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{c}); !hasItem(p, CatInvalid, "A1", FieldStsBonus) {
		t.Fatalf("non-numeric STS_BONUS: %+v", p.Report)
	}
}

// D-109 (4)(8): pe_sts_payroll is never changed by sync; any mismatch is only reported.
func TestBuildPlan_StsPayrollNeverChanged(t *testing.T) {
	tests := []struct {
		name    string
		hris    string
		cur     int16
		wantCat bool
	}{
		{"hm=1 pe=2 consistent", "1", StsPayrollActive, false},
		{"hm=0 pe=1 consistent", "0", StsPayrollInactive, false},
		{"hm=0 pe=2 report", "0", StsPayrollActive, true},
		{"hm=1 pe=1 report", "1", StsPayrollInactive, true},
		{"hm empty pe=2 report", "", StsPayrollActive, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := hrisRow("MGTSLO1", "A1")
			h.StsPayroll = tt.hris
			c := curEmp(1, "MGTSLO1", "A1")
			c.StsPayroll = tt.cur
			p := BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{c})
			if len(p.Updates) != 0 || len(p.Creates) != 0 {
				t.Fatalf("sts_payroll must not produce changes: %+v", p)
			}
			if got := hasItem(p, CatStatusDiff, "A1", "sts_payroll"); got != tt.wantCat {
				t.Fatalf("STATUS_DIFF %v, want %v", got, tt.wantCat)
			}
		})
	}
}

// D-109 (7): dept/section belong to payroll; a change in HRIS is reported, never written.
func TestBuildPlan_DeptSectionReportOnly(t *testing.T) {
	h := hrisRow("MGTSLO1", "A1")
	h.DeptID, h.SectionID = "D9", "S9"
	p := BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{curEmp(1, "MGTSLO1", "A1")})
	if len(p.Updates) != 0 || !hasItem(p, CatDeptChanged, "A1", "dept_id") || !hasItem(p, CatSectionChanged, "A1", "section_id") {
		t.Fatalf("plan %+v", p)
	}
	h.DeptID, h.SectionID = "", ""
	if p = BuildPlan([]etl.HRISEmpRow{h}, []CurrentEmp{curEmp(1, "MGTSLO1", "A1")}); len(p.Report) != 0 {
		t.Fatalf("empty HRIS dept is not a change: %+v", p.Report)
	}
}

// D-109 (6): active unmatched HRIS rows become drafts sts_payroll=1, orion_sub_acnt=NIK; inactive ones are skipped.
func TestBuildPlan_CreatesDraft(t *testing.T) {
	active := hrisRow("MGTSLO7", "N7")
	active.NPWP, active.KTPNo, active.BankAcnt, active.StsBonus = npwp15, ktp16, "555", "0"
	inactive := hrisRow("MGTSLO8", "N8")
	inactive.StsPayroll = "0"
	unknownDiv := hrisRow("MGTSLO9", "N9")
	unknownDiv.Division = ""
	badNPWP := hrisRow("MGTJKT1", "N1")
	badNPWP.Division, badNPWP.NPWP = etl.DivJakarta, "123"
	p := BuildPlan([]etl.HRISEmpRow{active, inactive, unknownDiv, badNPWP}, nil)
	if len(p.Creates) != 2 {
		t.Fatalf("creates %+v", p.Creates)
	}
	jkt, slo := p.Creates[0], p.Creates[1] // sorted by division
	if slo.NIK != "N7" || slo.StsPayroll != StsPayrollInactive || slo.OrionSubAcnt != "N7" || slo.NPWP != npwp15D ||
		slo.KTP != ktp16 || slo.BankAcnt != "555" || slo.StsBonus != nil || slo.JoinDate != "2015-03-04" {
		t.Fatalf("draft %+v", slo)
	}
	if jkt.NIK != "N1" || jkt.NPWP != "" || !hasItem(p, CatInvalid, "N1", FieldNPWP) {
		t.Fatalf("draft %+v report %+v", jkt, p.Report)
	}
	if !hasItem(p, CatInvalid, "N9", "division") {
		t.Fatalf("unknown division: %+v", p.Report)
	}
}

// PII never appears in the JSON form of the plan (D-17).
func TestPlan_JSONMasksPII(t *testing.T) {
	h := hrisRow("MGTSLO1", "A1")
	h.NPWP, h.KTPNo, h.BankAcnt, h.BankAcntName = npwp15, ktp16, "7654321", "Rahasia Nama"
	n := hrisRow("MGTSLO2", "B2")
	n.NPWP, n.KTPNo, n.BankAcnt, n.BankAcntName = npwp16, ktp16, "7654321", "Rahasia Nama"
	p := BuildPlan([]etl.HRISEmpRow{h, n}, []CurrentEmp{curEmp(1, "MGTSLO1", "A1")})
	if len(p.Creates) != 1 || len(changes(p, 1)) != 4 {
		t.Fatalf("plan %+v", p)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{npwp15D, npwp16, ktp16, "7654321", "Rahasia"} {
		if strings.Contains(string(b), s) {
			t.Fatalf("JSON leaks %q: %s", s, b)
		}
	}
	if !strings.Contains(string(b), `"***"`) {
		t.Fatalf("masked values missing: %s", b)
	}
}

func TestBuildPlan_SortedOutput(t *testing.T) {
	hris := []etl.HRISEmpRow{hrisRow("S3", "C3"), hrisRow("S1", "A1"), hrisRow("S2", "B2")}
	p := BuildPlan(hris, nil)
	if len(p.Creates) != 3 || p.Creates[0].NIK != "A1" || p.Creates[2].NIK != "C3" {
		t.Fatalf("creates %+v", p.Creates)
	}
}
