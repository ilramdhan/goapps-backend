// Package empsyncdb applies the HRIS employee sync plan (empsync, D-109, T183) to pyr_employee as payroll_etl.
package empsyncdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/mutugading/goapps-backend/services/payroll/internal/application/empsync"
	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/etl"
	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/postgres"
)

// Actor values written by the sync (D-109 (8)). pyr_audit_log for payroll_etl only accepts actor 'etl' and
// ETL_* actions (policy p_etl_ins, 000032/000037); updated_by/created_by carry SyncHRISActor.
const (
	SyncHRISActor        = "SYNC_HRIS"
	empSyncAuditActor    = "etl"
	ActionHRISEmpUpdate  = "ETL_HRIS_EMP_UPDATE"
	ActionHRISEmpCreate  = "ETL_HRIS_EMP_CREATE"
	empSyncAuditEntity   = "pyr_employee"
	DefaultSyncMaxUpdate = 50
)

// ErrSyncMaxUpdate is returned by SyncHRISEmp with Apply when the plan writes more employees than MaxUpdate.
var ErrSyncMaxUpdate = errors.New("empsync: jumlah karyawan yang diubah/dibuat melebihi -max-update")

// HRISEmpSource reads the HRIS employee master (oracle.EmpSource; a fake in tests).
type HRISEmpSource interface {
	Employees(ctx context.Context, hrisCompany string) ([]etl.HRISEmpRow, error)
}

// SyncHRISEmpOptions configures one sync run.
type SyncHRISEmpOptions struct {
	CompanyID   int16
	HRISCompany string // HMEMD_HMCOMP_COMP_ID; "" = pyr_company.pco_code of CompanyID
	Division    string // "" = all divisions of the company
	Apply       bool   // false = dry-run (read only)
	MaxUpdate   int    // cap on updates+drafts written with Apply; 0 = DefaultSyncMaxUpdate
	EncKey      string // PAYROLL_PII_KEY (bind parameter only, D-17)
	HMACKey     string // PAYROLL_PII_HMAC_KEY
}

// SyncHRISEmpResult is the JSON report of one run: counts, NIK and field names only; PII values are masked (D-17).
type SyncHRISEmpResult struct {
	CompanyID   int16          `json:"company_id"`
	HRISCompany string         `json:"hris_company"`
	Division    string         `json:"division,omitempty"`
	Apply       bool           `json:"apply"`
	Applied     bool           `json:"applied"`
	HRISRows    int            `json:"hris_rows"`
	PayrollRows int            `json:"payroll_rows"`
	MaxUpdate   int            `json:"max_update"`
	OverLimit   bool           `json:"over_limit"`
	Counts      map[string]int `json:"counts"`
	Plan        empsync.Plan   `json:"plan"`
}

// Writes is the number of employees the plan writes (updates + drafts), compared with MaxUpdate.
func (r SyncHRISEmpResult) Writes() int { return len(r.Plan.Updates) + len(r.Plan.Creates) }

// SyncHRISEmp reads HRIS and pyr_employee of one company, plans the sync (empsync.BuildPlan → Prepare → division filter) and,
// with Apply, writes it in one transaction: UPDATE changed columns (PII re-encrypted, pe_npwp_hash,
// pe_version+1, updated_by SYNC_HRIS), INSERT drafts (+ pyr_employee_nik_hist source HRIS) and one
// pyr_audit_log row per employee. Without Apply nothing is written. A plan over MaxUpdate is rejected with
// ErrSyncMaxUpdate (the Result is still returned for the report).
func SyncHRISEmp(ctx context.Context, db *sql.DB, src HRISEmpSource, o SyncHRISEmpOptions) (res SyncHRISEmpResult, err error) {
	if o.EncKey == "" || o.HMACKey == "" {
		return SyncHRISEmpResult{}, errors.New("empsync: kunci PII (PAYROLL_PII_KEY, PAYROLL_PII_HMAC_KEY) wajib")
	}
	if o.MaxUpdate <= 0 {
		o.MaxUpdate = DefaultSyncMaxUpdate
	}
	res = SyncHRISEmpResult{CompanyID: o.CompanyID, Division: o.Division, Apply: o.Apply, MaxUpdate: o.MaxUpdate}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !o.Apply})
	if err != nil {
		return res, err
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, rbErr)
		}
	}()
	if res.HRISCompany, err = syncHRISCompany(ctx, tx, o); err != nil {
		return res, err
	}
	hris, err := src.Employees(ctx, res.HRISCompany)
	if err != nil {
		return res, fmt.Errorf("baca HRIS: %w", err)
	}
	hris = onlyHRISCompany(hris, res.HRISCompany)
	cur, versions, err := loadEmpSyncCurrent(ctx, tx, o)
	if err != nil {
		return res, err
	}
	res.HRISRows, res.PayrollRows = len(hris), len(cur)
	res.Plan = empsync.Prepare(empsync.BuildPlan(hris, cur)).ForDivision(o.Division)
	res.Counts = res.Plan.Counts()
	res.OverLimit = res.Writes() > o.MaxUpdate
	if !o.Apply {
		return res, nil
	}
	if res.OverLimit {
		return res, fmt.Errorf("%w: %d > %d", ErrSyncMaxUpdate, res.Writes(), o.MaxUpdate)
	}
	if err = applyEmpSync(ctx, tx, o, res.Plan, versions); err != nil {
		return res, err
	}
	if err = tx.Commit(); err != nil {
		return res, err
	}
	res.Applied = true
	return res, nil
}

