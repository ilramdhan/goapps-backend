package etl

import (
	"context"
	"errors"
	"testing"

	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/etl"
)

// acceptAll lets fixtures that contain exceptions on purpose commit (test only; the CLI never passes it).
func acceptAll([]string) error { return nil }

const glP74 = "komponen POTONGAN 74 (JAKARTA) tanpa peta sysid di pyr_component_legacy_map"

// T028i2c / D-114 (3a): 4 P74 JAKARTA exceptions commit with the guard; any other exception rolls the whole load back,
// with or without the guard, and nothing of that load is kept.
func TestETL_GlSetupGuard(t *testing.T) {
	ctx := context.Background()
	if _, err := etl.Run(ctx, etlDB, etl.PSVDir{Dir: "testdata"}, etl.Options{CompanyID: 1, ValidFrom: 202001}); err != nil {
		t.Fatal(err)
	}
	clean := func() {
		if _, err := ownDB.Exec(`DELETE FROM payroll.pyr_gl_setup WHERE pgs_company_id=1 AND pgs_gl_group LIKE 'I2C-%'`); err != nil {
			t.Fatal(err)
		}
	}
	clean()
	t.Cleanup(clean)
	p74 := func(grp string) string {
		return glRow(grp, "74", "Potongan", "", "403000-403008", "", "", "C", "Subsidi Beras", "GAJI", "JAKARTA")
	}
	base := []string{
		glRow("I2C-Ok", "", "Salary Payables", "", "205012", "205012", "", "C", "Salary Payables", "GAJI", "SOLO"),
		p74("Staff HO"), p74("Driver HO"), p74("Solo Asmen"), p74("Staff Bandung"),
	}
	guard := etl.ExceptionGuard{Count: 4, Message: glP74}.Check
	loaded := func() string {
		return scalar(t, `SELECT count(*) FROM payroll.pyr_gl_setup WHERE pgs_company_id=1 AND pgs_gl_group='I2C-Ok'`)
	}

	// Tanpa guard: 4 exception -> rollback, baris sah pun tidak tersimpan.
	dir := writePSV(t, "MGT_PAYROLL_SETUP", glHdr, base...)
	rep, err := etl.RunGlSetup(ctx, etlDB, dir, etl.GlSetupOptions{CompanyID: 1, ExpectRows: 5})
	if !errors.Is(err, etl.ErrGlSetupExceptions) || len(rep.Exceptions) != 4 {
		t.Fatalf("tanpa guard: err=%v exc=%v", err, rep.Exceptions)
	}
	if got := loaded(); got != "0" {
		t.Fatalf("tanpa guard harus rollback, I2C-Ok=%s", got)
	}

	// Exception lain (akun kosong) + guard P74: tetap rollback.
	bad := append(append([]string{}, base...), glRow("I2C-NoAcct", "1", "Tunjangan", "", "", "", "", "D", "Tanpa akun", "GAJI", "SOLO"))
	dir = writePSV(t, "MGT_PAYROLL_SETUP", glHdr, bad...)
	rep, err = etl.RunGlSetup(ctx, etlDB, dir, etl.GlSetupOptions{CompanyID: 1, ExpectRows: 6, AcceptExceptions: guard})
	if !errors.Is(err, etl.ErrGlSetupExceptions) || len(rep.Exceptions) != 5 {
		t.Fatalf("exception lain: err=%v exc=%v", err, rep.Exceptions)
	}
	if got := loaded(); got != "0" {
		t.Fatalf("exception lain harus rollback, I2C-Ok=%s", got)
	}

	// Tepat 4 P74 + guard: commit, baris sah dimuat, P74 tidak.
	dir = writePSV(t, "MGT_PAYROLL_SETUP", glHdr, base...)
	rep, err = etl.RunGlSetup(ctx, etlDB, dir, etl.GlSetupOptions{CompanyID: 1, ExpectRows: 5, AcceptExceptions: guard})
	if err != nil || len(rep.Exceptions) != 4 || rep.DstRows != 1 || !rep.OK() {
		t.Fatalf("guard P74: err=%v dst=%d exc=%v", err, rep.DstRows, rep.Exceptions)
	}
	if got := loaded(); got != "1" {
		t.Fatalf("guard P74 harus commit, I2C-Ok=%s", got)
	}
	if got := scalar(t, `SELECT count(*) FROM payroll.pyr_gl_setup WHERE pgs_company_id=1 AND pgs_account_main='403000'`); got != "0" {
		t.Fatalf("baris P74 ikut dimuat: %s", got)
	}
}
