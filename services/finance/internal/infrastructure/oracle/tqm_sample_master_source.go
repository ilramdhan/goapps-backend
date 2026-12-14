package oracle

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// TqmFreeTextSource names one free-text legacy column and the lookup category it feeds (Q011, LEGACY-MAP L6).
type TqmFreeTextSource struct {
	Table    string
	Column   string
	Category string
}

// TqmFreeTextSources is the closed allow-list of free-text columns profiled for the lookup proposal.
// Names verified against ALL_TAB_COLUMNS (owner MGTDAT). Never built from user input.
var TqmFreeTextSources = []TqmFreeTextSource{
	{"MGT_CDM", "CDM_MGT_TYPE", "SAMPLE_FORM"},
	{"MGT_CDM", "CDM_CUST_POLYMER", "POLYMER"},
	{"MGT_CDM", "CDM_MGT_POLYMER", "POLYMER"},
	{"MGT_CDM", "CDM_CUST_LUSTER", "LUSTER"},
	{"MGT_CDM", "CDM_MGT_LUSTER", "LUSTER"},
	{"MGT_CDM", "CDM_CUST_CROSS_SECTION", "CROSS_SECTION"},
	{"MGT_CDM", "CDM_MGT_CROSS_SECTION", "CROSS_SECTION"},
	{"MGT_CDM", "CDM_CUST_FASTNESS", "FASTNESS"},
	{"MGT_CDM", "CDM_MGT_FASTNESS", "FASTNESS"},
	{"MGT_CDM", "CDM_CUST_END_APPLICATION", "END_USE"},
	{"MGT_CDM", "CDM_MGT_END_APPLICATION", "END_USE"},
	{"MGT_CDM", "CDM_CUST_MATCHING", "MATCHING"},
	{"MGT_CDM", "CDM_MGT_MATCHING", "MATCHING"},
	{"MGT_CDM", "CDM_CUST_LIGHT_SOURCE", "LIGHT_SOURCE"},
	{"MGT_CDM", "CDM_MGT_LIGHT_SOURCE", "LIGHT_SOURCE"},
	{"MGT_CDM_SEND_TO_MARKETING", "CDMM_SUBJECT", "SEND_SUBJECT"},
	{"MGT_SMA_HEAD", "SMAH_REASON_DELIVERY", "SEND_REASON"},
	{"MGT_CDM_SEND_TO_DES", "STD_COURIER", "COURIER"},
}

// TqmRawValue is one distinct free-text value and how often it is used.
type TqmRawValue struct {
	Source TqmFreeTextSource
	Raw    string
	Count  int64
}

// TqmColorRow is one MGT_CDM_COLOR_MASTER row.
type TqmColorRow struct {
	BaseColor string // CDMC_BASE_COLOR
	ColorID   string // CDMC_COLOR_ID (legacy code, verbatim)
	Name      string // CDMC_NAME
}

// TqmCodeName is a (code, name) pair (base color, supplier).
type TqmCodeName struct{ Code, Name string }

// TqmCurrencyRow is one FM_CURRENCY row.
type TqmCurrencyRow struct {
	Code          string
	Name          string
	DecimalPlaces int32
}

// TqmSampleMasterSource reads the TQM master tables from Oracle. SELECT only: it only holds a ReadOnlyQuerier.
type TqmSampleMasterSource struct{ q ReadOnlyQuerier }

// NewTqmSampleMasterSource creates the source.
func NewTqmSampleMasterSource(q ReadOnlyQuerier) *TqmSampleMasterSource {
	return &TqmSampleMasterSource{q: q}
}

// query runs sql and calls scan per row.
func (s *TqmSampleMasterSource) query(ctx context.Context, what, sqlText string, scan func(Rows) error) (err error) {
	rows, err := s.q.QueryRO(ctx, sqlText)
	if err != nil {
		return fmt.Errorf("oracle query %s: %w", what, err)
	}
	defer func() {
		if cErr := rows.Close(); cErr != nil && err == nil {
			err = fmt.Errorf("close %s rows: %w", what, cErr)
		}
	}()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return fmt.Errorf("scan %s: %w", what, err)
		}
	}
	return rows.Err()
}

// Colors returns MGT_CDM_COLOR_MASTER (rows without a color id are skipped).
func (s *TqmSampleMasterSource) Colors(ctx context.Context) ([]TqmColorRow, error) {
	var out []TqmColorRow
	err := s.query(ctx, "color master", `SELECT TO_CHAR(CDMC_BASE_COLOR), TO_CHAR(CDMC_COLOR_ID), CDMC_NAME
		FROM MGTDAT.MGT_CDM_COLOR_MASTER ORDER BY CDMC_SYS_ID`, func(r Rows) error {
		var b, id, n sql.NullString
		if err := r.Scan(&b, &id, &n); err != nil {
			return err
		}
		out = append(out, TqmColorRow{BaseColor: strings.TrimSpace(b.String), ColorID: strings.TrimSpace(id.String), Name: strings.TrimSpace(n.String)})
		return nil
	})
	return out, err
}

