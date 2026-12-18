package e2e

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	payrollv1 "github.com/mutugading/goapps-backend/gen/payroll/v1"
	"github.com/mutugading/goapps-backend/services/payroll/internal/domain/apperr"
)

// Follow-up of T164 (review #283): the same retroactive tax-status correction against CLOSE of the December period.
// Close needs APPROVED, and fn_correct_employee_tax locks the period row FOR UPDATE and refuses APPROVED/CLOSED (P0001),
// so a correction can never commit between close's input check and its status change. The only way to change the tax
// status of an approved period is Reopen first; that writes the period row, so a close whose REPEATABLE READ snapshot
// predates the reopen fails 40001 in lockPeriod (RUN_IN_PROGRESS) instead of closing on a stale input hash.
// Uses ZRUNS0001 from runHandler (this file sorts after run_api_test.go) and December of the current WIB year,
// because the correction only accepts a valid_from in the current or previous tax year. Run with -race.
func TestTaxCorrectionVsClose(t *testing.T) {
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
	// ZRUNS0001 is shared with the other run tests: restore its tax status and history exactly as found.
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
		 VALUES (1,` + decS + `,'SOLO','{1}','t164close',true)`,
		`INSERT INTO payroll.pyr_att_snapshot_row (pasr_snapshot_id, pasr_kind, pasr_nik, pasr_data)
		 SELECT s.pas_snapshot_id, 'REKAP', 'ZRUNS' || lpad(g::text, 4, '0'), '{"MPAR_DAY_WORK":26,"MPAR_PAY_TOT":26}'::jsonb
		 FROM payroll.pyr_att_snapshot s, generate_series(1, 3) g WHERE s.pas_checksum = 't164close'`,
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

	status := func() string {
		return ownScalar(t, `SELECT coalesce((SELECT pp_status::text FROM payroll.pyr_period WHERE pp_company_id = 1 AND pp_yymm = $1 AND pp_division = 'SOLO'), '')`, dec)
	}
	taxID := func() string {
		return ownScalar(t, `SELECT coalesce(pe_tax_id, '') FROM payroll.pyr_employee WHERE pe_id = $1`, id)
	}
	closeP := func() error {
		_, err := h.ClosePeriod(checker, &payrollv1.ClosePeriodRequest{Yymm: int32(dec), Division: "SOLO"})
		return err
	}
	approve := func() error {
		_, err := h.ApprovePeriod(checker, &payrollv1.ApprovePeriodRequest{Yymm: int32(dec), Division: "SOLO"})
		return err
	}
	reopen := func() error {
		_, err := h.ReopenPeriod(checker, &payrollv1.ReopenPeriodRequest{Yymm: int32(dec), Division: "SOLO", Reason: "T164 ulang uji close"})
		return err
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
	// approved: status TK since 1 Jan, December COMMIT run, period APPROVED (hash holds the PTKP of TK).
	approved := func() {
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
		if st := status(); st == "APPROVED" || st == "CLOSED" {
			if err := reopen(); err != nil {
				t.Fatalf("reopen: %v", err)
			}
		}
		if _, err := h.CreateRun(maker, &payrollv1.CreateRunRequest{Yymm: int32(dec), Division: "SOLO", CompanyId: 1,
			ProcessDate: fmt.Sprintf("%d-12-25", year), Mode: payrollv1.RunMode_RUN_MODE_COMMIT}); err != nil {
			t.Fatalf("commit: %v", err)
		}
		if err := approve(); err != nil {
			t.Fatalf("approve: %v", err)
		}
		if got := status(); got != "APPROVED" {
			t.Fatalf("period = %s, want APPROVED", got)
		}
	}

	// 1. Free race, several rounds: a correction started together with close can never win. Whichever of the two
	// takes the period row first, the correction sees APPROVED (close not yet committed) or CLOSED: PERIOD_CLOSED.
	// Close always succeeds and the tax status is untouched.
	approved()
	for i := range 6 {
		tag := etag()
		start := make(chan struct{})
		cerr, kerr := make(chan error, 1), make(chan error, 1)
		go func() { <-start; cerr <- correct(tag) }()
		go func() { <-start; kerr <- closeP() }()
		close(start)
		ce, ke := <-cerr, <-kerr
		if ke != nil {
			t.Fatalf("round %d: close failed: %v (correction: %v)", i, ke, ce)
		}
		if c := code(t, ce); c != apperr.CodePeriodClosed {
			t.Fatalf("round %d: correction against APPROVED/CLOSED period = %v, want PERIOD_CLOSED", i, ce)
		}
		if got := status(); got != "CLOSED" {
			t.Fatalf("round %d: period = %s, want CLOSED", i, got)
		}
		if got := taxID(); got != "TK" {
			t.Fatalf("round %d: tax_id = %s after a refused correction, want TK", i, got)
		}
		if err := reopen(); err != nil {
			t.Fatalf("round %d: reopen: %v", i, err)
		}
		if err := approve(); err != nil {
			t.Fatalf("round %d: approve: %v", i, err)
		}
	}

	// 2. Forced order through Reopen, the only legitimate way to correct an approved period. The period row is held
	// (as a reopen in flight would), close takes its snapshot and waits in lockPeriod, then the reopen commits.
	// Close must not close on the old snapshot: RUN_IN_PROGRESS (40001), period DRAFT. After the correction (now
	// allowed on DRAFT) close is refused for the status and approve for the changed input.
	approved()
	hold, err := ownDB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback() }() //nolint:errcheck // already committed on the happy path
	if _, err = hold.Exec(`SELECT 1 FROM payroll.pyr_period WHERE pp_company_id = 1 AND pp_yymm = $1 AND pp_division = 'SOLO' FOR UPDATE`, dec); err != nil {
		t.Fatal(err)
	}
	var holdXID string
	if err = hold.QueryRow(`SELECT pg_current_xact_id()::xid::text`).Scan(&holdXID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- closeP() }()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var n int
		// pg_locks, as in TestT164_TaxCorrectionVsApprove: close waits on the period tuple, then on the holder's xid.
		if err = ownDB.QueryRow(`SELECT count(*) FROM pg_locks w WHERE NOT w.granted AND (w.relation = 'payroll.pyr_period'::regclass
		  OR (w.locktype = 'transactionid' AND w.transactionid::text = $1))`, holdXID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			break
		}
		select {
		case e := <-done:
			t.Fatalf("close finished before the reopen committed: %v", e)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("close never waited on the period lock")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Same statement as the period reopen (sqlReopen): writes the row after close's snapshot.
	if _, err = hold.Exec(`UPDATE payroll.pyr_period SET pp_status = 'DRAFT', approved_by = NULL, approved_at = NULL,
	  closed_by = NULL, closed_at = NULL, pp_reopen_reason = 'T164 close vs reopen'
	  WHERE pp_company_id = 1 AND pp_yymm = $1 AND pp_division = 'SOLO' AND pp_status = 'APPROVED'`, dec); err != nil {
		t.Fatal(err)
	}
	if err = hold.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; code(t, err) != apperr.CodeRunInProgress {
		t.Fatalf("close with a snapshot older than the reopen: %v, want RUN_IN_PROGRESS (40001)", err)
	}
	if got := status(); got != "DRAFT" {
		t.Fatalf("period after stale close = %s, want DRAFT", got)
	}
	if err = correct(etag()); err != nil {
		t.Fatalf("correction on the reopened (DRAFT) period: %v", err)
	}
	if err = closeP(); code(t, err) != apperr.CodeConflict {
		t.Fatalf("close on DRAFT after correction: %v, want CONFLICT", err)
	}
	if err = approve(); code(t, err) != apperr.CodeConflict {
		t.Fatalf("approve after correction: %v, want CONFLICT (input changed)", err)
	}
}
