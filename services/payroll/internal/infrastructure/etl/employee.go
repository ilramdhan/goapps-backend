package etl

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/postgres"
)

// EmployeeOptions controls one employee + attachment load (T009b, 08§2, 13§3).
type EmployeeOptions struct {
	CompanyID   int16
	Divisions   []string // default SOLO, JAKARTA (08§2: hanya dua divisi ini)
	EncKey      string   // PAYROLL_PII_KEY (D-17): bind parameter only
	HMACKey     string   // PAYROLL_PII_HMAC_KEY
	ExpectEmp   int      // 0 = tidak dicek; produksi 2.860 sebelum filter divisi
	ExpectCompE int      // 0 = tidak dicek; produksi 117.827
	// MaxPrune caps the stale ETL attachment rows deleted per division (T067a, D-86 (2)); 0 = DefaultMaxPrune.
	// Above it the load fails and rolls back (truncated spool?) unless AllowPrune (-allow-prune).
	MaxPrune   int
	AllowPrune bool
	// Dry runs the whole load (upsert + prune) in a transaction that is rolled back (T067b, N1): nothing is written, a
	// prune over the cap or wiping an employee is reported as a warning instead of failing. Report-only mode for stale rows.
	Dry bool
}

// DefaultMaxPrune is the per-division cap on stale attachment rows deleted without -allow-prune (gladi T067: 16 in SOLO).
const DefaultMaxPrune = 50

var defaultDivisions = []string{DivSolo, DivJakarta}

// parseDate accepts ISO (2006-01-02, optionally with time) and Oracle DD-MON-YY(YY); "" stays "" (NULL).
func parseDate(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if len(s) > 10 && (s[10] == ' ' || s[10] == 'T') {
		s = s[:10]
	}
	for _, layout := range []string{"2006-01-02", "02-Jan-2006", "02-Jan-06"} {
		if t, err := time.Parse(layout, titleMon(s)); err == nil {
			return t.Format("2006-01-02"), nil
		}
	}
	return "", errors.New("tanggal tidak valid")
}

// titleMon turns "05-JAN-24" into "05-Jan-24" so time.Parse accepts Oracle's upper-case month.
func titleMon(s string) string {
	if len(s) >= 6 && s[2] == '-' && s[5] == '-' {
		return s[:3] + s[3:4] + strings.ToLower(s[4:6]) + s[6:]
	}
	return s
}

// birthFromPassword parses legacy PE_PASSWORD DDMMYYYY (08§2); ok=false when not a valid date.
func birthFromPassword(pw string) (string, bool) {
	if len(pw) != 8 {
		return "", false
	}
	t, err := time.Parse("02012006", pw)
	if err != nil {
		return "", false
	}
	return t.Format("2006-01-02"), true
}

// SubTable returns the rows whose column col equals one of vals (case-insensitive) as a new Table.
func (t *Table) SubTable(col string, vals ...string) (*Table, error) {
	ci, err := t.Col(col)
	if err != nil {
		return nil, err
	}
	out := &Table{Name: t.Name, Cols: t.Cols}
	for _, r := range t.Rows {
		for _, v := range vals {
			if strings.EqualFold(r[ci], v) {
				out.Rows = append(out.Rows, r)
				break
			}
		}
	}
	return out, nil
}

// EmpKey identifies a loaded employee (NIK within a division).
type EmpKey struct{ nik, div string }

