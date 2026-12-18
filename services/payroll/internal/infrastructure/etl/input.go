package etl

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/shopspring/decimal"
)

// Legacy rule & input tables (T009c, 08§2). STATIC_VALUE is IM_VS_STATIC_VALUE (PAYROLLSETUP, EMPTAX).
const (
	TableStaticValue    = "IM_VS_STATIC_VALUE"
	TableAttdDays       = "MGT_PAYROLL_ATTD_DAYS"
	TableSubsidiPPh     = "MGT_PAYROLL_SUBSIDI_PPH"
	TableTaxAdj         = "MGT_PAYROLL_TAX_ADJ"
	TableHoliday        = "MGT_PAYROLL_HOLIDAY"
	TableAddition       = "MGT_PAYROLL_ADDITION"
	TableAbnormalPremi  = "MGT_PAYROLL_ABNORMAL_PREMI"
	TableBatalPremi     = "MGT_PAYROLL_BATAL_PREMI"
	LegacyAdditionLabel = "LEGACY" // pyr_addition.pa_source baris hasil ETL (08§2)
	legacyRuleSetID     = 1
)

// InputOptions controls one rule & input load.
type InputOptions struct {
	CompanyID int16
	// Expect* = 0 means unchecked; production sizes per 08§2.
	ExpectAddition, ExpectAbnormal int
	// AllowRetire lets the subsidy load retire ETL rules the source no longer derives (T033h4). Default false: such a
	// rule is more likely a truncated MPSP spool than a real change, so the load fails and rolls back instead.
	AllowRetire bool
}

// ruleConstants are the legacy magic numbers kept as rule_set 1 constants (06§1 DM/HM/BD, 06§4 BPJS limits).
// They do not exist in an Oracle table, so they are seeded from the spec (D8: same values).
var ruleConstants = []struct {
	key, division string
	value         string
	seedOnly      bool // inserted once, never overwritten by a rerun (an ops change survives, T033m review)
}{
	{"DAYS_MONTH", "", "30", false}, {"HOURS_MONTH", "", "173", false}, {"BERAS_DAYS", "", "25", false},
	{"KESMIN", DivJakarta, "5729876", false}, {"KESMAX", DivJakarta, "12000000", false}, {"NAKMIN", DivJakarta, "5729876", false},
	{"PENMIN", DivJakarta, "5729876", false}, {"PENMAX", DivJakarta, "11086300", false},
	{"KESMIN", DivSolo, "2592154", false}, {"KESMAX", DivSolo, "12000000", false}, {"NAKMIN", DivSolo, "2592154", false},
	{"PENMIN", DivSolo, "2592154", false}, {"PENMAX", DivSolo, "11086300", false},
	// D-80 (1), D-81: PPh dihitung dengan cabang pajak v2 mulai 202612 (rule set v1 tetap paritas di luar pajak).
	{"TAX_V2_FROM", "", "202612", true}, // = engine.ConstTaxV2From
}

// reqDate parses a mandatory date cell with the shared parseDate (employee.go); empty is an error.
func reqDate(col, v string) (string, error) {
	d, err := parseDate(v)
	if err != nil || d == "" {
		return "", fmt.Errorf("%s %q bukan tanggal", col, v)
	}
	return d, nil
}

// rowLoader writes one source row. A non-empty exception string means "not loaded, reported".
type rowLoader func(r []string, idx map[string]int, line int) (exception string, err error)

// loadTable runs fn over every row of src and counts loaded rows (08§6 row count + checksum).
func loadTable(src *Table, cols []string, fn rowLoader) (TableReport, error) {
	rep := TableReport{Table: src.Name, SrcRows: len(src.Rows), Checksum: src.Checksum()}
	idx, err := bindCols(src, cols)
	if err != nil {
		return rep, err
	}
	for i, r := range src.Rows {
		exc := badYYMM(r, idx, cols)
		var err error
		if exc == "" {
			exc, err = fn(r, idx, i+2)
		}
		if err != nil {
			return rep, fmt.Errorf("%s baris %d: %w", src.Name, i+2, err)
		}
		if exc != "" {
			rep.Exceptions = append(rep.Exceptions, fmt.Sprintf("%s baris %d: %s", src.Name, i+2, exc))
			continue
		}
		rep.DstRows++
	}
	return rep, nil
}

// badYYMM reports a *_YYMM cell outside the payroll.yymm domain (200001–209912, month 1–12). Production spools
// carry a few dirty periods (e.g. 2027, 32026); they are exceptions, not a reason to abort the whole load.
func badYYMM(r []string, idx map[string]int, cols []string) string {
	for _, c := range cols {
		if !strings.HasSuffix(c, "_YYMM") {
			continue
		}
		v := r[idx[c]]
		n, err := strconv.Atoi(v)
		if err != nil || n < 200001 || n > 209912 || n%100 < 1 || n%100 > 12 {
			return fmt.Sprintf("%s %q bukan yymm", c, v)
		}
	}
	return ""
}

func atoi(s string) (int, error) { return strconv.Atoi(s) }

