package etl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mutugading/goapps-backend/services/payroll/internal/application/empsync"
	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/etl"
	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/postgres/empsyncdb"
)

// fakeHRIS is a settable empsyncdb.HRISEmpSource (no Oracle).
type fakeHRIS struct {
	rows    []etl.HRISEmpRow
	gotComp string
}

func (f *fakeHRIS) Employees(_ context.Context, comp string) ([]etl.HRISEmpRow, error) {
	f.gotComp = comp
	return f.rows, nil
}

const (
	hrisEncKey  = "test-enc-key-0123456789abcdef0123"
	hrisHMACKey = "test-hmac-key-0123456789abcdef012"
	hrisNPWP    = "012345678901000" // synthetic
	hrisKTP     = "3201234567890002"
)

func hday(s string) *time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return &d
}

func hrisEmpRow(sys, nik, div string) etl.HRISEmpRow {
	return etl.HRISEmpRow{SysID: sys, NIK: nik, Name: "Nama " + nik, CompanyID: "HRS", Division: div,
		BirthDate: hday("1990-01-02"), JoinDate: hday("2015-03-04"), StsPayroll: "1", StsBonus: "1"}
}

// hrisCompanySetup creates company HRS (own company, so the other ETL tests' employees are not touched) with
// three payroll employees: E1 linked, E2 unlinked (fallback NIK+division), E3 without an HRIS pair.
func hrisCompanySetup(t *testing.T) int16 {
	t.Helper()
	var co int16
	if err := ownDB.QueryRow(`INSERT INTO payroll.pyr_company (pco_code, pco_name) VALUES ('HRS','HRIS sync test')
		ON CONFLICT (pco_code) DO UPDATE SET pco_name = EXCLUDED.pco_name RETURNING pco_company_id`).Scan(&co); err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		fmt.Sprintf(`INSERT INTO payroll.pyr_division_ref VALUES (%d,'SOLO','Solo'),(%d,'JAKARTA','Jakarta') ON CONFLICT DO NOTHING`, co, co),
		fmt.Sprintf(`INSERT INTO payroll.pyr_employee (pe_company_id, pe_division, pe_nik, pe_nama, pe_orion_sub_acnt, pe_hris_sys_id,
			pe_birth_date, pe_date_join, pe_sts_payroll, pe_sts_bonus, pe_npwp_enc, pe_npwp_hash, pe_level)
			VALUES (%d,'SOLO','E1','Nama Lama','E1','HRSSLO1','1990-01-02','2015-03-04',2,1,
			        payroll.pgp_sym_encrypt('%s','%s'), '\x01'::bytea, 'L1')`, co, hrisNPWP, hrisEncKey),
		fmt.Sprintf(`INSERT INTO payroll.pyr_employee (pe_company_id, pe_division, pe_nik, pe_nama, pe_orion_sub_acnt,
			pe_birth_date, pe_date_join, pe_sts_payroll, pe_sts_bonus)
			VALUES (%d,'SOLO','E2','Nama E2','E2','1990-01-02','2015-03-04',2,1)`, co),
		fmt.Sprintf(`INSERT INTO payroll.pyr_employee (pe_company_id, pe_division, pe_nik, pe_nama, pe_orion_sub_acnt, pe_sts_payroll)
			VALUES (%d,'JAKARTA','E3','Nama E3','E3',2)`, co),
	}
	for _, q := range stmts {
		if _, err := ownDB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return co
}

func hrisSource() *fakeHRIS {
	e1 := hrisEmpRow("HRSSLO1", "E1", etl.DivSolo)
	e1.Name = "Nama Baru"                                 // name follows HRIS
	e1.NPWP = ""                                          // empty HRIS NPWP never overwrites (D-109 (3))
	e1.KTPNo, e1.BankAcnt = hrisKTP, "7654321"            // payroll empty → filled, encrypted
	e1.BankName, e1.BankAcntName = "BANK UJI", "Nama Rek" // plain / bank_acnt_name
	e2 := hrisEmpRow("HRSSLO2", "E2", etl.DivSolo)        // fallback match → pe_hris_sys_id filled
	e2.StsBonus = "2"
	n1 := hrisEmpRow("HRSSLO9", "N1", etl.DivSolo) // active, no pair → draft
	n1.NPWP = "01.234.567.8-901.001"
	other := hrisEmpRow("XXX1", "Z1", etl.DivSolo) // other HRIS company: ignored
	other.CompanyID = "XXX"
	return &fakeHRIS{rows: []etl.HRISEmpRow{e1, e2, n1, other}}
}

