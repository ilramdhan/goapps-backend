package oracle

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/mutugading/goapps-backend/services/payroll/internal/infrastructure/etl"
)

// sqlEmployees reads the HRIS employee master for the live sync (D-109, T181): raw column values of
// HM_EMP_DATA, the division name (HM_DIVISION) and the bank name (HM_BANK). LEFT JOINs keep an employee whose
// division/bank row is missing (NULL → ""). The optional WHERE (bind :1 = HRIS company code HMEMD_HMCOMP_COMP_ID) is
// added when a company is given; empty = all companies. Every status/PII value is selected as stored; mapping and cleaning belong to the sync plan.
const sqlEmployeesFmt = `SELECT e.hmemd_sys_id,
       e.hmemd_nik,
       e.hmemd_name,
       e.hmemd_hmcomp_comp_id,
       dv.hmdiv_div_name,
       e.hmemd_hmdep_dept_id,
       e.hmemd_hmsec_sect_id,
       e.hmemd_birth_date,
       e.hmemd_join_date,
       e.hmemd_resign_date,
       e.hmemd_ktp_no,
       e.hmemd_npwp,
       e.hmemd_email,
       e.hmemd_hmb_sys_id,
       b.hmb_name,
       e.hmemd_bank_acnt,
       e.hmemd_bank_acnt_name,
       e.hmemd_bank_branch,
       e.hmemd_sts_payroll,
       e.hmemd_sts_bonus,
       e.hmemd_bpjs_tk_no,
       e.hmemd_bpjs_kes_no
FROM   mgthris.hm_emp_data e
LEFT   JOIN mgthris.hm_division dv ON dv.hmdiv_div_id = e.hmemd_hmdiv_div_id
LEFT   JOIN mgthris.hm_bank     b  ON b.hmb_sys_id    = e.hmemd_hmb_sys_id
%sORDER  BY e.hmemd_nik, e.hmemd_sys_id`

var (
	sqlEmployeesAll     = fmt.Sprintf(sqlEmployeesFmt, "")
	sqlEmployeesCompany = fmt.Sprintf(sqlEmployeesFmt, "WHERE  e.hmemd_hmcomp_comp_id = :1\n")
)

// EmpSource reads the HRIS employee master (read-only).
type EmpSource struct{ c *Client }

// NewEmpSource returns the reader for client c.
func NewEmpSource(c *Client) *EmpSource { return &EmpSource{c: c} }

// Employees returns every HM_EMP_DATA row of the HRIS company code hrisCompany (e.g. "MGT"; "" = all), active
// and inactive alike, ordered by NIK then sys_id. Raw values only (D-109 (1)).
func (s *EmpSource) Employees(ctx context.Context, hrisCompany string) ([]etl.HRISEmpRow, error) {
	ctx, cancel := context.WithTimeout(ctx, QueryTimeout)
	defer cancel()
	q, args := sqlEmployeesAll, []any(nil)
	if hrisCompany != "" {
		q, args = sqlEmployeesCompany, []any{hrisCompany}
	}
	rows, err := s.c.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("oracle query: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only cursor
	var out []etl.HRISEmpRow
	for rows.Next() {
		r, err := scanEmp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanEmp(sc scanner) (etl.HRISEmpRow, error) {
	var (
		sys, nik, name, comp, div, dept, sect       sql.NullString
		birth, join, resign                         sql.NullTime
		ktp, npwp, email, bankID, bankName, acnt    sql.NullString
		acntName, branch, stsPay, stsBonus, tk, kes sql.NullString
	)
	if err := sc.Scan(&sys, &nik, &name, &comp, &div, &dept, &sect, &birth, &join, &resign,
		&ktp, &npwp, &email, &bankID, &bankName, &acnt, &acntName, &branch, &stsPay, &stsBonus, &tk, &kes); err != nil {
		return etl.HRISEmpRow{}, fmt.Errorf("scan hris employee: %w", err)
	}
	return etl.HRISEmpRow{
		SysID: sys.String, NIK: nik.String, Name: name.String, CompanyID: comp.String, Division: div.String,
		DeptID: dept.String, SectionID: sect.String,
		BirthDate: calDate(birth), JoinDate: calDate(join), ResignDate: calDate(resign),
		KTPNo: ktp.String, NPWP: npwp.String, Email: email.String,
		BankSysID: bankID.String, BankName: bankName.String, BankAcnt: acnt.String, BankAcntName: acntName.String,
		BankBranch: branch.String, StsPayroll: stsPay.String, StsBonus: stsBonus.String,
		BPJSTKNo: tk.String, BPJSKesNo: kes.String,
	}, nil
}

// calDate keeps the calendar date of an Oracle DATE (the driver tags the wall clock as UTC) at 00:00 UTC, so
// it does not shift with the host zone; NULL = nil.
func calDate(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	y, m, d := t.Time.Date()
	v := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return &v
}