// LoadStaticValues fills pyr_static_value for rule_set 1 from IM_VS_STATIC_VALUE.
func LoadStaticValues(ctx context.Context, tx *sql.Tx, src *Table) (TableReport, error) {
	return loadTable(src, []string{"VSSV_VS_CODE", "VSSV_CODE", "VSSV_NAME", "VSSV_SHORT_NAME", "VSSV_FIELD_01", "VSSV_FIELD_02"},
		func(r []string, ix map[string]int, _ int) (string, error) {
			_, err := tx.ExecContext(ctx, `
INSERT INTO payroll.pyr_static_value (psv_rule_set_id, psv_vs_code, psv_code, psv_name, psv_short_name, psv_field_01, psv_field_02)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (psv_rule_set_id, psv_vs_code, psv_code) DO UPDATE SET psv_name=EXCLUDED.psv_name,
  psv_short_name=EXCLUDED.psv_short_name, psv_field_01=EXCLUDED.psv_field_01, psv_field_02=EXCLUDED.psv_field_02`,
				legacyRuleSetID, r[ix["VSSV_VS_CODE"]], r[ix["VSSV_CODE"]], nullable(r[ix["VSSV_NAME"]]),
				nullable(r[ix["VSSV_SHORT_NAME"]]), nullable(r[ix["VSSV_FIELD_01"]]), nullable(r[ix["VSSV_FIELD_02"]]))
			return "", err
		})
}

// LoadRuleConstants upserts rule_set 1 (legacy, rules v1) and its constants; returns the constant count.
func LoadRuleConstants(ctx context.Context, tx *sql.Tx, company int16) (TableReport, error) {
	rep := TableReport{Table: "pyr_rule_constant", Checksum: "-"}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO payroll.pyr_rule_set (prs_id, prs_name, prs_effective_from, prs_legacy_compat, prs_status)
VALUES ($1,'Legacy v1 (paritas Oracle)',201712,true,'ACTIVE') ON CONFLICT (prs_id) DO NOTHING`, legacyRuleSetID); err != nil {
		return rep, err
	}
	for _, c := range ruleConstants {
		var div any
		if c.division != "" {
			div = c.division
		}
		onConflict := `DO UPDATE SET prc_value=EXCLUDED.prc_value`
		if c.seedOnly {
			onConflict = `DO NOTHING`
		}
		res, err := tx.ExecContext(ctx, `
INSERT INTO payroll.pyr_rule_constant (prc_rule_set_id, prc_company_id, prc_key, prc_value, prc_division)
VALUES ($1,$2,$3,$4::numeric,$5)
ON CONFLICT (prc_rule_set_id, prc_company_id, prc_key, COALESCE(prc_division,'*')) `+onConflict,
			legacyRuleSetID, company, c.key, c.value, div)
		if err != nil {
			return rep, fmt.Errorf("rule_constant %s: %w", c.key, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return rep, fmt.Errorf("rule_constant %s: %w", c.key, err)
		}
		if c.seedOnly && n == 0 { // already seeded: the row exists and is deliberately kept
			n = 1
		}
		rep.DstRows += int(n) // T033h3: rows reported by the statement (an upsert counts 1), not len(ruleConstants)
	}
	rep.SrcRows = len(ruleConstants)
	return rep, nil
}

// LoadAttdDays fills pyr_attd_days (MPAD_*). Rows of an APPROVED/CLOSED period are compared, not written (D-54).
func LoadAttdDays(ctx context.Context, tx *sql.Tx, src *Table, company int16) (TableReport, error) {
	lp := newLockedPeriods(ctx, tx, company)
	return loadTable(src, []string{"MPAD_YYMM", "MPAD_DIVISION", "MPAD_DAYS"}, func(r []string, ix map[string]int, _ int) (string, error) {
		days, err := atoi(r[ix["MPAD_DAYS"]])
		if err != nil {
			return "", fmt.Errorf("MPAD_DAYS %q", r[ix["MPAD_DAYS"]])
		}
		yymm, div := r[ix["MPAD_YYMM"]], r[ix["MPAD_DIVISION"]]
		st, err := lp.status(yymm, div)
		if err != nil {
			return "", err
		}
		if st != "" {
			return frozenRow(ctx, tx, st, yymm, div, fmt.Sprintf("days %d", days), `
SELECT pad_days = $4 FROM payroll.pyr_attd_days WHERE pad_company_id=$1 AND pad_yymm=$2 AND pad_division=$3`, company, yymm, div, days)
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO payroll.pyr_attd_days (pad_company_id, pad_yymm, pad_division, pad_days) VALUES ($1,$2,$3,$4)
ON CONFLICT (pad_company_id, pad_yymm, pad_division) DO UPDATE SET pad_days=EXCLUDED.pad_days`,
			company, yymm, div, days)
		return "", err
	})
}