// syncHRISCompany maps the payroll company to the HRIS company code (text, e.g. "MGT"): the explicit option, else
// pyr_company.pco_code.
func syncHRISCompany(ctx context.Context, tx *sql.Tx, o SyncHRISEmpOptions) (string, error) {
	if c := strings.TrimSpace(o.HRISCompany); c != "" {
		return c, nil
	}
	var code string
	err := tx.QueryRowContext(ctx, `SELECT pco_code FROM payroll.pyr_company WHERE pco_company_id = $1`, o.CompanyID).Scan(&code)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("company %d tidak ada di pyr_company", o.CompanyID)
	}
	return strings.TrimSpace(code), err
}

// onlyHRISCompany drops rows of another HRIS company (defensive: the reader already filters by company).
func onlyHRISCompany(rows []etl.HRISEmpRow, code string) []etl.HRISEmpRow {
	out := rows[:0:0]
	for _, r := range rows {
		if strings.TrimSpace(r.CompanyID) == code {
			out = append(out, r)
		}
	}
	return out
}

func decEmpSQL(col string) string {
	return `CASE WHEN ` + col + ` IS NULL THEN '' ELSE payroll.pgp_sym_decrypt(` + col + `, $1::text) END`
}

// empSyncCurrentSQL reads every employee of company $2 with PII decrypted in memory only ($1 = key, bind parameter).
var empSyncCurrentSQL = `SELECT pe_id, pe_version, COALESCE(pe_hris_sys_id,''), pe_nik, pe_division, pe_nama, COALESCE(pe_email,''),
  COALESCE(pe_dept_id,''), COALESCE(pe_section_id,''),
  COALESCE(to_char(pe_birth_date,'YYYY-MM-DD'),''), COALESCE(to_char(pe_date_join,'YYYY-MM-DD'),''),
  COALESCE(to_char(pe_resign_date,'YYYY-MM-DD'),''),
  ` + decEmpSQL("pe_ktp_enc") + `, ` + decEmpSQL("pe_npwp_enc") + `,
  COALESCE(pe_bank,''), ` + decEmpSQL("pe_bank_acnt_enc") + `, COALESCE(pe_bank_acnt_name,''), COALESCE(pe_bank_branch,''),
  pe_sts_payroll, pe_sts_bonus
FROM payroll.pyr_employee WHERE pe_company_id = $2 ORDER BY pe_id`

