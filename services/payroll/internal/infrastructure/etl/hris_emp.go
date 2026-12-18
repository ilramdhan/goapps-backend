package etl

import "time"

// HRISEmpRow is one raw row of MGTHRIS.HM_EMP_DATA (+ division name from HM_DIVISION and bank name from
// HM_BANK) as read by the live employee sync (D-109, T181). Values are as stored in HRIS: no trimming,
// cleaning or mapping (NPWP/KTP rules, sts_payroll mapping etc. belong to the sync plan, T182).
// KTPNo, NPWP, BankAcnt and BankAcntName are PII: never log them (D-17).
type HRISEmpRow struct {
	SysID        string // HMEMD_SYS_ID (MGTSLO<n> / MGTJKT<n>)
	NIK          string // HMEMD_NIK
	Name         string // HMEMD_NAME
	CompanyID    string // HMEMD_HMCOMP_COMP_ID (HRIS company code, e.g. "MGT")
	Division     string // HM_DIVISION.HMDIV_DIV_NAME (SOLO / JAKARTA); "" = no division row
	DeptID       string // HMEMD_HMDEP_DEPT_ID (report only, D-109 (7))
	SectionID    string // HMEMD_HMSEC_SECT_ID (report only, D-109 (7))
	BirthDate    *time.Time
	JoinDate     *time.Time
	ResignDate   *time.Time
	KTPNo        string // HMEMD_KTP_NO
	NPWP         string // HMEMD_NPWP
	Email        string // HMEMD_EMAIL
	BankSysID    string // HMEMD_HMB_SYS_ID
	BankName     string // HM_BANK.HMB_NAME via HMEMD_HMB_SYS_ID
	BankAcnt     string // HMEMD_BANK_ACNT
	BankAcntName string // HMEMD_BANK_ACNT_NAME
	BankBranch   string // HMEMD_BANK_BRANCH
	StsPayroll   string // HMEMD_STS_PAYROLL (1 = active payroll, D-109 (4)); raw text
	StsBonus     string // HMEMD_STS_BONUS; raw text ("" = NULL)
	BPJSTKNo     string // HMEMD_BPJS_TK_NO
	BPJSKesNo    string // HMEMD_BPJS_KES_NO
}