// LoadSubsidiPPh fills pyr_subsidi_pph (MPSP_*).
func LoadSubsidiPPh(ctx context.Context, tx *sql.Tx, src *Table, company int16) (TableReport, error) {
	return loadTable(src, []string{"MPSP_YYMM", "MPSP_DIVISION", "MPSP_DEPT", "MPSP_YN", "MPSP_LIMIT_AMT"}, func(r []string, ix map[string]int, _ int) (string, error) {
		_, err := tx.ExecContext(ctx, `
INSERT INTO payroll.pyr_subsidi_pph (psp_company_id, psp_yymm, psp_division, psp_dept, psp_yn, psp_limit_amt) VALUES ($1,$2,$3,$4,$5,$6::numeric)
ON CONFLICT (psp_company_id, psp_yymm, psp_division, psp_dept) DO UPDATE SET psp_yn=EXCLUDED.psp_yn, psp_limit_amt=EXCLUDED.psp_limit_amt`,
			company, r[ix["MPSP_YYMM"]], r[ix["MPSP_DIVISION"]], r[ix["MPSP_DEPT"]], nullable(r[ix["MPSP_YN"]]), nullable(r[ix["MPSP_LIMIT_AMT"]]))
		return "", err
	})
}

// subsidyBasisPeriod is the legacy hard-coded basis period of P0 (202601, D-30).
const subsidyBasisPeriod = 202601

// subsidyGroup is the MPSP rows of one (yymm, division): Y/N dept counts and the distinct limits of the Y rows.
type subsidyGroup struct {
	yymm, div string
	yes, no   int
	limits    map[string]bool
	limit     string
}

// groupSubsidy folds the MPSP rows by (yymm, division); dirty periods become exceptions.
func groupSubsidy(src *Table, rep *TableReport) ([]*subsidyGroup, error) {
	cols := []string{"MPSP_YYMM", "MPSP_DIVISION", "MPSP_DEPT", "MPSP_YN", "MPSP_LIMIT_AMT"}
	idx, err := bindCols(src, cols)
	if err != nil {
		return nil, err
	}
	byKey := map[string]*subsidyGroup{}
	var out []*subsidyGroup
	for i, r := range src.Rows {
		if exc := badYYMM(r, idx, cols); exc != "" {
			rep.SrcRows++
			rep.Exceptions = append(rep.Exceptions, fmt.Sprintf("%s baris %d: %s", src.Name, i+2, exc))
			continue
		}
		k := r[idx["MPSP_YYMM"]] + "|" + r[idx["MPSP_DIVISION"]]
		g := byKey[k]
		if g == nil {
			g = &subsidyGroup{yymm: r[idx["MPSP_YYMM"]], div: r[idx["MPSP_DIVISION"]], limits: map[string]bool{}}
			byKey[k], out = g, append(out, g)
		}
		if !strings.EqualFold(r[idx["MPSP_YN"]], "Y") {
			g.no++
			continue
		}
		g.yes++
		g.limit = r[idx["MPSP_LIMIT_AMT"]]
		key := g.limit
		if d, err := decimal.NewFromString(g.limit); err == nil {
			key = d.String() // "10000000" and "10000000.0" are the same limit
		}
		g.limits[key] = true
	}
	return out, nil
}