func loadEmpSyncCurrent(ctx context.Context, tx *sql.Tx, o SyncHRISEmpOptions) ([]empsync.CurrentEmp, map[int64]int, error) {
	q := empSyncCurrentSQL
	if o.Apply {
		q += ` FOR UPDATE` // nobody changes these rows between plan and write
	}
	rows, err := tx.QueryContext(ctx, q, o.EncKey, o.CompanyID)
	if err != nil {
		return nil, nil, fmt.Errorf("baca pyr_employee: %w", scrubPG(err))
	}
	defer rows.Close() //nolint:errcheck // read cursor; rows.Err is checked
	var out []empsync.CurrentEmp
	versions := map[int64]int{}
	for rows.Next() {
		var c empsync.CurrentEmp
		var ver int
		var bonus sql.NullInt16
		if err := rows.Scan(&c.ID, &ver, &c.HRISSysID, &c.NIK, &c.Division, &c.Name, &c.Email, &c.DeptID, &c.SectionID,
			&c.BirthDate, &c.JoinDate, &c.ResignDate, &c.KTP, &c.NPWP, &c.Bank, &c.BankAcnt, &c.BankAcntName,
			&c.BankBranch, &c.StsPayroll, &bonus); err != nil {
			return nil, nil, fmt.Errorf("baca pyr_employee: %w", scrubPG(err))
		}
		if bonus.Valid {
			c.StsBonus = &bonus.Int16
		}
		versions[c.ID] = ver
		out = append(out, c)
	}
	return out, versions, rows.Err()
}

// scrubPG keeps only the SQLSTATE of a database error: messages can echo bound PII values.
func scrubPG(err error) error {
	var s interface{ SQLState() string }
	if errors.As(err, &s) {
		return fmt.Errorf("sqlstate %s", s.SQLState())
	}
	return err
}

func applyEmpSync(ctx context.Context, tx *sql.Tx, o SyncHRISEmpOptions, p empsync.Plan, versions map[int64]int) error {
	for _, u := range p.Updates {
		if err := applyEmpUpdate(ctx, tx, o, u, versions[u.EmpID]); err != nil {
			return fmt.Errorf("update emp_id %d (NIK %s): %w", u.EmpID, u.NIK, err)
		}
	}
	for _, c := range p.Creates {
		if err := applyEmpCreate(ctx, tx, o, c); err != nil {
			return fmt.Errorf("draft NIK %s %s: %w", c.NIK, c.Division, err)
		}
	}
	return nil
}

// empSyncSet returns the SET fragment of one change; values are bind parameters $n (fixed column names only).
func empSyncSet(o SyncHRISEmpOptions, c empsync.Change, n int) (string, []any, error) {
	p := "$" + strconv.Itoa(n)
	switch c.Field {
	case empsync.FieldHRISSysID:
		return "pe_hris_sys_id = " + p, []any{c.New}, nil
	case empsync.FieldName:
		return "pe_nama = " + p, []any{c.New}, nil
	case empsync.FieldEmail:
		return "pe_email = NULLIF(" + p + ",'')", []any{c.New}, nil
	case empsync.FieldBirthDate, empsync.FieldJoinDate, empsync.FieldResignDate:
		return "pe_" + c.Field + " = " + p + "::date", []any{c.New}, nil
	case empsync.FieldBank, empsync.FieldBankAcntName, empsync.FieldBankBranch:
		return "pe_" + c.Field + " = " + p, []any{c.New}, nil
	case empsync.FieldKTP, empsync.FieldBankAcnt:
		return "pe_" + c.Field + "_enc = payroll.pgp_sym_encrypt(" + p + "::text, $" + strconv.Itoa(n+1) + "::text)",
			[]any{c.New, o.EncKey}, nil
	case empsync.FieldNPWP:
		return "pe_npwp_enc = payroll.pgp_sym_encrypt(" + p + "::text, $" + strconv.Itoa(n+1) + "::text), pe_npwp_hash = $" +
			strconv.Itoa(n+2), []any{c.New, o.EncKey, postgres.NPWPHash([]byte(o.HMACKey), c.New)}, nil
	case empsync.FieldStsBonus:
		v, err := strconv.ParseInt(c.New, 10, 16)
		if err != nil {
			return "", nil, fmt.Errorf("sts_bonus: %w", err)
		}
		return "pe_sts_bonus = " + p, []any{int16(v)}, nil
	default:
		// NIK changes are held by empsync.Prepare (D-110); anything else is a programming error.
		return "", nil, fmt.Errorf("kolom %q tidak boleh ditulis sync", c.Field)
	}
}