func hrisOpts(co int16) empsyncdb.SyncHRISEmpOptions {
	return empsyncdb.SyncHRISEmpOptions{CompanyID: co, EncKey: hrisEncKey, HMACKey: hrisHMACKey}
}

func hrisSnap(t *testing.T, co int16) string {
	return scalar(t, fmt.Sprintf(`SELECT md5(string_agg(pe_id||pe_nik||pe_nama||coalesce(pe_hris_sys_id,'')||pe_version||coalesce(pe_sts_bonus::text,'')
		||coalesce(encode(pe_ktp_enc,'hex'),'')||coalesce(encode(pe_npwp_enc,'hex'),''), ',' ORDER BY pe_id))
		FROM payroll.pyr_employee WHERE pe_company_id = %d`, co))
}

func TestSyncHRISEmp(t *testing.T) {
	ctx := context.Background()
	co := hrisCompanySetup(t)
	src := hrisSource()

	// Dry-run: plan only, DB unchanged, company mapped to its HRIS code.
	before := hrisSnap(t, co)
	res, err := empsyncdb.SyncHRISEmp(ctx, etlDB, src, hrisOpts(co))
	if err != nil {
		t.Fatal(err)
	}
	if src.gotComp != "HRS" || res.HRISRows != 3 || res.PayrollRows != 3 || res.Applied {
		t.Fatalf("dry-run: comp %q res %+v", src.gotComp, res)
	}
	if len(res.Plan.Updates) != 2 || len(res.Plan.Creates) != 1 || res.Counts[empsync.CatNoHRISPair] != 1 {
		t.Fatalf("dry-run plan: %+v", res.Plan)
	}
	if hrisSnap(t, co) != before {
		t.Fatal("dry-run mengubah DB")
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{hrisKTP, "7654321", "Nama Rek", "012345678901001"} {
		if strings.Contains(string(b), s) {
			t.Fatalf("laporan membocorkan PII %q", s)
		}
	}

	// -max-update rejects and rolls back.
	o := hrisOpts(co)
	o.Apply, o.MaxUpdate = true, 2
	if _, err = empsyncdb.SyncHRISEmp(ctx, etlDB, src, o); !errors.Is(err, empsyncdb.ErrSyncMaxUpdate) {
		t.Fatalf("max-update: %v", err)
	}
	if hrisSnap(t, co) != before {
		t.Fatal("max-update: DB berubah")
	}

	// Apply.
	o.MaxUpdate = 0
	res, err = empsyncdb.SyncHRISEmp(ctx, etlDB, src, o)
	if err != nil || !res.Applied {
		t.Fatalf("apply: %v %+v", err, res)
	}
	checks := map[string]string{
		// E1: name from HRIS, NPWP kept (HRIS empty), KTP/rek filled encrypted, version+1, SYNC_HRIS, level untouched.
		fmt.Sprintf(`SELECT pe_nama||'|'||payroll.pgp_sym_decrypt(pe_npwp_enc,'%s')||'|'||encode(pe_npwp_hash,'hex')||'|'||payroll.pgp_sym_decrypt(pe_ktp_enc,'%s')
			||'|'||payroll.pgp_sym_decrypt(pe_bank_acnt_enc,'%s')||'|'||pe_bank||'|'||pe_bank_acnt_name||'|'||pe_version||'|'||updated_by||'|'||pe_level
			FROM payroll.pyr_employee WHERE pe_company_id=%d AND pe_nik='E1'`, hrisEncKey, hrisEncKey, hrisEncKey, co): "Nama Baru|" + hrisNPWP + "|01|" + hrisKTP + "|7654321|BANK UJI|Nama Rek|2|SYNC_HRIS|L1",
		// E2: linked via fallback, sts_bonus 1:1, sts_payroll untouched.
		fmt.Sprintf(`SELECT pe_hris_sys_id||'|'||pe_sts_bonus||'|'||pe_sts_payroll FROM payroll.pyr_employee WHERE pe_company_id=%d AND pe_nik='E2'`, co): "HRSSLO2|2|2",
		// N1: draft sts_payroll=1, orion_sub_acnt=NIK, level/tax NULL, NPWP digits + hash, nik_hist HRIS.
		fmt.Sprintf(`SELECT pe_sts_payroll||'|'||pe_orion_sub_acnt||'|'||(pe_level IS NULL)||'|'||(pe_tax_id IS NULL)||'|'||payroll.pgp_sym_decrypt(pe_npwp_enc,'%s')
			||'|'||(pe_npwp_hash IS NOT NULL)||'|'||created_by||'|'||pe_hris_sys_id FROM payroll.pyr_employee WHERE pe_company_id=%d AND pe_nik='N1'`, hrisEncKey, co): "1|N1|true|true|012345678901001|true|SYNC_HRIS|HRSSLO9",
		fmt.Sprintf(`SELECT penh_source||'|'||penh_valid_from FROM payroll.pyr_employee_nik_hist h JOIN payroll.pyr_employee e ON e.pe_id=h.penh_employee_id
			WHERE e.pe_company_id=%d AND e.pe_nik='N1'`, co): "HRIS|2015-03-04",
		fmt.Sprintf(`SELECT count(*)::text FROM payroll.pyr_employee_component WHERE pec_company_id=%d`, co): "0",
		// Audit: one row per changed/created employee, PII masked.
		fmt.Sprintf(`SELECT string_agg(pal_action, ',' ORDER BY pal_action) FROM payroll.pyr_audit_log WHERE pal_company_id=%d AND pal_action LIKE 'ETL_HRIS_EMP_%%'`, co): "ETL_HRIS_EMP_CREATE,ETL_HRIS_EMP_UPDATE,ETL_HRIS_EMP_UPDATE",
		fmt.Sprintf(`SELECT (count(*) FILTER (WHERE pal_after::text LIKE '%%%s%%' OR pal_after::text LIKE '%%7654321%%' OR pal_after::text LIKE '%%012345678901001%%'))::text
			FROM payroll.pyr_audit_log WHERE pal_company_id=%d`, hrisKTP, co): "0",
	}
	for q, want := range checks {
		if got := scalar(t, q); got != want {
			t.Errorf("%s\n got %q want %q", q, got, want)
		}
	}

	// Idempotent: the second run changes nothing.
	after := hrisSnap(t, co)
	res, err = empsyncdb.SyncHRISEmp(ctx, etlDB, src, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Plan.Updates) != 0 || len(res.Plan.Creates) != 0 || hrisSnap(t, co) != after {
		t.Fatalf("run kedua tidak idempoten: %+v", res.Plan)
	}
	if got := scalar(t, fmt.Sprintf(`SELECT count(*)::text FROM payroll.pyr_audit_log WHERE pal_company_id=%d AND pal_action LIKE 'ETL_HRIS_EMP_%%'`, co)); got != "3" {
		t.Fatalf("audit run kedua: %s", got)
	}

	// HRIS NPWP filled and different → reported, not overwritten; NIK change held (D-110).
	src.rows[0].NPWP = "01.234.567.8-901.009"
	src.rows[0].NIK = "E1NEW"
	res, err = empsyncdb.SyncHRISEmp(ctx, etlDB, src, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts[empsync.CatValueDiff] != 1 || res.Counts[empsync.CatNIKHeld] != 1 || len(res.Plan.Updates) != 0 || hrisSnap(t, co) != after {
		t.Fatalf("npwp/nik: %+v", res)
	}
}