// subsidyFailClosed rejects an MPSP spool without valid rows while ETL rules are ACTIVE (T033h2): an empty spool is far
// more likely a failed export than "no subsidy anywhere", and retiring every ETL rule would silently stop the subsidy of
// every open period. allowRetire (-allow-retire) overrides it.
func subsidyFailClosed(ctx context.Context, tx *sql.Tx, table string, company int16, groups int, allowRetire bool) error {
	if groups > 0 || allowRetire {
		return nil
	}
	var active int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM payroll.pyr_subsidy_rule
WHERE psr_company_id=$1 AND created_by='etl' AND psr_status='ACTIVE'`, company).Scan(&active); err != nil {
		return fmt.Errorf("hitung rule subsidi ETL: %w", err)
	}
	if active > 0 {
		return fmt.Errorf("%s: sumber tanpa baris valid, %d rule subsidi ETL ACTIVE tidak di-retire (spool gagal?)", table, active)
	}
	return nil
}

// subsidyLimit resolves the limit of g, or the exception text when the group cannot become a rule (D-31).
func subsidyLimit(g *subsidyGroup, fallback sql.NullString) (limit any, exc string) {
	switch {
	case g.no > 0:
		return nil, fmt.Sprintf("%s %s: dept ber-YN berbeda (%d Y, %d N), tidak ada rule", g.yymm, g.div, g.yes, g.no)
	case len(g.limits) > 1:
		return nil, fmt.Sprintf("%s %s: limit antar dept berbeda, tidak ada rule", g.yymm, g.div)
	}
	if limit = nullable(g.limit); limit != nil {
		if _, err := decimal.NewFromString(g.limit); err != nil {
			return nil, fmt.Sprintf("%s %s: MPSP_LIMIT_AMT %q bukan angka", g.yymm, g.div, g.limit)
		}
		return limit, ""
	}
	if fallback.Valid && fallback.String != "" {
		if _, err := decimal.NewFromString(fallback.String); err != nil {
			return nil, fmt.Sprintf("%s %s: SUBSIDIPPH %q bukan angka", g.yymm, g.div, fallback.String)
		}
		return fallback.String, ""
	}
	return nil, fmt.Sprintf("%s %s: tanpa limit (MPSP_LIMIT_AMT dan SUBSIDIPPH kosong, D-31)", g.yymm, g.div)
}

func subsidyRuleName(g *subsidyGroup) string { return fmt.Sprintf("ETL subsidi %s %s", g.div, g.yymm) }

// upsertSubsidyRule writes the ACTIVE v1 rule of g; (company, name, created_by='etl') is the idempotency key. A rule of the
// same name made by the app (created_by<>'etl') is never touched (p_etl, 000049) and no twin is created: exception text.
func upsertSubsidyRule(ctx context.Context, tx *sql.Tx, company int16, g *subsidyGroup, limit any, target int64) (string, error) {
	name := subsidyRuleName(g)
	res, err := tx.ExecContext(ctx, `
UPDATE payroll.pyr_subsidy_rule SET psr_limit_amount=$3::numeric, psr_target_component_sysid=$4, psr_basis_period_yymm=$5,
  psr_valid_from=$6, psr_valid_to=$6, psr_divisions=ARRAY[$7]::varchar[], psr_status='ACTIVE'
WHERE psr_company_id=$1 AND psr_name=$2 AND created_by='etl'`, company, name, limit, target, subsidyBasisPeriod, g.yymm, g.div)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	if n > 0 {
		return "", nil
	}
	var foreign bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM payroll.pyr_subsidy_rule WHERE psr_company_id=$1 AND psr_name=$2)`,
		company, name).Scan(&foreign); err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	if foreign {
		return fmt.Sprintf("%s %s: rule %q sudah ada milik app (bukan ETL), tidak ditimpa dan tidak dibuat ganda", g.yymm, g.div, name), nil
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO payroll.pyr_subsidy_rule (psr_company_id, psr_name, psr_valid_from, psr_valid_to, psr_divisions, psr_basis_kind,
  psr_basis_period_yymm, psr_limit_amount, psr_subsidy_kind, psr_target_component_sysid, psr_status, psr_change_reason, created_by, approved_by)
VALUES ($1,$2,$3,$3,ARRAY[$4]::varchar[],'COMPONENTS_PERIOD',$5,$6::numeric,'FULL_PPH',$7,'ACTIVE','ETL legacy MPSP (D-30)','etl','etl-checker')`,
		company, name, g.yymm, g.div, subsidyBasisPeriod, limit, target); err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return "", nil
}

// LoadSubsidyRules derives the v1 pyr_subsidy_rule rows from the legacy MPSP table (D-30, D-31): one ACTIVE FULL_PPH
// rule per (yymm, division) that has YN='Y' rows, valid for that period only, no dept filter, target P000. Limit =
// MPSP_LIMIT_AMT, else PAYROLLSETUP/SUBSIDIPPH of the legacy rule set; no limit at all is an exception (D-31). A group
// whose depts disagree on YN (or on the limit) is an exception too, never a silent pick. Idempotent by rule name.
func LoadSubsidyRules(ctx context.Context, tx *sql.Tx, src *Table, company int16, allowRetire bool) (TableReport, error) {
	rep := TableReport{Table: "pyr_subsidy_rule", Checksum: src.Checksum()}
	groups, err := groupSubsidy(src, &rep)
	if err != nil {
		return rep, err
	}
	var fallback sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT psv_name FROM payroll.pyr_static_value
WHERE psv_rule_set_id=$1 AND psv_vs_code='PAYROLLSETUP' AND psv_code='SUBSIDIPPH'`, legacyRuleSetID).Scan(&fallback); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return rep, fmt.Errorf("baca SUBSIDIPPH: %w", err)
	}
	if err := subsidyFailClosed(ctx, tx, src.Name, company, len(groups), allowRetire); err != nil {
		return rep, err
	}
	var target int64
	kept := make([]string, 0, len(groups))
	for _, g := range groups {
		if g.yes == 0 {
			continue // semua dept N: tidak ada subsidi, tidak ada rule
		}
		rep.SrcRows++
		limit, exc := subsidyLimit(g, fallback)
		if exc != "" {
			rep.Exceptions = append(rep.Exceptions, exc)
			continue
		}
		if target == 0 {
			if err := tx.QueryRowContext(ctx, `SELECT pc_sysid FROM payroll.pyr_component WHERE pc_company_id=$1 AND pc_code='P000'`,
				company).Scan(&target); err != nil {
				return rep, fmt.Errorf("komponen P000 (target subsidi) belum ada, jalankan ETL komponen dulu: %w", err)
			}
		}
		exc, err = upsertSubsidyRule(ctx, tx, company, g, limit, target)
		if err != nil {
			return rep, err
		}
		if exc != "" {
			rep.Exceptions = append(rep.Exceptions, exc)
			continue
		}
		kept = append(kept, subsidyRuleName(g))
		rep.DstRows++
	}
	return rep, retireStaleSubsidyRules(ctx, tx, company, kept, allowRetire)
}

