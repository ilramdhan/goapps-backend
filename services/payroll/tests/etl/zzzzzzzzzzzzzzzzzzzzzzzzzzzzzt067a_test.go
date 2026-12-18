package etl

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/etl"
)

// T067a (D-86 (2)): attachments removed in Oracle are deleted by `sync employees` when they are ETL-owned; rows
// written through the application survive; above the cap the load rolls back unless AllowPrune; audited as a count.
func TestETL_EmployeeComponentPrune(t *testing.T) {
	ctx := context.Background()
	src := etl.PSVDir{Dir: "testdata"}
	if _, err := etl.Run(ctx, etlDB, src, etl.Options{CompanyID: 1, ValidFrom: 202001}); err != nil {
		t.Fatal(err)
	}
	o := etl.EmployeeOptions{CompanyID: 1, EncKey: "test-enc-key-0123456789abcdef0123", HMACKey: "test-hmac-key-0123456789abcdef012"}
	if _, err := etl.RunEmployees(ctx, etlDB, src, o); err != nil {
		t.Fatal(err)
	}
	// Three distinct SOLO components 1002 does not have (the spool gives 1002 only Tunjangan/1; other tests add map rows).
	sys := strings.Split(scalar(t, `SELECT string_agg(s::text, ',') FROM (SELECT DISTINCT pclm_sysid s FROM payroll.pyr_component_legacy_map
	  WHERE pclm_company_id=1 AND pclm_legacy_division='SOLO' AND pclm_sysid NOT IN
	    (SELECT pec_component_sysid FROM payroll.pyr_employee_component WHERE pec_company_id=1 AND pec_nik='1002' AND pec_division='SOLO')
	  ORDER BY 1 LIMIT 3) x`), ",")
	if len(sys) != 3 {
		t.Fatalf("butuh 3 sysid SOLO, dapat %v", sys)
	}
	put := func(sysid, by string) {
		t.Helper()
		if _, err := ownDB.Exec(`INSERT INTO payroll.pyr_employee_component (pec_company_id, pec_nik, pec_division, pec_component_sysid,
		  pec_sts, pec_tax, pec_amount, pec_frz_flag, pec_source, updated_by, updated_at)
		  VALUES (1,'1002','SOLO',$1,'F',2,123,2,'MANUAL',NULLIF($2,'-'),now())
		  ON CONFLICT (pec_company_id, pec_nik, pec_division, pec_component_sysid) DO UPDATE SET updated_by=EXCLUDED.updated_by`, sysid, by); err != nil {
			t.Fatal(err)
		}
	}
	count := func(sysid string) string {
		return scalar(t, `SELECT count(*) FROM payroll.pyr_employee_component WHERE pec_nik='1002' AND pec_division='SOLO' AND pec_component_sysid=`+sysid)
	}
	audits := func() (int, int) { // rows, Σ deleted
		v := strings.Split(scalar(t, `SELECT count(*)||'/'||coalesce(sum((pal_after->>'deleted')::int),0) FROM payroll.pyr_audit_log WHERE pal_action='ETL_PRUNE_COMPNT_EMP'`), "/")
		n, err1 := strconv.Atoi(v[0])
		d, err2 := strconv.Atoi(v[1])
		if err1 != nil || err2 != nil {
			t.Fatal(v)
		}
		return n, d
	}
	rows0, del0 := audits()

	// Policy: payroll_etl cannot delete an application row even directly.
	put(sys[2], "user-42")
	t.Cleanup(func() {
		_, _ = ownDB.Exec(`DELETE FROM payroll.pyr_employee_component WHERE pec_nik='1002' AND pec_division='SOLO' AND pec_component_sysid = ANY(string_to_array($1, ',')::bigint[])`, strings.Join(sys, ",")) //nolint:errcheck // cleanup
	})
	if res, err := etlDB.Exec(`DELETE FROM payroll.pyr_employee_component WHERE pec_nik='1002' AND pec_component_sysid=` + sys[2]); err != nil {
		t.Fatal(err)
	} else if n, _ := res.RowsAffected(); n != 0 {
		t.Fatalf("policy p_etl_del menghapus %d baris aplikasi", n)
	}

	t.Run("threshold rolls back", func(t *testing.T) {
		put(sys[0], "ETL")
		put(sys[1], "-") // NULL = insert ETL sebelum T067a
		lim := o
		lim.MaxPrune = 1
		_, err := etl.RunEmployees(ctx, etlDB, src, lim)
		if err == nil || !strings.Contains(err.Error(), "-allow-prune") {
			t.Fatalf("di atas ambang harus gagal, err=%v", err)
		}
		if count(sys[0]) != "1" || count(sys[1]) != "1" {
			t.Fatal("gagal ambang harus rollback (baris basi tetap ada)")
		}
		lim.AllowPrune = true
		reps, err := etl.RunEmployees(ctx, etlDB, src, lim)
		if err != nil {
			t.Fatal(err)
		}
		if count(sys[0]) != "0" || count(sys[1]) != "0" {
			t.Fatal("-allow-prune tidak menghapus baris basi")
		}
		var warned bool
		for _, r := range reps {
			for _, w := range r.Warnings {
				warned = warned || strings.Contains(w, "2 baris attachment ETL dihapus")
			}
		}
		if !warned {
			t.Error("laporan tidak menyebut jumlah baris yang dihapus")
		}
	})

	t.Run("default cap, manual intact, idempotent", func(t *testing.T) {
		put(sys[0], "ETL")
		if _, err := etl.RunEmployees(ctx, etlDB, src, o); err != nil {
			t.Fatal(err)
		}
		if count(sys[0]) != "0" {
			t.Error("baris basi ETL tidak dihapus")
		}
		if count(sys[2]) != "1" {
			t.Error("baris dari aplikasi ikut terhapus")
		}
		mid, _ := audits()
		if _, err := etl.RunEmployees(ctx, etlDB, src, o); err != nil {
			t.Fatal(err)
		}
		if n, _ := audits(); n != mid {
			t.Errorf("run ulang tanpa baris basi menulis audit lagi: %d → %d", mid, n)
		}
		if n := scalar(t, `SELECT count(*) FROM payroll.pyr_employee_component WHERE pec_nik='1001' AND pec_division='SOLO'`); n != "2" {
			t.Errorf("attachment sumber 1001 = %s, want 2", n)
		}
		if n := scalar(t, `SELECT count(*) FROM payroll.pyr_employee_component WHERE coalesce(updated_by,'') <> 'ETL' AND pec_nik IN ('1001','2001')`); n != "0" {
			t.Errorf("baris sumber tidak ber-updated_by ETL: %s", n)
		}
	})
	if n := scalar(t, `SELECT count(*) FROM payroll.pyr_audit_log WHERE pal_action='ETL_PRUNE_COMPNT_EMP' AND pal_after->>'sample' LIKE '1002/%'`); n == "0" {
		t.Error("audit prune tanpa sampel nik/sysid")
	}
	// one audit row per prune (SOLO twice), counts only: 2 + 1 rows deleted
	if n, d := audits(); n-rows0 != 2 || d-del0 != 3 {
		t.Errorf("audit ETL_PRUNE_COMPNT_EMP +%d baris / +%d terhapus, want +2/+3", n-rows0, d-del0)
	}
	t.Run("dry reports without writing (T067b N1)", func(t *testing.T) {
		put(sys[0], "ETL")
		put(sys[1], "-")
		dry := o
		dry.Dry, dry.MaxPrune = true, 1 // over the cap: a real run would fail, dry reports
		rowsBefore, _ := audits()
		reps, err := etl.RunEmployees(ctx, etlDB, src, dry)
		if err != nil {
			t.Fatalf("dry tidak boleh gagal di atas ambang: %v", err)
		}
		if count(sys[0]) != "1" || count(sys[1]) != "1" {
			t.Fatal("dry menghapus baris (harus rollback)")
		}
		if n, _ := audits(); n != rowsBefore {
			t.Errorf("dry menulis audit: %d → %d", rowsBefore, n)
		}
		var listed, noted bool
		for _, r := range reps {
			for _, w := range r.Warnings {
				listed = listed || (strings.Contains(w, "DRY: akan gagal tanpa -allow-prune") && strings.Contains(w, "1002/"+sys[0]))
				noted = noted || strings.Contains(w, "DRY: tidak ada perubahan")
			}
		}
		if !listed || !noted {
			t.Errorf("laporan dry tidak lengkap (listed=%v noted=%v)", listed, noted)
		}
		if _, err := etl.RunEmployees(ctx, etlDB, src, o); err != nil { // real run restores the clean state
			t.Fatal(err)
		}
		if count(sys[0]) != "0" || count(sys[1]) != "0" {
			t.Fatal("run nyata sesudah dry tidak menghapus baris basi")
		}
	})
	t.Run("employee losing every attachment fails", func(t *testing.T) {
		dir := psvWithoutCompNIK(t, "1002")
		if _, err := etl.RunEmployees(ctx, etlDB, etl.PSVDir{Dir: dir}, o); err == nil || !strings.Contains(err.Error(), "kehilangan semua attachment") {
			t.Fatalf("NIK tanpa baris sumber harus gagal, err=%v", err)
		}
		if n := scalar(t, `SELECT count(*) FROM payroll.pyr_employee_component WHERE pec_nik='1002' AND pec_division='SOLO' AND updated_by='ETL'`); n != "1" {
			t.Errorf("rollback: attachment ETL 1002 = %s, want 1", n)
		}
	})
}

// psvWithoutCompNIK copies testdata without the MGT_PAYROLL_COMPNT_EMP rows of nik (employee row kept).
func psvWithoutCompNIK(t *testing.T, nik string) string {
	t.Helper()
	dir := t.TempDir()
	ents, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		b, rerr := os.ReadFile(filepath.Join("testdata", e.Name()))
		if rerr != nil {
			t.Fatal(rerr)
		}
		if strings.EqualFold(e.Name(), "MGT_PAYROLL_COMPNT_EMP.psv") {
			var keep []string
			for _, l := range strings.Split(string(b), "\n") {
				if !strings.HasPrefix(l, nik+"|") {
					keep = append(keep, l)
				}
			}
			b = []byte(strings.Join(keep, "\n"))
		}
		if werr := os.WriteFile(filepath.Join(dir, e.Name()), b, 0o600); werr != nil {
			t.Fatal(werr)
		}
	}
	return dir
}
