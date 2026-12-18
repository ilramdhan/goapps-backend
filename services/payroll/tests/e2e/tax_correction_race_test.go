package e2e

import (
	"database/sql"
	"fmt"
	"strconv"
	"testing"
	"time"

	payrollv1 "github.com/mutugading/goapps-backend/gen/payroll/v1"
	"github.com/mutugading/goapps-backend/services/payroll/internal/domain/apperr"
)

// T164 (PAY-391, review #283 1.2): koreksi status pajak mundur vs approve periode Desember yang berjalan bersamaan.
// Approve membaca InputHash dalam satu snapshot REPEATABLE READ. Sebelum 000063, koreksi hanya mengunci periode
// FOR SHARE: approve yang snapshot-nya lebih tua menunggu, lalu lanjut dan menghitung hash dari PTKP lama (cocok
// dengan run) → APPROVED dengan PTKP lama. Sesudah 000063 koreksi menaikkan pp_version, sehingga approve itu gagal
// 40001 (RUN_IN_PROGRESS) dan ulangannya CONFLICT (input berubah). Memakai karyawan ZRUNS0001 dari runHandler
// (berkas ini diurutkan sesudah run_api_test.go) dan periode Desember tahun berjalan WIB, karena fungsi koreksi
// hanya menerima valid_from tahun berjalan/lalu. Jalankan dengan -race.
func TestT164_TaxCorrectionVsApprove(t *testing.T) {
	h := runHandler(t)
	wib := time.FixedZone("WIB", 7*60*60)
	year := time.Now().In(wib).Year()
	dec := year*100 + 12
	decS := strconv.Itoa(dec)
	jan1 := fmt.Sprintf("%d-01-01", year)
	const nik = "ZRUNS0001"
	maker := ctxFor(t, userRW, permsRun...)
	checker := ctxFor(t, userBoth, permsRun...)
	hr := ctxFor(t, userRW, append(permsRW, "payroll.master.taxstatus.update")...)

	empID := ownScalar(t, `SELECT pe_id::text FROM payroll.pyr_employee WHERE pe_nik = $1 AND pe_division = 'SOLO'`, nik)
	id, err := strconv.ParseInt(empID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	// ZRUNS0001 dibuat runHandler (dipanggil di atas, jadi tes ini juga jalan sendirian) dan dipakai tes run lain:
	// status pajak dan riwayatnya dipulihkan persis seperti sebelum tes.
	origTax := ownScalar(t, `SELECT coalesce(pe_tax_id, '') FROM payroll.pyr_employee WHERE pe_id = $1`, id)
	origHist := ownScalar(t, `SELECT coalesce(json_agg(h), '[]')::text FROM payroll.pyr_employee_tax_hist h WHERE peth_employee_id = $1`, id)
	t.Cleanup(func() {
		for _, c := range []struct {
			q    string
			args []any
		}{
			{`UPDATE payroll.pyr_employee SET pe_tax_id = nullif($2, '') WHERE pe_id = $1`, []any{id, origTax}},
			{`DELETE FROM payroll.pyr_employee_tax_hist WHERE peth_employee_id = $1`, []any{id}},
			{`INSERT INTO payroll.pyr_employee_tax_hist SELECT * FROM json_populate_recordset(NULL::payroll.pyr_employee_tax_hist, $1::json)`, []any{origHist}},
		} {
			if _, err := ownDB.Exec(c.q, c.args...); err != nil {
				t.Errorf("restore %s: %v", nik, err)
			}
		}
	})
	// Sisa run/periode Desember SOLO (tes lain atau putaran gagal) dihapus run dulu: pyr_run → pyr_period FK.
	purge := []string{
		`UPDATE payroll.pyr_period SET pp_active_run_id = NULL, pp_status = 'OPEN' WHERE pp_company_id = 1 AND pp_yymm = ` + decS + ` AND pp_division = 'SOLO'`,
		`DELETE FROM payroll.pyr_run WHERE pr_company_id = 1 AND pr_yymm = ` + decS + ` AND pr_division = 'SOLO'`,
		`DELETE FROM payroll.pyr_period WHERE pp_company_id = 1 AND pp_yymm = ` + decS + ` AND pp_division = 'SOLO'`,
		`DELETE FROM payroll.pyr_att_snapshot WHERE pas_company_id = 1 AND pas_yymm = ` + decS + ` AND pas_division = 'SOLO'`,
		`DELETE FROM payroll.pyr_attd_days WHERE pad_company_id = 1 AND pad_yymm = ` + decS + ` AND pad_division = 'SOLO'`,
	}
	for _, q := range purge {
		if _, err = ownDB.Exec(q); err != nil {
			t.Fatalf("purge: %v\n%s", err, q)
		}
	}
	for _, q := range []string{
		`INSERT INTO payroll.pyr_attd_days (pad_company_id, pad_yymm, pad_division, pad_days) VALUES (1,` + decS + `,'SOLO',26)`,
		`INSERT INTO payroll.pyr_att_snapshot (pas_company_id, pas_yymm, pas_division, pas_source_batch_ids, pas_checksum, pas_locked)
		 VALUES (1,` + decS + `,'SOLO','{1}','t164',true)`,
		`INSERT INTO payroll.pyr_att_snapshot_row (pasr_snapshot_id, pasr_kind, pasr_nik, pasr_data)
		 SELECT s.pas_snapshot_id, 'REKAP', 'ZRUNS' || lpad(g::text, 4, '0'), '{"MPAR_DAY_WORK":26,"MPAR_PAY_TOT":26}'::jsonb
		 FROM payroll.pyr_att_snapshot s, generate_series(1, 3) g WHERE s.pas_checksum = 't164'`,
	} {
		if _, err = ownDB.Exec(q); err != nil {
			t.Fatalf("seed: %v\n%s", err, q)
		}
	}
	t.Cleanup(func() {
		for _, q := range purge {
			_, _ = ownDB.Exec(q)
		}
	})

	// reset: status pajak TK sejak 1 Jan, periode DRAFT dengan run ACTIVE baru (hash memuat PTKP TK).
	reset := func() {
		t.Helper()
		for _, q := range []string{
			`UPDATE payroll.pyr_employee SET pe_tax_id = 'TK' WHERE pe_id = $1`,
			`DELETE FROM payroll.pyr_employee_tax_hist WHERE peth_employee_id = $1`,
		} {
			if _, err := ownDB.Exec(q, id); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := ownDB.Exec(`INSERT INTO payroll.pyr_employee_tax_hist (peth_employee_id, peth_valid_from, peth_tax_id, peth_source)
		  VALUES ($1, $2::date, 'TK', 'BACKFILL')`, id, jan1); err != nil {
			t.Fatal(err)
		}
		st := ownScalar(t, `SELECT coalesce((SELECT pp_status::text FROM payroll.pyr_period WHERE pp_company_id = 1 AND pp_yymm = $1 AND pp_division = 'SOLO'), '')`, dec)
		if st == "APPROVED" || st == "CLOSED" {
			if _, err := h.ReopenPeriod(checker, &payrollv1.ReopenPeriodRequest{Yymm: int32(dec), Division: "SOLO", Reason: "T164 ulang uji balapan"}); err != nil {
				t.Fatalf("reopen: %v", err)
			}
		}
		if _, err := h.CreateRun(maker, &payrollv1.CreateRunRequest{Yymm: int32(dec), Division: "SOLO", CompanyId: 1,
			ProcessDate: fmt.Sprintf("%d-12-25", year), Mode: payrollv1.RunMode_RUN_MODE_COMMIT}); err != nil {
			t.Fatalf("commit: %v", err)
		}
	}
	etag := func() string {
		t.Helper()
		r, err := handler.GetEmployee(hr, &payrollv1.GetEmployeeRequest{Nik: nik, CompanyId: 1, Division: "SOLO"})
		if err != nil {
			t.Fatal(err)
		}
		return r.GetData().GetEtag()
	}
	correct := func(tag string) error {
		_, err := handler.CorrectEmployeeTaxStatus(hr, &payrollv1.CorrectEmployeeTaxStatusRequest{
			Id: id, TaxId: "K1", ValidFrom: jan1, Reason: "salah input HR, K1 sejak awal tahun", IfMatch: tag})
		return err
	}
	approve := func() error {
		_, err := h.ApprovePeriod(checker, &payrollv1.ApprovePeriodRequest{Yymm: int32(dec), Division: "SOLO"})
		return err
	}
	status := func() string {
		return ownScalar(t, `SELECT pp_status::text FROM payroll.pyr_period WHERE pp_company_id = 1 AND pp_yymm = $1 AND pp_division = 'SOLO'`, dec)
	}

	// 1. Urutan paksa: koreksi memegang kunci periode (transaksi belum commit), approve mengambil snapshot lalu
	// menunggu di lockPeriod, koreksi commit. Approve tidak boleh APPROVED dengan PTKP TK.
	reset()
	ver := ownScalar(t, `SELECT pp_version::text FROM payroll.pyr_period WHERE pp_company_id = 1 AND pp_yymm = $1 AND pp_division = 'SOLO'`, dec)
	done := make(chan error, 1)
	if err = appDB.ScopedTx(hr, func(tx *sql.Tx) error {
		if _, e := tx.Exec(`SELECT payroll.fn_correct_employee_tax($1, 'K1', $2::date, 'T164 urutan paksa')`, id, jan1); e != nil {
			return e
		}
		var corrXID string
		if e := tx.QueryRow(`SELECT pg_current_xact_id()::xid::text`).Scan(&corrXID); e != nil {
			return e
		}
		go func() { done <- approve() }()
		deadline := time.Now().Add(30 * time.Second)
		for {
			var n int
			// pg_locks (pg_stat_activity.query is hidden from other roles): approve blocked in lockPeriod waits on the
			// pyr_period tuple, then on the transaction of the correction that holds it.
			if e := ownDB.QueryRow(`SELECT count(*) FROM pg_locks w WHERE NOT w.granted AND (w.relation = 'payroll.pyr_period'::regclass
			  OR (w.locktype = 'transactionid' AND w.transactionid::text = $1))`, corrXID).Scan(&n); e != nil {
				return e
			}
			if n > 0 {
				return nil
			}
			select {
			case e := <-done:
				return fmt.Errorf("approve finished before the correction committed: %v", e)
			default:
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("approve never waited on the period lock")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err = <-done; code(t, err) != apperr.CodeRunInProgress {
		t.Fatalf("approve with a snapshot older than the correction: %v, want RUN_IN_PROGRESS (40001)", err)
	}
	if got := status(); got != "DRAFT" {
		t.Fatalf("period after stale approve = %s, want DRAFT", got)
	}
	if got := ownScalar(t, `SELECT pp_version::text FROM payroll.pyr_period WHERE pp_company_id = 1 AND pp_yymm = $1 AND pp_division = 'SOLO'`, dec); got == ver {
		t.Fatalf("pp_version not bumped by the correction (%s)", got)
	}
	// Ulangan approve melihat K1: hash berbeda dari run → CONFLICT (jalankan ulang run).
	if err = approve(); code(t, err) != apperr.CodeConflict {
		t.Fatalf("approve retry after correction: %v, want CONFLICT", err)
	}

	// 2. Balapan bebas: koreksi dan approve dimulai bersamaan, beberapa putaran. Tepat satu boleh menang:
	// approve dulu → koreksi PERIOD_CLOSED; koreksi dulu → approve CONFLICT atau RUN_IN_PROGRESS.
	for i := range 6 {
		reset()
		tag := etag()
		start := make(chan struct{})
		cerr, aerr := make(chan error, 1), make(chan error, 1)
		go func() { <-start; cerr <- correct(tag) }()
		go func() { <-start; aerr <- approve() }()
		close(start)
		ce, ae := <-cerr, <-aerr
		switch {
		case ce == nil && ae == nil:
			t.Fatalf("round %d: correction and approve both succeeded (approved with the old PTKP)", i)
		case ae == nil:
			if code(t, ce) != apperr.CodePeriodClosed || status() != "APPROVED" {
				t.Fatalf("round %d: approve won, correction = %v, status %s", i, ce, status())
			}
			if got := ownScalar(t, `SELECT pe_tax_id FROM payroll.pyr_employee WHERE pe_id = $1`, id); got != "TK" {
				t.Fatalf("round %d: approve won but tax_id = %s", i, got)
			}
		case ce == nil:
			if c := code(t, ae); (c != apperr.CodeConflict && c != apperr.CodeRunInProgress) || status() != "DRAFT" {
				t.Fatalf("round %d: correction won, approve = %v, status %s", i, ae, status())
			}
		default:
			t.Fatalf("round %d: both failed: correction %v, approve %v", i, ce, ae)
		}
	}
}