// retireStaleSubsidyRules retires a rule this ETL made earlier but no longer derives (YN turned N, row gone, now an
// exception): legacy would not subsidize, so P0 would diverge. Retire, never delete (history stays). A spool cut short
// still yields valid groups and would silently retire every rule after the cut, so without allowRetire the rules to
// retire make the load fail (T033h4).
func retireStaleSubsidyRules(ctx context.Context, tx *sql.Tx, company int16, kept []string, allowRetire bool) error {
	rows, err := tx.QueryContext(ctx, `SELECT psr_name FROM payroll.pyr_subsidy_rule
WHERE psr_company_id=$1 AND created_by='etl' AND psr_status='ACTIVE' AND NOT (psr_name = ANY($2::text[])) ORDER BY psr_name`, company, kept)
	if err != nil {
		return fmt.Errorf("daftar rule subsidi basi: %w", err)
	}
	defer closeQuiet(rows)
	var stale []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return err
		}
		stale = append(stale, n)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(stale) == 0 {
		return nil
	}
	if !allowRetire {
		return fmt.Errorf("%d rule subsidi ETL ACTIVE tidak diturunkan lagi dari sumber (pertama: %s); spool MPSP terpotong? periksa lalu jalankan ulang dengan -allow-retire", len(stale), stale[0])
	}
	if _, err := tx.ExecContext(ctx, `UPDATE payroll.pyr_subsidy_rule SET psr_status='RETIRED' WHERE psr_company_id=$1 AND created_by='etl' AND psr_name = ANY($2::text[])`, company, stale); err != nil {
		return fmt.Errorf("retire rule subsidi basi: %w", err)
	}
	return nil
}

// LoadTaxAdj fills pyr_tax_adj (MPTA_*). Rows of an APPROVED/CLOSED period are compared, not written (D-54).
func LoadTaxAdj(ctx context.Context, tx *sql.Tx, src *Table, company int16) (TableReport, error) {
	lp := newLockedPeriods(ctx, tx, company)
	return loadTable(src, []string{"MPTA_YYMM", "MPTA_DIVISION", "MPTA_NIK", "MPTA_NAMA", "MPTA_TYPE", "MPTA_REASON", "MPTA_AMOUNT"}, func(r []string, ix map[string]int, _ int) (string, error) {
		yymm, div := r[ix["MPTA_YYMM"]], r[ix["MPTA_DIVISION"]]
		args := []any{company, yymm, div, r[ix["MPTA_NIK"]], r[ix["MPTA_TYPE"]], nullable(r[ix["MPTA_NAMA"]]),
			nullable(r[ix["MPTA_REASON"]]), nullable(r[ix["MPTA_AMOUNT"]])}
		st, err := lp.status(yymm, div)
		if err != nil {
			return "", err
		}
		if st != "" {
			return frozenRow(ctx, tx, st, yymm, div, fmt.Sprintf("nik %s type %s", r[ix["MPTA_NIK"]], r[ix["MPTA_TYPE"]]), `
SELECT pta_nama IS NOT DISTINCT FROM $6 AND pta_reason IS NOT DISTINCT FROM $7 AND pta_amount IS NOT DISTINCT FROM round($8::numeric, 2)
FROM payroll.pyr_tax_adj WHERE pta_company_id=$1 AND pta_yymm=$2 AND pta_division=$3 AND pta_nik=$4 AND pta_type=$5`, args...)
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO payroll.pyr_tax_adj (pta_company_id, pta_yymm, pta_division, pta_nik, pta_type, pta_nama, pta_reason, pta_amount)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8::numeric)
ON CONFLICT (pta_company_id, pta_yymm, pta_division, pta_nik, pta_type) DO UPDATE SET pta_nama=EXCLUDED.pta_nama,
  pta_reason=EXCLUDED.pta_reason, pta_amount=EXCLUDED.pta_amount`, args...)
		return "", err
	})
}

// LoadHoliday fills pyr_holiday. The table has a surrogate id, so idempotency is by (date, descr, status, year).
func LoadHoliday(ctx context.Context, tx *sql.Tx, src *Table) (TableReport, error) {
	seen := map[string]bool{}
	rep, err := loadTable(src, []string{"MPH_DATE", "MPH_DESCR", "MPH_STATUS", "MPH_YEAR"}, func(r []string, ix map[string]int, _ int) (string, error) {
		d, err := reqDate("MPH_DATE", r[ix["MPH_DATE"]])
		if err != nil {
			return "", err
		}
		k := strings.Join([]string{d, r[ix["MPH_DESCR"]], r[ix["MPH_STATUS"]], r[ix["MPH_YEAR"]]}, "\x1f")
		if seen[k] { // T033h: the NOT EXISTS insert would absorb it silently; report it instead
			return "hari libur ganda di sumber", nil
		}
		seen[k] = true
		var year any
		if v := r[ix["MPH_YEAR"]]; v != "" {
			if year, err = atoi(v); err != nil {
				return "", fmt.Errorf("MPH_YEAR %q", v)
			}
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO payroll.pyr_holiday (phd_date, phd_descr, phd_status, phd_year)
SELECT $1,$2,$3,$4 WHERE NOT EXISTS (SELECT 1 FROM payroll.pyr_holiday WHERE phd_date=$1
  AND phd_descr IS NOT DISTINCT FROM $2::varchar AND phd_status IS NOT DISTINCT FROM $3::varchar AND phd_year IS NOT DISTINCT FROM $4::int)`,
			d, nullable(r[ix["MPH_DESCR"]]), nullable(r[ix["MPH_STATUS"]]), year)
		return "", err
	})
	// T033h: DstRows = rows of this run (loadTable), not count(*) of the table: a holiday added in the app
	// must not fail every later load.
	return rep, err
}

