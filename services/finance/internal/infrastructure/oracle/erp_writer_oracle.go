package oracle

// erp_writer_oracle.go is the real OracleWriter (writer_mode=oracle; plan
// P8-T2, spec erp-push-oracle D11). It executes ONLY allowlisted statements
// (Statement(key)) over its own small pool opened from the oracle_if block
// (MGTDAT credentials), never the legacy read connection.
//
//   - W1 InsertBatch: one transaction — GAP_STD_BATCH row first, then the
//     GAP_STD_COST rows array-bound in chunks of at most erpCostChunk, then
//     COMMIT. Any error rolls the whole batch back.
//   - W2 calls: one PKG_GAP_ADJ block with the P_SUMMARY OUT bind, COMMIT on
//     success, ROLLBACK on error.
//
// Errors map onto the domain sentinels: ORA-2090x/2091x (and any other ORA
// raised before COMMIT) → *OracleAppError; ORA-00054/30006 → ErrOracleBusy;
// ORA-01013 / context deadline → ErrOracleTimeout; a lost connection after the
// call was sent, a COMMIT failure, or anything unrecognized → ErrOutcomeUnknown
// (resolved by the read-only recon probe, never blindly retried).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	go_ora "github.com/sijms/go-ora/v2"
	"github.com/sijms/go-ora/v2/network"

	domain "github.com/mutugading/goapps-backend/services/finance/internal/domain/erpintegration"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/config"
)

const (
	// erpCostChunk bounds one array-bound W1_INSERT_COST execution.
	erpCostChunk = 1000
	// erpSummaryLen is the P_SUMMARY VARCHAR2 size.
	erpSummaryLen = 4000
	// erpApprUIDMax = OT_ADJ_HEAD.ADJH_APPR_UID VARCHAR2(12) (G-00 staging); PKG_GAP_ADJ raises -20906 above it.
	erpApprUIDMax = 12
)

// ErrControlSumMismatch means the 5-dp rounded cost rows do not add up to the
// batch control totals; PKG_GAP_ADJ would reject the batch, so nothing is sent.
var ErrControlSumMismatch = errors.New("oracle writer: rounded cost rows do not match batch control totals")

// ErpOracleWriter implements domain.OracleWriter against Oracle.
type ErpOracleWriter struct {
	db      *sql.DB
	timeout time.Duration
}

var _ domain.OracleWriter = (*ErpOracleWriter)(nil)

// NewErpOracleWriter opens the oracle_if pool (lazy: no connection is made
// until the first call). Callers must check cfg.IsComplete first.
func NewErpOracleWriter(cfg config.OracleIFConfig) (*ErpOracleWriter, error) {
	db, err := sql.Open("oracle", go_ora.BuildUrl(cfg.Host, cfg.Port, cfg.Service, cfg.User, cfg.Password, nil))
	if err != nil {
		return nil, fmt.Errorf("oracle_if open: %w", err)
	}
	maxOpen := cfg.MaxOpenConns
	if maxOpen <= 0 || maxOpen > 2 {
		maxOpen = 2
	}
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(min(max(cfg.MaxIdleConns, 0), maxOpen))
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	return newErpOracleWriter(db, cfg.CallTimeout), nil
}

// newErpOracleWriter wraps an opened pool (unit tests use a fake driver).
func newErpOracleWriter(db *sql.DB, timeout time.Duration) *ErpOracleWriter {
	return &ErpOracleWriter{db: db, timeout: timeout}
}

// InsertBatch implements domain.OracleWriter (W1, one transaction).
func (w *ErpOracleWriter) InsertBatch(ctx context.Context, b domain.PushBatch, rows []domain.PushRow) (domain.WriteResult, error) {
	if b.Mode != domain.ModeLive {
		return domain.WriteResult{}, fmt.Errorf("%w: mode %q", domain.ErrShadowNotPushable, b.Mode)
	}
	if b.BatchID <= 0 {
		return domain.WriteResult{}, fmt.Errorf("oracle writer: invalid batch id %d", b.BatchID)
	}
	batchSQL, costSQL, err := statements(KeyW1InsertBatch, KeyW1InsertCost)
	if err != nil {
		return domain.WriteResult{}, err
	}
	head, err := batchArgs(b, rows)
	if err != nil {
		return domain.WriteResult{}, err
	}
	var res domain.WriteResult
	err = w.inTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, batchSQL, head...); err != nil {
			return err
		}
		res.BatchRows = 1
		for start := 0; start < len(rows); start += erpCostChunk {
			n, err := insertCostChunk(ctx, tx, costSQL, b, rows[start:min(start+erpCostChunk, len(rows))])
			if err != nil {
				return err
			}
			res.CostRows += n
		}
		return nil
	})
	if err != nil {
		return domain.WriteResult{}, err
	}
	return res, nil
}