func applyEmpUpdate(ctx context.Context, tx *sql.Tx, o SyncHRISEmpOptions, u empsync.Update, version int) error {
	sets := make([]string, 0, len(u.Changes)+3)
	args := []any{u.EmpID, version, SyncHRISActor}
	for _, c := range u.Changes {
		s, a, err := empSyncSet(o, c, len(args)+1)
		if err != nil {
			return err
		}
		sets = append(sets, s)
		args = append(args, a...)
	}
	// SET items are fixed column names from empSyncSet; values are bind parameters.
	q := `UPDATE payroll.pyr_employee SET ` + strings.Join(sets, ", ") + //nolint:gosec // see above
		`, pe_version = pe_version + 1, updated_by = $3, updated_at = now() WHERE pe_id = $1 AND pe_version = $2`
	r, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return scrubPG(err)
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("baris berubah saat sync (pe_version): %d baris", n)
	}
	after, err := json.Marshal(map[string]any{"source": "HRIS", "hrissysid": u.HRISSysID, "changes": u.Changes})
	if err != nil {
		return err
	}
	return writeEmpSyncAudit(ctx, tx, o.CompanyID, ActionHRISEmpUpdate, u.EmpID, u.Division, after)
}

const empSyncCreateSQL = `INSERT INTO payroll.pyr_employee (
  pe_company_id, pe_division, pe_nik, pe_nama, pe_email, pe_birth_date, pe_date_join, pe_resign_date,
  pe_ktp_enc, pe_npwp_enc, pe_npwp_hash, pe_bank, pe_bank_branch, pe_bank_acnt_enc, pe_bank_acnt_name,
  pe_sts_payroll, pe_sts_bonus, pe_orion_sub_acnt, pe_hris_sys_id, created_by)
VALUES ($2, $3, $4, $5, NULLIF($6,''), NULLIF($7,'')::date, NULLIF($8,'')::date, NULLIF($9,'')::date,
  CASE WHEN $10::text = '' THEN NULL ELSE payroll.pgp_sym_encrypt($10::text, $1::text) END,
  CASE WHEN $11::text = '' THEN NULL ELSE payroll.pgp_sym_encrypt($11::text, $1::text) END,
  $12, NULLIF($13,''), NULLIF($14,''),
  CASE WHEN $15::text = '' THEN NULL ELSE payroll.pgp_sym_encrypt($15::text, $1::text) END,
  NULLIF($16,''), $17, $18, $19, $20, $21)
RETURNING pe_id`

func applyEmpCreate(ctx context.Context, tx *sql.Tx, o SyncHRISEmpOptions, c empsync.Create) error {
	var bonus any
	if c.StsBonus != nil {
		bonus = *c.StsBonus
	}
	var id int64
	if err := tx.QueryRowContext(ctx, empSyncCreateSQL, o.EncKey, o.CompanyID, c.Division, c.NIK, c.Name, c.Email,
		c.BirthDate, c.JoinDate, c.ResignDate, c.KTP, c.NPWP, postgres.NPWPHash([]byte(o.HMACKey), c.NPWP),
		c.Bank, c.BankBranch, c.BankAcnt, c.BankAcntName, c.StsPayroll, bonus, c.OrionSubAcnt, c.HRISSysID,
		SyncHRISActor).Scan(&id); err != nil {
		return scrubPG(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payroll.pyr_employee_nik_hist (penh_employee_id, penh_nik, penh_valid_from, penh_source)
VALUES ($1, $2, COALESCE(NULLIF($3,'')::date, CURRENT_DATE), 'HRIS') ON CONFLICT DO NOTHING`, id, c.NIK, c.JoinDate); err != nil {
		return fmt.Errorf("nik_hist: %w", scrubPG(err))
	}
	after, err := json.Marshal(map[string]any{"source": "HRIS", "draft": c})
	if err != nil {
		return err
	}
	return writeEmpSyncAudit(ctx, tx, o.CompanyID, ActionHRISEmpCreate, id, c.Division, after)
}

// writeEmpSyncAudit appends one pyr_audit_log row; after is already masked (Change/Create JSON never carry PII, D-17).
func writeEmpSyncAudit(ctx context.Context, tx *sql.Tx, company int16, action string, empID int64, div string, after []byte) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO payroll.pyr_audit_log (pal_actor, pal_action, pal_entity, pal_entity_key, pal_division, pal_after, pal_company_id)
VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7)`, empSyncAuditActor, action, empSyncAuditEntity, strconv.FormatInt(empID, 10), div, string(after), company); err != nil {
		return fmt.Errorf("audit: %w", scrubPG(err))
	}
	return nil
}