// lockedPeriods caches the status of a (yymm, division) period of the company when it is APPROVED or CLOSED
// (payroll_etl may read pp_status, 000029). "" = no period, OPEN or DRAFT: the input may still change.
type lockedPeriods struct {
	ctx     context.Context
	tx      *sql.Tx
	company int16
	seen    map[string]string
}

func newLockedPeriods(ctx context.Context, tx *sql.Tx, company int16) *lockedPeriods {
	return &lockedPeriods{ctx: ctx, tx: tx, company: company, seen: map[string]string{}}
}

func (c *lockedPeriods) status(yymm, div string) (string, error) {
	k := yymm + "/" + div
	if v, ok := c.seen[k]; ok {
		return v, nil
	}
	// Same run advisory lock as run.Lock / approve (D-39): an approve that hashes the input waits for this load to
	// commit, and a load that starts after the approve sees APPROVED (D-54).
	if _, err := c.tx.ExecContext(c.ctx, `SELECT pg_advisory_xact_lock(hashtext('payroll.run'), hashtext($1))`,
		fmt.Sprintf("%d:%s:%s", c.company, yymm, div)); err != nil {
		return "", fmt.Errorf("run lock %s/%s: %w", yymm, div, err)
	}
	var st string
	err := c.tx.QueryRowContext(c.ctx, `SELECT COALESCE(max(pp_status::text), '') FROM payroll.pyr_period
WHERE pp_company_id=$1 AND pp_yymm=$2 AND pp_division=$3 AND pp_status IN ('APPROVED','CLOSED')`, c.company, yymm, div).Scan(&st)
	if err != nil {
		return "", err
	}
	c.seen[k] = st
	return st, nil
}

// frozenRow handles a source row of an APPROVED/CLOSED period, which is never written (D-54; fn_guard_closed rejects
// CLOSED, an APPROVED period would be approved on stale input): sameSQL must return one boolean, true when the stored
// row equals the source. Identical = loaded (idempotent re-run), missing or different = exception.
func frozenRow(ctx context.Context, tx *sql.Tx, status, yymm, div, what, sameSQL string, args ...any) (string, error) {
	var same bool
	err := tx.QueryRowContext(ctx, sameSQL, args...).Scan(&same)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Sprintf("periode %s/%s %s, baris belum ada (tidak boleh ditambah): %s", yymm, div, status, what), nil
	case err != nil:
		return "", err
	case !same:
		return fmt.Sprintf("periode %s/%s %s, baris beda dari yang dimuat (tidak diubah): %s", yymm, div, status, what), nil
	}
	return "", nil
}