// insertCostChunk array-binds one chunk of W1_INSERT_COST.
func insertCostChunk(ctx context.Context, tx *sql.Tx, costSQL string, b domain.PushBatch, chunk []domain.PushRow) (int64, error) {
	args, err := costArgs(b, chunk)
	if err != nil {
		return 0, err
	}
	r, err := tx.ExecContext(ctx, costSQL, args...)
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n != int64(len(chunk)) {
		return 0, &domain.OracleAppError{Code: 0, Message: fmt.Sprintf("W1_INSERT_COST inserted %d of %d rows", n, len(chunk))}
	}
	return n, nil
}

// ValuateAdj implements domain.OracleWriter.
func (w *ErpOracleWriter) ValuateAdj(ctx context.Context, batchID int64) (domain.Summary, error) {
	return w.callW2(ctx, KeyW2ValuateAdj, batchID)
}

// ApproveAdj implements domain.OracleWriter.
func (w *ErpOracleWriter) ApproveAdj(ctx context.Context, batchID int64, apprUID string) (domain.Summary, error) {
	if u := strings.TrimSpace(apprUID); u == "" || len(u) > erpApprUIDMax {
		return domain.Summary{}, fmt.Errorf("oracle writer: approver uid must be 1..%d bytes", erpApprUIDMax)
	}
	return w.callW2(ctx, KeyW2ApproveAdj, batchID, apprUID)
}

// RestoreAdj implements domain.OracleWriter.
func (w *ErpOracleWriter) RestoreAdj(ctx context.Context, batchID int64) (domain.Summary, error) {
	return w.callW2(ctx, KeyW2RestoreAdj, batchID)
}

// LockBatch implements domain.OracleWriter.
func (w *ErpOracleWriter) LockBatch(ctx context.Context, batchID int64) (domain.Summary, error) {
	return w.callW2(ctx, KeyW2LockBatch, batchID)
}

// callW2 runs one PKG_GAP_ADJ block: in binds, then the OUT summary last.
func (w *ErpOracleWriter) callW2(ctx context.Context, key StatementKey, batchID int64, in ...any) (domain.Summary, error) {
	if batchID <= 0 {
		return domain.Summary{}, fmt.Errorf("oracle writer: invalid batch id %d", batchID)
	}
	text, _, err := statements(key, key)
	if err != nil {
		return domain.Summary{}, err
	}
	var summary string
	args := append([]any{batchID}, in...)
	args = append(args, go_ora.Out{Dest: &summary, Size: erpSummaryLen})
	err = w.inTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, text, args...)
		return err
	})
	if err != nil {
		return domain.Summary{}, err
	}
	return domain.Summary{Text: summary}, nil
}

// inTx runs fn in one transaction bounded by oracle_if.call_timeout. fn
// errors roll back and are mapped; a COMMIT error is always outcome-unknown.
func (w *ErpOracleWriter) inTx(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	if w == nil || w.db == nil {
		return domain.ErrWriterDisabled
	}
	if w.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, w.timeout)
		defer cancel()
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return mapOracleErr(ctx, err)
	}
	if err := fn(ctx, tx); err != nil {
		mapped := mapOracleErr(ctx, err)
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			// A dead connection rolls back server-side; keep the mapped error.
			return fmt.Errorf("%w (rollback: %v)", mapped, rbErr) //nolint:errorlint // rollback error is informational only
		}
		return mapped
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: commit: %w", domain.ErrOutcomeUnknown, err)
	}
	return nil
}

// statements fetches two allowlisted texts (never any other SQL).
func statements(a, b StatementKey) (string, string, error) {
	ta, ok1 := Statement(a)
	tb, ok2 := Statement(b)
	if !ok1 || !ok2 {
		return "", "", fmt.Errorf("oracle writer: statement %s/%s not allowlisted", a, b)
	}
	return ta, tb, nil
}

// mapOracleErr maps a driver error (raised before COMMIT) to the domain.
func mapOracleErr(ctx context.Context, err error) error {
	var app *domain.OracleAppError
	if errors.As(err, &app) || errors.Is(err, domain.ErrOutcomeUnknown) {
		return err
	}
	var oe *network.OracleError
	if errors.As(err, &oe) {
		c := oe.ErrCode
		switch {
		case c == domain.OraResourceBusy || c == domain.OraResourceBusyWait:
			return fmt.Errorf("%w: %w", domain.ErrOracleBusy, err)
		case c == 1013:
			return fmt.Errorf("%w: %w", domain.ErrOracleTimeout, err)
		case oe.Bad(): // ORA-03113/03114/03135 etc.: connection lost after send
			return fmt.Errorf("%w: %w", domain.ErrOutcomeUnknown, err)
		default: // ORA-2090x/2091x and any other statement error: rolled back
			msg := strings.TrimPrefix(oe.Error(), fmt.Sprintf("ORA-%05d: ", c))
			return &domain.OracleAppError{Code: c, Message: msg}
		}
	}
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %w", domain.ErrOracleTimeout, err)
	}
	return fmt.Errorf("%w: %w", domain.ErrOutcomeUnknown, err)
}