// LoadEmployees fills pyr_employee + pyr_employee_nik_hist (PAYROLL_NIK) for one division's rows.
// PII is encrypted in SQL (pgcrypto) with keys passed as bind parameters (D-17); PE_PASSWORD, photo
// links and address are not migrated. hris maps NIK → HMEMD_SYS_ID (nil = unmatched warning for all).
func LoadEmployees(ctx context.Context, tx *sql.Tx, src *Table, division string, hris map[string]string, o EmployeeOptions) (TableReport, map[EmpKey]bool, error) {
	rep := TableReport{Table: fmt.Sprintf("%s[%s]", TableEmployee, division), SrcRows: len(src.Rows), Checksum: src.Checksum()}
	loaded := map[EmpKey]bool{}
	idx, err := bindCols(src, employeeCols)
	if err != nil {
		return rep, nil, err
	}
	pwIdx := -1 // PE_PASSWORD is read only to derive a missing birth date, never stored
	if i, perr := src.Col("PE_PASSWORD"); perr == nil {
		pwIdx = i
	}
	stmt, err := tx.PrepareContext(ctx, upsertEmployeeSQL)
	if err != nil {
		return rep, nil, err
	}
	defer closeQuiet(stmt)

	for i, r := range src.Rows {
		c := func(n string) string { return r[idx[n]] }
		nik := c("PE_NIK")
		where := fmt.Sprintf("%s/%s (baris %d)", nik, division, i+2)
		if nik == "" || c("PE_NAMA") == "" {
			rep.Exceptions = append(rep.Exceptions, where+": NIK/nama kosong")
			continue
		}
		dates, warns, err := employeeDates(c, r, pwIdx)
		if err != nil {
			return rep, nil, fmt.Errorf("%s: %w", where, err)
		}
		sys, w := hrisSysID(hris, nik)
		npwp, wn := cleanNPWP(c("PE_NPWP"))
		for _, w := range append(warns, w, wn) {
			if w != "" {
				rep.Warnings = append(rep.Warnings, where+": "+w)
			}
		}
		var id int64
		if err = stmt.QueryRowContext(ctx, employeeArgs(o, division, c, npwp, dates, sys)...).Scan(&id); err != nil {
			return rep, nil, fmt.Errorf("%s: %w", where, scrub(err))
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO payroll.pyr_employee_nik_hist (penh_employee_id, penh_nik, penh_valid_from, penh_source)
VALUES ($1,$2,COALESCE($3::date,'2000-01-01'),'PAYROLL_NIK') ON CONFLICT DO NOTHING`, id, nik, nullable(dates[0])); err != nil {
			return rep, nil, fmt.Errorf("%s: nik_hist: %w", where, err)
		}
		if loaded[EmpKey{nik, division}] {
			return rep, nil, fmt.Errorf("%s: NIK ganda di sumber", where)
		}
		loaded[EmpKey{nik, division}] = true
	}
	// T033h: reconcile what THIS run loaded, not count(*) of the table (an employee created in the app would
	// otherwise fail every later ETL, and a duplicate could hide a missing row).
	rep.DstRows = len(loaded)
	return rep, loaded, nil
}

// cleanNPWP returns the NPWP to store, or "" (NULL, no hash) with a warning when it is not 15/16 digits or one
// repeated digit (placeholder such as 00.000.000.0-000.000): a shared hash would merge the YTD of unrelated
// employees (review #283 #6, D-73 (4)). The warning never echoes the value (PII, D-17).
func cleanNPWP(s string) (string, string) {
	var d strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			d.WriteRune(r)
		}
	}
	digits := d.String()
	if digits == "" {
		return "", ""
	}
	if n := len(digits); n != 15 && n != 16 {
		return "", fmt.Sprintf("NPWP %d digit (bukan 15/16): disimpan NULL", len(digits))
	}
	if strings.Count(digits, digits[:1]) == len(digits) {
		return "", "NPWP placeholder (satu digit berulang): disimpan NULL"
	}
	return s, ""
}

// hrisSysID resolves HMEMD_SYS_ID for a NIK; a warning (13§3.5) when HRIS was provided but has no match.
func hrisSysID(hris map[string]string, nik string) (any, string) {
	if hris == nil {
		return nil, ""
	}
	if v := hris[nik]; v != "" {
		return v, ""
	}
	return nil, "tidak ada HMEMD_SYS_ID di HRIS (13§3.5)"
}

var employeeCols = []string{"PE_NIK", "PE_NAMA", "PE_EMAIL_ADDR", "PE_DEPT_ID", "PE_DEPT", "PE_SECTION_ID", "PE_SECTION",
	"PE_DATE_JOIN", "PE_SEX", "PE_MARRIED_STS", "PE_BIRTH_DATE", "PE_BIRTH_PLACE", "PE_RELIGION", "PE_GRADE", "PE_TAX_ID",
	"PE_STS_EMP", "PE_DESIGNATION_ID", "PE_DESIGNATION", "PE_BANK", "PE_BANK_ACNT", "PE_BANK_ACNT_NAME", "PE_BANK_BRANCH",
	"PE_RESIGN_DATE", "PE_LEVEL", "PE_NPWP", "PE_STS_PAYROLL", "PE_STS_BONUS", "PE_KTP", "PE_CUTI_TAHUNAN", "PE_ID_MESIN", "PE_SUB_ACNT"}

// bindCols maps each required column name to its index or fails naming the missing one.
func bindCols(t *Table, names []string) (map[string]int, error) {
	idx := make(map[string]int, len(names))
	for _, n := range names {
		i, err := t.Col(n)
		if err != nil {
			return nil, err
		}
		idx[n] = i
	}
	return idx, nil
}

// employeeDates returns [join, resign, birth] (""=NULL). A missing birth date falls back to
// PE_PASSWORD DDMMYYYY (08§2); failures become warnings for HR, not errors.
func employeeDates(c func(string) string, r []string, pwIdx int) ([3]string, []string, error) {
	var d [3]string
	var warns []string
	var err error
	for j, n := range []string{"PE_DATE_JOIN", "PE_RESIGN_DATE", "PE_BIRTH_DATE"} {
		if d[j], err = parseDate(c(n)); err != nil {
			return d, nil, fmt.Errorf("%s: %w", n, err)
		}
	}
	if d[2] == "" && pwIdx >= 0 {
		if b, ok := birthFromPassword(r[pwIdx]); ok {
			d[2] = b
		} else if r[pwIdx] != "" {
			warns = append(warns, "tanggal lahir kosong dan PE_PASSWORD bukan DDMMYYYY valid")
		}
	}
	if d[2] == "" {
		warns = append(warns, "tanggal lahir kosong")
	}
	return d, warns, nil
}

// employeeArgs builds the bind list of upsertEmployeeSQL ($1 = encryption key, never logged).
func employeeArgs(o EmployeeOptions, division string, c func(string) string, npwp string, dates [3]string, sys any) []any {
	sub := c("PE_SUB_ACNT")
	if sub == "" {
		sub = c("PE_NIK")
	}
	var hash any
	if h := postgres.NPWPHash([]byte(o.HMACKey), npwp); h != nil {
		hash = h
	}
	stsPayroll := c("PE_STS_PAYROLL")
	if stsPayroll == "" {
		stsPayroll = "2"
	}
	return []any{o.EncKey,
		o.CompanyID, division, c("PE_NIK"), c("PE_NAMA"), nullable(c("PE_EMAIL_ADDR")), nullable(c("PE_DEPT_ID")), nullable(c("PE_DEPT")),
		nullable(c("PE_SECTION_ID")), nullable(c("PE_SECTION")), nullable(c("PE_DESIGNATION_ID")), nullable(c("PE_DESIGNATION")),
		nullable(c("PE_GRADE")), nullable(c("PE_LEVEL")), nullable(c("PE_TAX_ID")), nullable(c("PE_STS_EMP")), stsPayroll,
		nullable(c("PE_STS_BONUS")), nullable(dates[0]), nullable(dates[1]), nullable(dates[2]), nullable(c("PE_BIRTH_PLACE")), nullable(c("PE_SEX")),
		nullable(c("PE_MARRIED_STS")), nullable(c("PE_RELIGION")), nullable(npwp), nullable(c("PE_KTP")), nullable(c("PE_BANK_ACNT")),
		hash, nullable(c("PE_BANK")), nullable(c("PE_BANK_BRANCH")), nullable(c("PE_BANK_ACNT_NAME")), sub, nullable(c("PE_ID_MESIN")),
		nullable(c("PE_CUTI_TAHUNAN")), sys}
}

const upsertEmployeeSQL = `
INSERT INTO payroll.pyr_employee (pe_company_id, pe_division, pe_nik, pe_nama, pe_email, pe_dept_id, pe_dept, pe_section_id, pe_section,
  pe_designation_id, pe_designation, pe_grade, pe_level, pe_tax_id, pe_sts_emp, pe_sts_payroll, pe_sts_bonus, pe_date_join, pe_resign_date,
  pe_birth_date, pe_birth_place, pe_sex, pe_married_sts, pe_religion, pe_npwp_enc, pe_ktp_enc, pe_bank_acnt_enc, pe_npwp_hash, pe_bank,
  pe_bank_branch, pe_bank_acnt_name, pe_orion_sub_acnt, pe_id_mesin, pe_cuti_tahunan, pe_hris_sys_id, created_by)
VALUES ($2,$3::payroll.division,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16::smallint,$17::smallint,$18::smallint,$19::date,$20::date,$21::date,$22,$23,$24,$25,
  CASE WHEN $26::text IS NULL THEN NULL ELSE payroll.pgp_sym_encrypt($26::text,$1::text) END,
  CASE WHEN $27::text IS NULL THEN NULL ELSE payroll.pgp_sym_encrypt($27::text,$1::text) END,
  CASE WHEN $28::text IS NULL THEN NULL ELSE payroll.pgp_sym_encrypt($28::text,$1::text) END,
  $29,$30,$31,$32,$33,$34,$35::numeric,$36::varchar,'ETL')
ON CONFLICT (pe_company_id, pe_nik, pe_division) DO UPDATE SET
  pe_nama=EXCLUDED.pe_nama, pe_email=EXCLUDED.pe_email, pe_dept_id=EXCLUDED.pe_dept_id, pe_dept=EXCLUDED.pe_dept,
  pe_section_id=EXCLUDED.pe_section_id, pe_section=EXCLUDED.pe_section, pe_designation_id=EXCLUDED.pe_designation_id,
  pe_designation=EXCLUDED.pe_designation, pe_grade=EXCLUDED.pe_grade, pe_level=EXCLUDED.pe_level, pe_tax_id=EXCLUDED.pe_tax_id,
  pe_sts_emp=EXCLUDED.pe_sts_emp, pe_sts_payroll=EXCLUDED.pe_sts_payroll, pe_sts_bonus=EXCLUDED.pe_sts_bonus,
  pe_date_join=EXCLUDED.pe_date_join, pe_resign_date=EXCLUDED.pe_resign_date, pe_birth_date=EXCLUDED.pe_birth_date,
  pe_birth_place=EXCLUDED.pe_birth_place, pe_sex=EXCLUDED.pe_sex, pe_married_sts=EXCLUDED.pe_married_sts,
  pe_religion=EXCLUDED.pe_religion, pe_npwp_enc=EXCLUDED.pe_npwp_enc, pe_ktp_enc=EXCLUDED.pe_ktp_enc,
  pe_bank_acnt_enc=EXCLUDED.pe_bank_acnt_enc, pe_npwp_hash=EXCLUDED.pe_npwp_hash, pe_bank=EXCLUDED.pe_bank,
  pe_bank_branch=EXCLUDED.pe_bank_branch, pe_bank_acnt_name=EXCLUDED.pe_bank_acnt_name,
  pe_id_mesin=EXCLUDED.pe_id_mesin, pe_cuti_tahunan=EXCLUDED.pe_cuti_tahunan,
  pe_hris_sys_id=COALESCE(EXCLUDED.pe_hris_sys_id, payroll.pyr_employee.pe_hris_sys_id),
  -- T033e (#3b): ETag (pe_version) naik hanya bila nilai berubah. Kolom PII terenkripsi memakai salt acak, jadi
  -- dibandingkan lewat plaintext ($26-$28), bukan ciphertext.
  pe_version=payroll.pyr_employee.pe_version + CASE WHEN
    (payroll.pyr_employee.pe_nama, payroll.pyr_employee.pe_email, payroll.pyr_employee.pe_dept_id, payroll.pyr_employee.pe_dept,
     payroll.pyr_employee.pe_section_id, payroll.pyr_employee.pe_section, payroll.pyr_employee.pe_designation_id,
     payroll.pyr_employee.pe_designation, payroll.pyr_employee.pe_grade, payroll.pyr_employee.pe_level, payroll.pyr_employee.pe_tax_id,
     payroll.pyr_employee.pe_sts_emp, payroll.pyr_employee.pe_sts_payroll, payroll.pyr_employee.pe_sts_bonus,
     payroll.pyr_employee.pe_date_join, payroll.pyr_employee.pe_resign_date, payroll.pyr_employee.pe_birth_date,
     payroll.pyr_employee.pe_birth_place, payroll.pyr_employee.pe_sex, payroll.pyr_employee.pe_married_sts,
     payroll.pyr_employee.pe_religion, payroll.pyr_employee.pe_npwp_hash, payroll.pyr_employee.pe_bank,
     payroll.pyr_employee.pe_bank_branch, payroll.pyr_employee.pe_bank_acnt_name, payroll.pyr_employee.pe_id_mesin,
     payroll.pyr_employee.pe_cuti_tahunan, payroll.pyr_employee.pe_hris_sys_id,
     CASE WHEN payroll.pyr_employee.pe_npwp_enc IS NULL THEN NULL ELSE payroll.pgp_sym_decrypt(payroll.pyr_employee.pe_npwp_enc,$1::text) END,
     CASE WHEN payroll.pyr_employee.pe_ktp_enc IS NULL THEN NULL ELSE payroll.pgp_sym_decrypt(payroll.pyr_employee.pe_ktp_enc,$1::text) END,
     CASE WHEN payroll.pyr_employee.pe_bank_acnt_enc IS NULL THEN NULL ELSE payroll.pgp_sym_decrypt(payroll.pyr_employee.pe_bank_acnt_enc,$1::text) END)
    IS DISTINCT FROM
    (EXCLUDED.pe_nama, EXCLUDED.pe_email, EXCLUDED.pe_dept_id, EXCLUDED.pe_dept, EXCLUDED.pe_section_id, EXCLUDED.pe_section,
     EXCLUDED.pe_designation_id, EXCLUDED.pe_designation, EXCLUDED.pe_grade, EXCLUDED.pe_level, EXCLUDED.pe_tax_id,
     EXCLUDED.pe_sts_emp, EXCLUDED.pe_sts_payroll, EXCLUDED.pe_sts_bonus, EXCLUDED.pe_date_join, EXCLUDED.pe_resign_date,
     EXCLUDED.pe_birth_date, EXCLUDED.pe_birth_place, EXCLUDED.pe_sex, EXCLUDED.pe_married_sts, EXCLUDED.pe_religion,
     EXCLUDED.pe_npwp_hash, EXCLUDED.pe_bank, EXCLUDED.pe_bank_branch, EXCLUDED.pe_bank_acnt_name, EXCLUDED.pe_id_mesin,
     EXCLUDED.pe_cuti_tahunan, COALESCE(EXCLUDED.pe_hris_sys_id, payroll.pyr_employee.pe_hris_sys_id),
     $26::text, $27::text, $28::text)
  THEN 1 ELSE 0 END,
  updated_by='ETL', updated_at=now()
RETURNING pe_id`

// scrub drops driver detail that could echo a PII value (D-17); the SQLSTATE and message stay.
func scrub(err error) error {
	var s interface{ SQLState() string }
	if errors.As(err, &s) {
		return fmt.Errorf("sqlstate %s", s.SQLState())
	}
	return err
}

type tmplKey struct {
	level string
	sysid int64
}
type tmplVal struct{ sts, tax, amount, paid string }

func norm(s string) string {
	if s == "" {
		return ""
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return strconv.FormatFloat(f, 'f', 6, 64)
	}
	return s
}

// LoadEmployeeComponents fills pyr_employee_component for one division via legacy_map (D-20).
// A row is labeled TEMPLATE when it equals the level template (D-22) and MANUAL otherwise.
// Rows whose employee was not loaded or whose (type,id) has no sysid map are reported as exceptions.
func LoadEmployeeComponents(ctx context.Context, tx *sql.Tx, src *Table, division string, emps map[EmpKey]bool, o EmployeeOptions) (TableReport, error) {
	rep := TableReport{Table: fmt.Sprintf("%s[%s]", TableEmployeeComponent, division), SrcRows: len(src.Rows), Checksum: src.Checksum()}
	idx, err := bindCols(src, []string{colMpceNIK, colMpceType, colMpceID, "MPCE_NAME", "MPCE_STS", "MPCE_TAX", colMpceAmount,
		"MPCE_FRZ_FLAG", "MPCE_LEVEL", "MPCE_TAX_PAID_COMPANY"})
	if err != nil {
		return rep, err
	}
	sysids, err := loadSysids(ctx, tx, o.CompanyID, division)
	if err != nil {
		return rep, err
	}
	tmpl, err := loadTemplates(ctx, tx, o.CompanyID)
	if err != nil {
		return rep, err
	}
	stmt, err := tx.PrepareContext(ctx, upsertAttachmentSQL)
	if err != nil {
		return rep, err
	}
	defer closeQuiet(stmt)

	seen := map[attKey]bool{}
	for i, r := range src.Rows {
		c := func(n string) string { return r[idx[n]] }
		id, err := strconv.Atoi(c(colMpceID))
		if err != nil {
			return rep, fmt.Errorf("%s baris %d: MPCE_ID %q", src.Name, i+2, c(colMpceID))
		}
		typ := compType(c(colMpceType))
		where := fmt.Sprintf("%s/%s %s/%d (baris %d)", c(colMpceNIK), division, typ, id, i+2)
		if !emps[EmpKey{c(colMpceNIK), division}] {
			rep.Exceptions = append(rep.Exceptions, where+": karyawan tidak ada di pyr_employee")
			continue
		}
		sysid, ok := sysids[fmt.Sprintf("%s/%d", typ, id)]
		if !ok {
			rep.Exceptions = append(rep.Exceptions, where+": komponen tanpa peta sysid")
			continue
		}
		if seen[attKey{c(colMpceNIK), sysid}] { // the first row wins; a second one is reported, never written over it
			rep.Exceptions = append(rep.Exceptions, where+": komponen ganda untuk NIK ini di sumber")
			continue
		}
		frz := c("MPCE_FRZ_FLAG")
		if frz == "" {
			frz = "2"
		}
		if _, err = stmt.ExecContext(ctx, o.CompanyID, c(colMpceNIK), division, sysid, typ, id, nullable(c("MPCE_NAME")),
			nullable(c("MPCE_STS")), nullable(c("MPCE_TAX")), nullable(c(colMpceAmount)), frz, nullable(c("MPCE_TAX_PAID_COMPANY")),
			attachmentSource(tmpl, sysid, c)); err != nil {
			return rep, fmt.Errorf("%s: %w", where, err)
		}
		seen[attKey{c(colMpceNIK), sysid}] = true
	}
	rep.DstRows = len(seen) // T033h: rows of this run, not count(*) of the table
	if len(src.Rows) == 0 { // division absent from the source: nothing to compare against, never prune
		return rep, nil
	}
	return rep, pruneAttachments(ctx, tx, &rep, division, emps, seen, o)
}

// etlOwned matches attachment rows written by this ETL (updated_by 'ETL', or NULL from inserts before T067a).
// Rows written through the application carry the user id; dummy rows carry DummyMarker (D-64).
const etlOwned = `coalesce(updated_by,'ETL') = 'ETL'`

// pruneAttachments deletes the ETL-owned attachments of the employees loaded in this run that the source no longer
// has (T067a, D-86 (2)): `sync employees` only upserted, so a component removed in Oracle kept feeding the salary
// and THR engines. Rows from the application are never touched (policy p_etl_del, 000055). The load fails (rollback)
// unless AllowPrune when more than MaxPrune rows go, or when a loaded employee would lose every ETL attachment (no
// usable source row for that NIK: truncated spool or unmapped components). Audited as a count per division; the
// report names up to pruneSample nik/sysid pairs. ETL-owned rows of employees missing from the employee spool are
// only reported.
func pruneAttachments(ctx context.Context, tx *sql.Tx, rep *TableReport, division string, emps map[EmpKey]bool,
	seen map[attKey]bool, o EmployeeOptions) error {
	loaded := make([]string, 0, len(emps))
	for k := range emps {
		loaded = append(loaded, k.nik)
	}
	keepNIK, keepSys := make([]string, 0, len(seen)), make([]int64, 0, len(seen))
	for k := range seen {
		keepNIK, keepSys = append(keepNIK, k.nik), append(keepSys, k.sysid)
	}
	args := []any{o.CompanyID, division, loaded, keepNIK, keepSys}
	st, err := countStale(ctx, tx, args)
	if err != nil {
		return fmt.Errorf("%s: hitung baris basi: %w", rep.Table, err)
	}
	if err := checkPrune(st, o); err != nil {
		if !o.Dry {
			return fmt.Errorf("%s: %w", rep.Table, err)
		}
		rep.Warnings = append(rep.Warnings, "DRY: akan gagal tanpa -allow-prune: "+err.Error())
	}
	if st.rows > 0 {
		if err := deleteStale(ctx, tx, args, st); err != nil {
			return fmt.Errorf("%s: %w", rep.Table, err)
		}
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d baris attachment ETL dihapus (tidak ada lagi di sumber): %s", st.rows, st.sample))
	}
	return warnOrphans(ctx, tx, rep, o.CompanyID, division, loaded)
}

// pruneSample caps the nik/sysid pairs named in the report.
const pruneSample = 10

const staleWhere = `pec_company_id=$1 AND pec_division=$2::payroll.division AND pec_nik = ANY($3::text[]) AND ` + etlOwned + `
AND (pec_nik, pec_component_sysid) NOT IN (SELECT * FROM unnest($4::text[], $5::bigint[]))`

type staleCount struct {
	rows, wiped int // wiped = loaded employees whose ETL attachments would all go
	sample      string
}

func countStale(ctx context.Context, tx *sql.Tx, args []any) (staleCount, error) {
	var st staleCount
	err := tx.QueryRowContext(ctx, `SELECT count(*), count(DISTINCT pec_nik) FILTER (WHERE NOT (pec_nik = ANY($4::text[]))),
  coalesce((SELECT string_agg(x, ', ') FROM (SELECT pec_nik||'/'||pec_component_sysid x FROM payroll.pyr_employee_component
    WHERE `+staleWhere+` ORDER BY 1 LIMIT `+strconv.Itoa(pruneSample)+`) s), '')
FROM payroll.pyr_employee_component WHERE `+staleWhere, args...).Scan(&st.rows, &st.wiped, &st.sample)
	return st, err
}

func checkPrune(st staleCount, o EmployeeOptions) error {
	if o.AllowPrune {
		return nil
	}
	limit := o.MaxPrune
	if limit <= 0 {
		limit = DefaultMaxPrune
	}
	if st.rows > limit {
		return fmt.Errorf("%d baris attachment ETL tidak ada lagi di sumber (ambang %d, contoh %s); spool terpotong? periksa lalu jalankan ulang dengan -allow-prune",
			st.rows, limit, st.sample)
	}
	if st.wiped > 0 {
		return fmt.Errorf("%d karyawan akan kehilangan semua attachment ETL (tanpa baris sumber yang termuat, contoh %s); spool terpotong? periksa lalu jalankan ulang dengan -allow-prune",
			st.wiped, st.sample)
	}
	return nil
}

// deleteStale removes the stale rows and audits the count plus up to pruneSample nik/sysid pairs (T067b: the audit row is
// the only DB trace of what went; the full list is not kept).
func deleteStale(ctx context.Context, tx *sql.Tx, args []any, st staleCount) error {
	n := st.rows
	res, err := tx.ExecContext(ctx, `DELETE FROM payroll.pyr_employee_component WHERE `+staleWhere, args...)
	if err != nil {
		return fmt.Errorf("hapus baris basi: %w", err)
	}
	d, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("hapus baris basi: %w", err)
	}
	if d != int64(n) {
		return fmt.Errorf("hapus baris basi: %d dari %d baris (berubah selama sync? jalankan ulang)", d, n)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payroll.pyr_audit_log (pal_actor, pal_action, pal_entity, pal_entity_key, pal_division, pal_after, pal_company_id)
VALUES ('etl','ETL_PRUNE_COMPNT_EMP','pyr_employee_component',$1,$2::payroll.division,jsonb_build_object('deleted',$3::int,'sample',$5::text),$4)`,
		args[1], args[1], n, args[0], st.sample); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return nil
}

// warnOrphans reports ETL-owned rows of employees absent from the employee spool (kept: no source to compare with).
func warnOrphans(ctx context.Context, tx *sql.Tx, rep *TableReport, company int16, division string, loaded []string) error {
	var n int
	var niks string
	if err := tx.QueryRowContext(ctx, `SELECT count(*), coalesce((SELECT string_agg(pec_nik, ', ') FROM (SELECT DISTINCT pec_nik FROM payroll.pyr_employee_component
  WHERE pec_company_id=$1 AND pec_division=$2::payroll.division AND NOT (pec_nik = ANY($3::text[])) AND `+etlOwned+` ORDER BY 1 LIMIT `+strconv.Itoa(pruneSample)+`) s), '')
FROM payroll.pyr_employee_component WHERE pec_company_id=$1 AND pec_division=$2::payroll.division AND NOT (pec_nik = ANY($3::text[])) AND `+etlOwned,
		company, division, loaded).Scan(&n, &niks); err != nil {
		return fmt.Errorf("%s: hitung baris karyawan di luar spool: %w", rep.Table, err)
	}
	if n > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d baris attachment ETL milik karyawan yang tidak ada di spool MGT_PAYROLL_EMP (tidak dihapus; NIK %s)", n, niks))
	}
	return nil
}

type attKey struct {
	nik   string
	sysid int64
}

const upsertAttachmentSQL = `
INSERT INTO payroll.pyr_employee_component (pec_company_id, pec_nik, pec_division, pec_component_sysid, pec_type, pec_id, pec_name,
  pec_sts, pec_tax, pec_amount, pec_frz_flag, pec_tax_paid_company, pec_source, updated_by, updated_at)
VALUES ($1,$2,$3::payroll.division,$4,$5::payroll.comp_type,$6,$7,$8,$9::smallint,$10::numeric,$11::smallint,$12,$13,'ETL',now())
ON CONFLICT (pec_company_id, pec_nik, pec_division, pec_component_sysid) DO UPDATE SET pec_name=EXCLUDED.pec_name,
  pec_sts=EXCLUDED.pec_sts, pec_tax=EXCLUDED.pec_tax, pec_amount=EXCLUDED.pec_amount, pec_frz_flag=EXCLUDED.pec_frz_flag,
  pec_tax_paid_company=EXCLUDED.pec_tax_paid_company, pec_source=EXCLUDED.pec_source, updated_by='ETL', updated_at=now()`

// attachmentSource labels a row TEMPLATE when it equals its level template, else MANUAL (D-22).
func attachmentSource(tmpl map[tmplKey]tmplVal, sysid int64, c func(string) string) string {
	t, ok := tmpl[tmplKey{c("MPCE_LEVEL"), sysid}]
	if ok && t.sts == c("MPCE_STS") && t.tax == c("MPCE_TAX") && t.amount == norm(c(colMpceAmount)) && t.paid == c("MPCE_TAX_PAID_COMPANY") {
		return LegacySource
	}
	return "MANUAL"
}

// loadSysids returns "type/id" → sysid for one legacy division.
func loadSysids(ctx context.Context, tx *sql.Tx, company int16, division string) (map[string]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT pclm_legacy_type::text, pclm_legacy_id, pclm_sysid FROM payroll.pyr_component_legacy_map
WHERE pclm_company_id=$1 AND pclm_legacy_division=$2`, company, division)
	if err != nil {
		return nil, err
	}
	defer closeQuiet(rows)
	out := map[string]int64{}
	for rows.Next() {
		var t string
		var id int
		var s int64
		if err = rows.Scan(&t, &id, &s); err != nil {
			return nil, err
		}
		out[fmt.Sprintf("%s/%d", t, id)] = s
	}
	return out, rows.Err()
}

// loadTemplates returns the level templates of a company keyed by (level, sysid), amounts normalised.
func loadTemplates(ctx context.Context, tx *sql.Tx, company int16) (map[tmplKey]tmplVal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.pct_template, t.pct_component_sysid, coalesce(t.pct_sts,''), coalesce(t.pct_tax::text,''),
coalesce(t.pct_amount::text,''), coalesce(t.pct_tax_paid_company,'') FROM payroll.pyr_component_template t
JOIN payroll.pyr_component c ON c.pc_sysid=t.pct_component_sysid WHERE c.pc_company_id=$1`, company)
	if err != nil {
		return nil, err
	}
	defer closeQuiet(rows)
	out := map[tmplKey]tmplVal{}
	for rows.Next() {
		var k tmplKey
		var v tmplVal
		if err = rows.Scan(&k.level, &k.sysid, &v.sts, &v.tax, &v.amount, &v.paid); err != nil {
			return nil, err
		}
		v.amount = norm(v.amount)
		out[k] = v
	}
	return out, rows.Err()
}