// BaseColors returns MGT_CDM_BASE_COLOR (CDMBC_NO, CDMBC_NAME).
func (s *TqmSampleMasterSource) BaseColors(ctx context.Context) ([]TqmCodeName, error) {
	return s.codeNames(ctx, "base color", `SELECT CDMBC_NO, CDMBC_NAME FROM MGTDAT.MGT_CDM_BASE_COLOR ORDER BY CDMBC_SYS_ID`)
}

// Suppliers returns MGT_CDM_SUPPLIER; the code is CDMS_SYS_ID, the name CDMS_SUPPLIER.
func (s *TqmSampleMasterSource) Suppliers(ctx context.Context) ([]TqmCodeName, error) {
	return s.codeNames(ctx, "supplier", `SELECT TO_CHAR(CDMS_SYS_ID), CDMS_SUPPLIER FROM MGTDAT.MGT_CDM_SUPPLIER ORDER BY CDMS_SYS_ID`)
}

func (s *TqmSampleMasterSource) codeNames(ctx context.Context, what, q string) ([]TqmCodeName, error) {
	var out []TqmCodeName
	err := s.query(ctx, what, q, func(r Rows) error {
		var c, n sql.NullString
		if err := r.Scan(&c, &n); err != nil {
			return err
		}
		out = append(out, TqmCodeName{Code: strings.TrimSpace(c.String), Name: strings.TrimSpace(n.String)})
		return nil
	})
	return out, err
}

// FBStatuses returns the distinct values of MGT_CDM_FB_STATUS.CDMFB_STATUS.
func (s *TqmSampleMasterSource) FBStatuses(ctx context.Context) ([]string, error) {
	return s.names(ctx, "fb status", `SELECT CDMFB_STATUS FROM MGTDAT.MGT_CDM_FB_STATUS ORDER BY CDMFB_STATUS`)
}

// Commercialized returns MGT_CDM_FB_COMMERCIALIZED.CDMFB_COMM.
func (s *TqmSampleMasterSource) Commercialized(ctx context.Context) ([]string, error) {
	return s.names(ctx, "fb commercialized", `SELECT CDMFB_COMM FROM MGTDAT.MGT_CDM_FB_COMMERCIALIZED ORDER BY CDMFB_COMM`)
}

func (s *TqmSampleMasterSource) names(ctx context.Context, what, q string) ([]string, error) {
	var out []string
	err := s.query(ctx, what, q, func(r Rows) error {
		var n sql.NullString
		if err := r.Scan(&n); err != nil {
			return err
		}
		if v := strings.TrimSpace(n.String); v != "" {
			out = append(out, v)
		}
		return nil
	})
	return out, err
}

// Currencies returns FM_CURRENCY (CURR_CODE, CURR_NAME, CURR_DECIMAL).
func (s *TqmSampleMasterSource) Currencies(ctx context.Context) ([]TqmCurrencyRow, error) {
	var out []TqmCurrencyRow
	err := s.query(ctx, "currency", `SELECT CURR_CODE, CURR_NAME, TO_CHAR(CURR_DECIMAL) FROM MGTDAT.FM_CURRENCY ORDER BY CURR_CODE`, func(r Rows) error {
		var c, n, d sql.NullString
		if err := r.Scan(&c, &n, &d); err != nil {
			return err
		}
		dec, err := strconv.Atoi(strings.TrimSpace(d.String))
		if err != nil || dec < 0 || dec > 6 {
			return fmt.Errorf("currency %q: bad CURR_DECIMAL %q", c.String, d.String)
		}
		out = append(out, TqmCurrencyRow{Code: strings.TrimSpace(c.String), Name: strings.TrimSpace(n.String), DecimalPlaces: int32(dec)}) //nolint:gosec // 0..6 checked
		return nil
	})
	return out, err
}

// FreeText returns the distinct non-null values of one allow-listed free-text column with usage counts.
func (s *TqmSampleMasterSource) FreeText(ctx context.Context, src TqmFreeTextSource) ([]TqmRawValue, error) {
	allowed := false
	for _, a := range TqmFreeTextSources {
		allowed = allowed || a == src
	}
	if !allowed {
		return nil, fmt.Errorf("free-text source %s.%s is not allow-listed", src.Table, src.Column)
	}
	var out []TqmRawValue
	q := fmt.Sprintf(`SELECT %[2]s, TO_CHAR(COUNT(*)) FROM MGTDAT.%[1]s WHERE %[2]s IS NOT NULL GROUP BY %[2]s`, src.Table, src.Column)
	err := s.query(ctx, src.Table+"."+src.Column, q, func(r Rows) error {
		var v, c sql.NullString
		if err := r.Scan(&v, &c); err != nil {
			return err
		}
		n, err := strconv.ParseInt(c.String, 10, 64)
		if err != nil {
			return err
		}
		out = append(out, TqmRawValue{Source: src, Raw: v.String, Count: n})
		return nil
	})
	return out, err
}
