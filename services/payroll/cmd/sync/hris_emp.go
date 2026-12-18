package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"sort"

	"github.com/mutugading/goapps-backend/services/payroll/internal/cliutil"
	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/config"
	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/oracle"
	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/postgres/empsyncdb"
)

const hrisEmpUsage = "       sync hris-emp -dsn <payroll_etl dsn> -out <laporan.json> [-company 1] [-hris-company MGT] [-division SOLO|JAKARTA] [-max-update 50] [-apply]  (HM_EMP_DATA → pyr_employee, D-109; default dry-run; Oracle PAYROLL_SYNC_ORACLE_*, kunci PAYROLL_PII_KEY/PAYROLL_PII_HMAC_KEY)"

// hrisEmp syncs the employee identity columns from MGTHRIS.HM_EMP_DATA (D-109, T183). Without -apply it only
// writes the JSON report (PII masked). Exit non-zero on failure or when -max-update is exceeded with -apply.
func hrisEmp(args []string) error {
	fs := flag.NewFlagSet("hris-emp", flag.ExitOnError)
	dsn := cliutil.SecretString(fs, "dsn", "DSN role payroll_etl", "PAYROLL_ETL_DSN")
	company := fs.Int("company", 1, "pyr_company.pco_company_id")
	hrisCo := fs.String("hris-company", "", "kode company HRIS (HMEMD_HMCOMP_COMP_ID); kosong = pyr_company.pco_code")
	division := fs.String("division", "", "SOLO atau JAKARTA (kosong = semua)")
	maxUpdate := fs.Int("max-update", empsyncdb.DefaultSyncMaxUpdate, "batas karyawan diubah+dibuat per -apply (lebih = gagal + rollback)")
	apply := fs.Bool("apply", false, "tulis perubahan (default: dry-run, hanya laporan)")
	out := fs.String("out", "", "berkas laporan JSON (wajib; NIK boleh, PII di-mask)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dsn == "" || *out == "" {
		return errors.New("-dsn (atau PAYROLL_ETL_DSN) dan -out wajib")
	}
	if *company < 1 || *company > math.MaxInt16 {
		return fmt.Errorf("-company %d di luar 1..%d", *company, math.MaxInt16)
	}
	encKey, hmacKey := os.Getenv("PAYROLL_PII_KEY"), os.Getenv("PAYROLL_PII_HMAC_KEY")
	if err := config.ValidatePIIKeys(config.EnvFromOS(), encKey, hmacKey); err != nil {
		return err
	}
	client, err := oracle.NewClient(oracleSyncFromEnv())
	if err != nil {
		return err
	}
	defer func() {
		if cerr := client.Close(); cerr != nil {
			fmt.Fprintln(os.Stderr, "close oracle:", cerr)
		}
	}()
	db, err := sql.Open("pgx", *dsn)
	if err != nil {
		return err
	}
	defer closeDB(db)
	res, err := empsyncdb.SyncHRISEmp(context.Background(), db, oracle.NewEmpSource(client), empsyncdb.SyncHRISEmpOptions{
		CompanyID:   int16(*company), //nolint:gosec // -company checked to 1..MaxInt16 above
		HRISCompany: *hrisCo, Division: *division, Apply: *apply, MaxUpdate: *maxUpdate, EncKey: encKey, HMACKey: hmacKey,
	})
	if werr := writeHRISEmpReport(*out, res); werr != nil {
		err = errors.Join(err, werr)
	}
	printHRISEmpSummary(res)
	return err
}

// writeHRISEmpReport writes the report; Plan's JSON masks every PII value (empsync.Change/Create).
func writeHRISEmpReport(path string, res empsyncdb.SyncHRISEmpResult) error {
	b, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

// printHRISEmpSummary prints counts only (never the Plan itself: Change.Old/New hold raw PII in memory).
func printHRISEmpSummary(res empsyncdb.SyncHRISEmpResult) {
	mode := "DRY-RUN"
	if res.Applied {
		mode = "APPLIED"
	}
	fmt.Printf("hris-emp %s company=%d hris=%s divisi=%q baris_hris=%d baris_payroll=%d cocok=%d update=%d draft=%d batas=%d\n",
		mode, res.CompanyID, res.HRISCompany, res.Division, res.HRISRows, res.PayrollRows, res.Plan.Matched,
		len(res.Plan.Updates), len(res.Plan.Creates), res.MaxUpdate)
	cats := make([]string, 0, len(res.Counts))
	for c := range res.Counts {
		cats = append(cats, c)
	}
	sort.Strings(cats)
	for _, c := range cats {
		fmt.Printf("  %-16s %d\n", c, res.Counts[c])
	}
}