// RunEmployees loads employees then attachments for every division in ONE transaction and logs per-division
// counts + checksums to pyr_migration_log. Source rows that cannot be loaded are listed in the report's
// Exceptions (08§6); master/template must be loaded first.
func RunEmployees(ctx context.Context, db *sql.DB, src Source, o EmployeeOptions) ([]TableReport, error) {
	if o.EncKey == "" || o.HMACKey == "" {
		return nil, errors.New("kunci PII (PAYROLL_PII_KEY, PAYROLL_PII_HMAC_KEY) wajib (D-17)")
	}
	if len(o.Divisions) == 0 {
		o.Divisions = defaultDivisions
	}
	emp, err := src.Read(TableEmployee)
	if err != nil {
		return nil, err
	}
	ce, err := src.Read(TableEmployeeComponent)
	if err != nil {
		return nil, err
	}
	hris, hrisWarns, err := readHRIS(src)
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			log.Warn().Err(rbErr).Msg("etl: rollback failed")
		}
	}()
	reps, err := loadDivisions(ctx, tx, emp, ce, hris, o)
	if err != nil {
		return reps, err
	}
	// Source-level notes (repaired bytes, duplicate HRIS NIK) are not tied to one division: attach to the first report.
	attachWarnings(reps, emp.Notes, ce.Notes, hrisWarns)
	if o.Dry { // report only: the deferred Rollback discards upserts, prune and audit
		attachWarnings(reps, []string{"DRY: tidak ada perubahan yang disimpan (rollback)"})
		return reps, nil
	}
	if err := logEmployees(ctx, tx, reps, o, len(emp.Rows), len(ce.Rows)); err != nil {
		return reps, err
	}
	return reps, tx.Commit()
}