// LoadAddition fills pyr_addition with source LEGACY (MPA_*). A row of an APPROVED/CLOSED period is never written
// (T009e8, D-54, frozenRow): identical counts as loaded (re-run after salary-legacy closed the period), else exception.
func LoadAddition(ctx context.Context, tx *sql.Tx, src *Table, company int16) (TableReport, error) {
	lp := newLockedPeriods(ctx, tx, company)
	return loadTable(src, []string{"MPA_YYMM", "MPA_NIK", "MPA_NAMA", "MPA_COMPNT_TYPE", "MPA_COMPNT_ID", "MPA_COMPNT_NAME",
		"MPA_COMPNT_STS", "MPA_COMPNT_TAX", "MPA_AMOUNT", "MPA_REMARKS", "MPA_DIVISION"}, func(r []string, ix map[string]int, _ int) (string, error) {
		id, err := atoi(r[ix["MPA_COMPNT_ID"]])
		if err != nil {
			return "", fmt.Errorf("MPA_COMPNT_ID %q", r[ix["MPA_COMPNT_ID"]])
		}
		var tax any
		if v := r[ix["MPA_COMPNT_TAX"]]; v != "" {
			if tax, err = atoi(v); err != nil {
				return "", fmt.Errorf("MPA_COMPNT_TAX %q", v)
			}
		}
		amount := r[ix["MPA_AMOUNT"]]
		if amount == "" {
			amount = "0" // pa_amount NOT NULL; legacy kolom nullable
		}
		yymm, div := r[ix["MPA_YYMM"]], r[ix["MPA_DIVISION"]]
		st, err := lp.status(yymm, div)
		if err != nil {
			return "", err
		}
		if st != "" {
			return frozenRow(ctx, tx, st, yymm, div, fmt.Sprintf("nik %s id %d", r[ix["MPA_NIK"]], id), `
SELECT pa_source = $13 AND pa_nama IS NOT DISTINCT FROM $7 AND pa_compnt_name IS NOT DISTINCT FROM $8 AND pa_compnt_sts IS NOT DISTINCT FROM $9
  AND pa_compnt_tax IS NOT DISTINCT FROM $10::smallint AND pa_amount = round($11::numeric, 2) AND pa_remarks IS NOT DISTINCT FROM $12
FROM payroll.pyr_addition
WHERE pa_company_id=$1 AND pa_yymm=$2 AND pa_nik=$3 AND pa_division=$4 AND pa_type=$5::payroll.comp_type AND pa_id=$6`,
				company, yymm, r[ix["MPA_NIK"]], div, compType(r[ix["MPA_COMPNT_TYPE"]]), id,
				nullable(r[ix["MPA_NAMA"]]), nullable(r[ix["MPA_COMPNT_NAME"]]), nullable(r[ix["MPA_COMPNT_STS"]]), tax, amount,
				nullable(r[ix["MPA_REMARKS"]]), LegacyAdditionLabel)
		}
		// Since 000049 p_etl may only write LEGACY (or D-64 dummy) rows: a row of the same key owned by the app (MANUAL/UPLOAD/LOAN)
		// is an exception, not an RLS error that would roll back the whole load (T033g5).
		var curSrc, curBy sql.NullString
		switch err := tx.QueryRowContext(ctx, `SELECT pa_source, created_by FROM payroll.pyr_addition
WHERE pa_company_id=$1 AND pa_yymm=$2 AND pa_nik=$3 AND pa_division=$4 AND pa_type=$5::payroll.comp_type AND pa_id=$6`,
			company, yymm, r[ix["MPA_NIK"]], div, compType(r[ix["MPA_COMPNT_TYPE"]]), id).Scan(&curSrc, &curBy); {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return "", err
		case curSrc.String != LegacyAdditionLabel && curBy.String != DummyMarker:
			return fmt.Sprintf("periode %s/%s baris milik app (source %s), tidak ditimpa ETL: nik %s id %d", yymm, div, curSrc.String, r[ix["MPA_NIK"]], id), nil
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO payroll.pyr_addition (pa_company_id, pa_yymm, pa_nik, pa_division, pa_type, pa_id, pa_nama, pa_compnt_name, pa_compnt_sts,
  pa_compnt_tax, pa_amount, pa_remarks, pa_source)
VALUES ($1,$2,$3,$4,$5::payroll.comp_type,$6,$7,$8,$9,$10,$11::numeric,$12,$13)
ON CONFLICT (pa_company_id, pa_yymm, pa_nik, pa_type, pa_id, pa_division) DO UPDATE SET pa_nama=EXCLUDED.pa_nama,
  pa_compnt_name=EXCLUDED.pa_compnt_name, pa_compnt_sts=EXCLUDED.pa_compnt_sts, pa_compnt_tax=EXCLUDED.pa_compnt_tax,
  pa_amount=EXCLUDED.pa_amount, pa_remarks=EXCLUDED.pa_remarks`,
			company, r[ix["MPA_YYMM"]], r[ix["MPA_NIK"]], r[ix["MPA_DIVISION"]], compType(r[ix["MPA_COMPNT_TYPE"]]), id,
			nullable(r[ix["MPA_NAMA"]]), nullable(r[ix["MPA_COMPNT_NAME"]]), nullable(r[ix["MPA_COMPNT_STS"]]), tax, amount,
			nullable(r[ix["MPA_REMARKS"]]), LegacyAdditionLabel)
		return "", err
	})
}

// LoadAbnormalPremi fills pyr_abnormal_premi (MPAP_*).
func LoadAbnormalPremi(ctx context.Context, tx *sql.Tx, src *Table, company int16) (TableReport, error) {
	return loadTable(src, []string{"MPAP_YYMM", "MPAP_NIK", "MPAP_DATE", "MPAP_CODE", "MPAP_DIVISION", "MPAP_NAMA", "MPAP_DEPT"}, func(r []string, ix map[string]int, _ int) (string, error) {
		d, err := reqDate("MPAP_DATE", r[ix["MPAP_DATE"]])
		if err != nil {
			return "", err
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO payroll.pyr_abnormal_premi (pap_company_id, pap_yymm, pap_nik, pap_date, pap_code, pap_division, pap_nama, pap_dept)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT (pap_company_id, pap_yymm, pap_nik, pap_date, pap_code, pap_division) DO UPDATE SET pap_nama=EXCLUDED.pap_nama, pap_dept=EXCLUDED.pap_dept`,
			company, r[ix["MPAP_YYMM"]], r[ix["MPAP_NIK"]], d, r[ix["MPAP_CODE"]], r[ix["MPAP_DIVISION"]],
			nullable(r[ix["MPAP_NAMA"]]), nullable(r[ix["MPAP_DEPT"]]))
		return "", err
	})
}