// batchArgs binds W1_INSERT_BATCH :1..:9. GSB_SUM_* are summed from the
// 5-dp rounded row values actually bound (PKG_GAP_ADJ.assert_batch_complete
// compares them for exact equality) and must equal the PG control totals.
func batchArgs(b domain.PushBatch, rows []domain.PushRow) ([]any, error) {
	if int64(len(rows)) != b.RowCount {
		return nil, fmt.Errorf("%w: %d rows, row count %d", ErrControlSumMismatch, len(rows), b.RowCount)
	}
	std, conv, pvl := rowSums(rows)
	if !std.Equal(domain.Round5(b.SumStd)) || !conv.Equal(domain.Round5(b.SumConv)) || !pvl.Equal(domain.Round5(b.SumPvl)) {
		return nil, fmt.Errorf("%w: rows %s/%s/%s, batch %s/%s/%s", ErrControlSumMismatch, std, conv, pvl,
			b.SumStd, b.SumConv, b.SumPvl)
	}
	nums := make([]any, 0, 3)
	for _, d := range []decimal.Decimal{std, conv, pvl} {
		n, err := oraNum(d)
		if err != nil {
			return nil, err
		}
		nums = append(nums, n)
	}
	return []any{b.BatchID, b.Period, int64(b.Seq), b.RuleHash, b.RowCount, nums[0], nums[1], nums[2], b.PushedBy}, nil
}

// rowSums adds the rounded GSC_STD_COST / GSC_CONV_COST / GSC_PROD_VAL_LOSS
// values (NULL counts as zero, as in the PG control totals).
func rowSums(rows []domain.PushRow) (std, conv, pvl decimal.Decimal) {
	for _, r := range rows {
		std = std.Add(domain.Round5(r.StdCost))
		if r.ConvCost.Valid {
			conv = conv.Add(domain.Round5(r.ConvCost.Decimal))
		}
		if r.ProdValLoss.Valid {
			pvl = pvl.Add(domain.Round5(r.ProdValLoss.Decimal))
		}
	}
	return std, conv, pvl
}

// costArgs builds the 30 column arrays of W1_INSERT_COST (bind order =
// W1InsertCostColumns) for one chunk. GSC_COST_VERSION is the batch seq.
func costArgs(b domain.PushBatch, rows []domain.PushRow) ([]any, error) {
	cols := make([][]any, len(W1InsertCostColumns))
	for i := range cols {
		cols[i] = make([]any, len(rows))
	}
	for r, row := range rows {
		vals, err := costRow(b, row)
		if err != nil {
			return nil, fmt.Errorf("cost row %s/%s/%s: %w", row.ItemCode, row.GradeCode, row.ShadeCode, err)
		}
		for c, v := range vals {
			cols[c][r] = v
		}
	}
	args := make([]any, len(cols))
	for i, c := range cols {
		args[i] = c
	}
	return args, nil
}

func costRow(b domain.PushBatch, r domain.PushRow) ([]any, error) {
	std, err := oraNum(r.StdCost)
	if err != nil {
		return nil, err
	}
	nulls := []decimal.NullDecimal{r.ConvCost, r.ConvCost1, r.ConvCost2, r.ConvCost4, r.ConvCost5, r.ChpConKg,
		r.ChpCost, r.SellingPrice, r.AxCost, r.AxConvCost, r.ValueLoss, r.ProdValLoss, r.PrdPerDay}
	n := make([]any, len(nulls))
	for i, d := range nulls {
		if n[i], err = oraNullNum(d); err != nil {
			return nil, err
		}
	}
	var axID, axVer any
	if r.AxCostSysID != nil {
		axID = *r.AxCostSysID
	}
	if r.AxCostVersion != nil {
		axVer = int64(*r.AxCostVersion)
	}
	return []any{
		b.BatchID, b.Period, r.ItemCode, r.GradeCode, r.ShadeCode,
		r.ItemName, r.ShadeName, r.Source, std, n[0],
		n[1], n[2], n[3], n[4], n[5],
		n[6], r.ChpItemCode, r.FgType, r.Basis, n[7],
		n[8], n[9], n[10], n[11], r.MsBatchItem,
		r.ItemType, n[12], axID, axVer, int64(b.Seq),
	}, nil
}

// oraNum binds an exact decimal, rounded to 5 dp half away from zero
// (GSC_*/GSB_SUM_* are NUMBER(..,5)), as an Oracle NUMBER (no float, no
// NLS-dependent text conversion). The coefficient/exponent form is used
// because go-ora encodes a plain "0.00123" with non-normalized leading zero
// digit bytes; "123e-5" yields the canonical Oracle NUMBER.
func oraNum(d decimal.Decimal) (any, error) {
	d = domain.Round5(d)
	n, err := go_ora.NewNumberFromString(fmt.Sprintf("%se%d", d.Coefficient().String(), d.Exponent()))
	if err != nil {
		return nil, fmt.Errorf("encode number %s: %w", d.String(), err)
	}
	return n, nil
}

func oraNullNum(d decimal.NullDecimal) (any, error) {
	if !d.Valid {
		return nil, nil //nolint:nilnil // a nil bind is SQL NULL, not a missing value
	}
	return oraNum(d.Decimal)
}