// attachWarnings appends notes to the first report's Warnings (no-op when there is no report).
func attachWarnings(reps []TableReport, notes ...[]string) {
	if len(reps) == 0 {
		return
	}
	for _, n := range notes {
		reps[0].Warnings = append(reps[0].Warnings, n...)
	}
}

// readHRIS reads the optional HM_EMP_DATA spool; absent = nil map (pe_hris_sys_id stays empty).
func readHRIS(src Source) (map[string]string, []string, error) {
	h, err := src.Read(TableHRISEmployee)
	if err != nil {
		log.Warn().Err(err).Msg("etl: HM_EMP_DATA tidak tersedia, pe_hris_sys_id dikosongkan")
		return nil, nil, nil //nolint:nilerr // optional source; nil map = "not provided"
	}
	m, warns, err := hrisMap(h)
	return m, append(append([]string{}, h.Notes...), warns...), err
}

func loadDivisions(ctx context.Context, tx *sql.Tx, emp, ce *Table, hris map[string]string, o EmployeeOptions) ([]TableReport, error) {
	reps := make([]TableReport, 0, len(o.Divisions)*2)
	loaded := map[string]map[EmpKey]bool{}
	for _, d := range o.Divisions {
		sub, err := emp.SubTable("PE_DIVISION", d)
		if err != nil {
			return reps, err
		}
		r, keys, err := LoadEmployees(ctx, tx, sub, d, hris, o)
		if err != nil {
			return reps, err
		}
		reps = append(reps, r)
		loaded[d] = keys
	}
	for _, d := range o.Divisions {
		sub, err := ce.SubTable("MPCE_DIVISION", d)
		if err != nil {
			return reps, err
		}
		r, err := LoadEmployeeComponents(ctx, tx, sub, d, loaded[d], o)
		if err != nil {
			return reps, err
		}
		reps = append(reps, r)
	}
	return reps, nil
}