// LoadBatalPremi fills pyr_batal_premi (MPBP_*).
func LoadBatalPremi(ctx context.Context, tx *sql.Tx, src *Table) (TableReport, error) {
	return loadTable(src, []string{"MPBP_CODE", "MPBP_BERAS", "MPBP_ABNORMAL"}, func(r []string, ix map[string]int, _ int) (string, error) {
		_, err := tx.ExecContext(ctx, `
INSERT INTO payroll.pyr_batal_premi (pbp_code, pbp_beras, pbp_abnormal) VALUES ($1,$2,$3)
ON CONFLICT (pbp_code) DO UPDATE SET pbp_beras=EXCLUDED.pbp_beras, pbp_abnormal=EXCLUDED.pbp_abnormal`,
			r[ix["MPBP_CODE"]], nullable(r[ix["MPBP_BERAS"]]), nullable(r[ix["MPBP_ABNORMAL"]]))
		return "", err
	})
}

// RunInputs loads the rule & input tables in ONE transaction and logs each table in pyr_migration_log.
func RunInputs(ctx context.Context, db *sql.DB, src Source, o InputOptions) ([]TableReport, error) {
	read := func(names ...string) (map[string]*Table, error) {
		out := map[string]*Table{}
		for _, n := range names {
			t, err := src.Read(n)
			if err != nil {
				return nil, err
			}
			out[n] = t
		}
		return out, nil
	}
	tb, err := read(TableStaticValue, TableAttdDays, TableSubsidiPPh, TableTaxAdj, TableHoliday, TableAddition, TableAbnormalPremi, TableBatalPremi)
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

	steps := []func() (TableReport, error){
		func() (TableReport, error) { return LoadRuleConstants(ctx, tx, o.CompanyID) }, // rule_set 1 dulu (FK)
		func() (TableReport, error) { return LoadStaticValues(ctx, tx, tb[TableStaticValue]) },
		func() (TableReport, error) { return LoadAttdDays(ctx, tx, tb[TableAttdDays], o.CompanyID) },
		func() (TableReport, error) { return LoadSubsidiPPh(ctx, tx, tb[TableSubsidiPPh], o.CompanyID) },
		func() (TableReport, error) {
			return LoadSubsidyRules(ctx, tx, tb[TableSubsidiPPh], o.CompanyID, o.AllowRetire)
		},
		func() (TableReport, error) { return LoadTaxAdj(ctx, tx, tb[TableTaxAdj], o.CompanyID) },
		func() (TableReport, error) { return LoadHoliday(ctx, tx, tb[TableHoliday]) },
		func() (TableReport, error) { return LoadAddition(ctx, tx, tb[TableAddition], o.CompanyID) },
		func() (TableReport, error) { return LoadAbnormalPremi(ctx, tx, tb[TableAbnormalPremi], o.CompanyID) },
		func() (TableReport, error) { return LoadBatalPremi(ctx, tx, tb[TableBatalPremi]) },
	}
	reps := make([]TableReport, 0, len(steps))
	for _, s := range steps {
		r, err := s()
		if err != nil {
			return reps, err
		}
		if err := logReport(ctx, tx, o.CompanyID, r); err != nil {
			return append(reps, r), err
		}
		reps = append(reps, r)
	}
	if err := checkExpected(reps, o); err != nil {
		return reps, err
	}
	if err := auditRuleSet(ctx, tx, o.CompanyID, reps); err != nil {
		return reps, err
	}
	return reps, tx.Commit()
}

// auditRuleSet records the legacy rule set load (pyr_rule_set/pyr_rule_constant/pyr_static_value, rule set 1) as one
// ETL_RULE_SET audit row (T165, D-105): rule changes are audited, the ETL path included.
func auditRuleSet(ctx context.Context, tx *sql.Tx, company int16, reps []TableReport) error {
	var consts, statics int
	checksum := "-"
	for _, r := range reps {
		switch r.Table {
		case "pyr_rule_constant":
			consts = r.DstRows
		case TableStaticValue:
			statics, checksum = r.DstRows, r.Checksum
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payroll.pyr_audit_log (pal_actor, pal_action, pal_entity, pal_entity_key, pal_after, pal_company_id)
VALUES ('etl','ETL_RULE_SET','pyr_rule_set',$1,jsonb_build_object('constants',$2::int,'static_values',$3::int,'checksum',$4::text),$5)`,
		fmt.Sprint(legacyRuleSetID), consts, statics, checksum, company); err != nil {
		return fmt.Errorf("audit rule set: %w", err)
	}
	return nil
}

// checkExpected rejects a source whose size differs from the production figure given in o (0 = unchecked).
func checkExpected(reps []TableReport, o InputOptions) error {
	want := map[string]int{TableAddition: o.ExpectAddition, TableAbnormalPremi: o.ExpectAbnormal}
	for _, r := range reps {
		if n := want[r.Table]; n > 0 && r.SrcRows != n {
			return fmt.Errorf("%s: %d baris, diharapkan %d", r.Table, r.SrcRows, n)
		}
	}
	return nil
}