func logEmployees(ctx context.Context, tx *sql.Tx, reps []TableReport, o EmployeeOptions, empAll, ceAll int) error {
	for _, r := range reps {
		if !r.OK() {
			return fmt.Errorf("%s: sumber %d != tujuan %d + exception %d", r.Table, r.SrcRows, r.DstRows, len(r.Exceptions))
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO payroll.pyr_migration_log (pml_company_id, pml_table, pml_src_rows, pml_dst_rows, pml_checksum, pml_ok)
VALUES ($1,$2,$3,$4,$5,true)`, o.CompanyID, r.Table, r.SrcRows, r.DstRows, r.Checksum); err != nil {
			return err
		}
	}
	if o.ExpectEmp > 0 && empAll != o.ExpectEmp {
		return fmt.Errorf("MGT_PAYROLL_EMP: %d baris, diharapkan %d", empAll, o.ExpectEmp)
	}
	if o.ExpectCompE > 0 && ceAll != o.ExpectCompE {
		return fmt.Errorf("MGT_PAYROLL_COMPNT_EMP: %d baris, diharapkan %d", ceAll, o.ExpectCompE)
	}
	return nil
}

// hrisMap indexes HMEMD_SYS_ID by NIK. A NIK with several different sys_ids keeps the last row (legacy
// behavior) but yields a warning naming every candidate so HR can decide which is right.
func hrisMap(t *Table) (map[string]string, []string, error) {
	ni, err := t.Col("HMEMD_NIK")
	if err != nil {
		return nil, nil, err
	}
	si, err := t.Col("HMEMD_SYS_ID")
	if err != nil {
		return nil, nil, err
	}
	m := make(map[string]string, len(t.Rows))
	seen := map[string][]string{}
	var order []string
	for _, r := range t.Rows {
		nik, sys := r[ni], r[si]
		if prev, ok := seen[nik]; ok {
			if prev[len(prev)-1] != sys {
				seen[nik] = append(prev, sys)
			}
		} else {
			seen[nik] = []string{sys}
			order = append(order, nik)
		}
		m[nik] = sys
	}
	var warns []string
	for _, nik := range order {
		if c := seen[nik]; len(c) > 1 {
			warns = append(warns, fmt.Sprintf("HM_EMP_DATA NIK %s ganda: sys_id %s; dipakai yang terakhir (%s)", nik, strings.Join(c, ", "), c[len(c)-1]))
		}
	}
	return m, warns, nil
}

// Legacy column names shared by the employee, attendance-fail and salary readers.
const (
	colMpceAmount = "MPCE_AMOUNT"
	colMpceID     = "MPCE_ID"
	colMpceNIK    = "MPCE_NIK"
	colMpceType   = "MPCE_TYPE"
	colPdYymm     = "PD_YYMM"
	colPmDivision = "PM_DIVISION"
	colPdDivision = "PD_DIVISION"
	colPmNIK      = "PM_NIK"
	colPdNIK      = "PD_NIK"
	colPmYymm     = "PM_YYMM"
	colPdType     = "PD_TYPE"
	colPdNo       = "PD_NO"
)
