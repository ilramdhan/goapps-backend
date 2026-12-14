package oracle

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/shopspring/decimal"
	go_ora "github.com/sijms/go-ora/v2"
	"github.com/sijms/go-ora/v2/network"

	domain "github.com/mutugading/goapps-backend/services/finance/internal/domain/erpintegration"
)

// recDriver is a minimal database/sql driver that records every statement,
// transaction outcome and bind count. It never talks to Oracle.
type recDriver struct {
	mu        sync.Mutex
	execs     []recExec
	commits   int
	rollbacks int
	failOn    int // 1-based exec index that fails (0 = none)
	failErr   error
	commitErr error
	summary   string
}

type recExec struct {
	query string
	nargs int
	rows  int // array length of the first bind (W1 cost) or 1
}

func (d *recDriver) Connect(context.Context) (driver.Conn, error) { return &recConn{d: d}, nil }
func (d *recDriver) Driver() driver.Driver                        { return nil }

type recConn struct{ d *recDriver }

func (c *recConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("prepare not used") }
func (c *recConn) Close() error                        { return nil }
func (c *recConn) Begin() (driver.Tx, error)           { return &recTx{d: c.d}, nil }
func (c *recConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &recTx{d: c.d}, nil
}
func (c *recConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c *recConn) ExecContext(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	d := c.d
	d.mu.Lock()
	defer d.mu.Unlock()
	e := recExec{query: q, nargs: len(args), rows: 1}
	if len(args) > 0 {
		if a, ok := args[0].Value.([]any); ok {
			e.rows = len(a)
		}
	}
	d.execs = append(d.execs, e)
	if d.failOn == len(d.execs) {
		return nil, d.failErr
	}
	for _, a := range args {
		if o, ok := a.Value.(go_ora.Out); ok {
			if p, ok := o.Dest.(*string); ok {
				*p = d.summary
			}
		}
	}
	return driver.RowsAffected(e.rows), nil
}

type recTx struct{ d *recDriver }

func (t *recTx) Commit() error {
	t.d.mu.Lock()
	defer t.d.mu.Unlock()
	t.d.commits++
	return t.d.commitErr
}

func (t *recTx) Rollback() error {
	t.d.mu.Lock()
	defer t.d.mu.Unlock()
	t.d.rollbacks++
	return nil
}

func newRecWriter(d *recDriver) *ErpOracleWriter {
	return newErpOracleWriter(sql.OpenDB(d), 0)
}

func pushRowsN(n int) []domain.PushRow {
	rows := make([]domain.PushRow, n)
	for i := range rows {
		rows[i] = domain.PushRow{
			ItemCode: fmt.Sprintf("YRN%06d", i), GradeCode: "A", ShadeCode: "S1", Source: "GOAPPS_AX",
			StdCost:     decimal.RequireFromString("1.234565"), // rounds to 1.23457 (half away from zero)
			ConvCost:    decimal.NewNullDecimal(decimal.RequireFromString("0.100005")),
			ProdValLoss: decimal.NullDecimal{},
		}
	}
	return rows
}

func liveBatch(rows []domain.PushRow) domain.PushBatch {
	n := int64(len(rows))
	return domain.PushBatch{
		BatchID: 42, Period: "202611", Seq: 3, Mode: domain.ModeLive, RuleHash: "h", RowCount: n,
		SumStd:  decimal.RequireFromString("1.23457").Mul(decimal.NewFromInt(n)),
		SumConv: decimal.RequireFromString("0.10001").Mul(decimal.NewFromInt(n)),
		SumPvl:  decimal.Zero, PushedBy: "tester",
	}
}

func TestErpOracleWriter_InsertBatchChunksInOneTx(t *testing.T) {
	d := &recDriver{}
	rows := pushRowsN(2500)
	res, err := newRecWriter(d).InsertBatch(context.Background(), liveBatch(rows), rows)
	if err != nil {
		t.Fatal(err)
	}
	if res.BatchRows != 1 || res.CostRows != 2500 {
		t.Fatalf("result %+v", res)
	}
	batchSQL, _ := Statement(KeyW1InsertBatch)
	costSQL, _ := Statement(KeyW1InsertCost)
	if len(d.execs) != 4 || d.execs[0].query != batchSQL || d.execs[0].nargs != 9 {
		t.Fatalf("first exec must be the batch row: %+v", d.execs)
	}
	for i, want := range []int{1000, 1000, 500} {
		e := d.execs[i+1]
		if e.query != costSQL || e.nargs != len(W1InsertCostColumns) || e.rows != want {
			t.Fatalf("cost chunk %d: %d binds, %d rows", i, e.nargs, e.rows)
		}
	}
	if d.commits != 1 || d.rollbacks != 0 {
		t.Fatalf("commits %d rollbacks %d", d.commits, d.rollbacks)
	}
}

func TestErpOracleWriter_InsertBatchRefusesBeforeOracle(t *testing.T) {
	rows := pushRowsN(2)
	shadow := liveBatch(rows)
	shadow.Mode = domain.ModeShadow
	noMode := liveBatch(rows)
	noMode.Mode = ""
	badSum := liveBatch(rows)
	badSum.SumStd = decimal.RequireFromString("2.46913") // unrounded rows would give this; rounded give 2.46914
	badCount := liveBatch(rows)
	badCount.RowCount = 3
	for name, tc := range map[string]struct {
		b    domain.PushBatch
		want error
	}{
		"shadow":    {shadow, domain.ErrShadowNotPushable},
		"no mode":   {noMode, domain.ErrShadowNotPushable},
		"sum":       {badSum, ErrControlSumMismatch},
		"row count": {badCount, ErrControlSumMismatch},
	} {
		d := &recDriver{}
		if _, err := newRecWriter(d).InsertBatch(context.Background(), tc.b, rows); !errors.Is(err, tc.want) {
			t.Errorf("%s: err %v, want %v", name, err, tc.want)
		}
		if len(d.execs) != 0 {
			t.Errorf("%s: Oracle was called", name)
		}
	}
}

// TestRowSums_RoundedRowsEqualBatchSum pins PKG_GAP_ADJ.assert_batch_complete:
// SUM of the 5-dp row values bound must equal GSB_SUM_* exactly.
func TestRowSums_RoundedRowsEqualBatchSum(t *testing.T) {
	rows := []domain.PushRow{
		{StdCost: decimal.RequireFromString("0.000005"), ConvCost: decimal.NewNullDecimal(decimal.RequireFromString("-0.000005"))},
		{StdCost: decimal.RequireFromString("10.123455"), ProdValLoss: decimal.NewNullDecimal(decimal.RequireFromString("0.333333"))},
		{StdCost: decimal.RequireFromString("2")},
	}
	std, conv, pvl := rowSums(rows)
	if std.String() != "12.12347" || conv.String() != "-0.00001" || pvl.String() != "0.33333" {
		t.Fatalf("sums %s %s %s", std, conv, pvl)
	}
	b := domain.PushBatch{BatchID: 1, Seq: 1, RowCount: 3, SumStd: std, SumConv: conv, SumPvl: pvl}
	if _, err := batchArgs(b, rows); err != nil {
		t.Fatalf("rounded sums must match: %v", err)
	}
	vals, err := costRow(b, rows[1])
	if err != nil {
		t.Fatal(err)
	}
	if len(vals) != 30 || vals[29] != int64(1) {
		t.Fatalf("GSC_COST_VERSION must be bind :30 = seq, got %d binds, %v", len(vals), vals[len(vals)-1])
	}
	n, ok := vals[8].(*go_ora.Number)
	if !ok {
		t.Fatalf("std cost bound as %T", vals[8])
	}
	if s, _ := n.String(); s != "10.12346" {
		t.Fatalf("std cost bound as %s, want 10.12346", s)
	}
}

func TestErpOracleWriter_W2CommitsAndReturnsSummary(t *testing.T) {
	d := &recDriver{summary: `{"status":"OK","adj_heads_restored":2}`}
	w := newRecWriter(d)
	s, err := w.RestoreAdj(context.Background(), 42)
	if err != nil || !strings.Contains(s.Text, "adj_heads_restored") {
		t.Fatalf("summary %+v err %v", s, err)
	}
	want, _ := Statement(KeyW2RestoreAdj)
	if len(d.execs) != 1 || d.execs[0].query != want || d.execs[0].nargs != 2 || d.commits != 1 {
		t.Fatalf("execs %+v commits %d", d.execs, d.commits)
	}
	if _, err := w.ApproveAdj(context.Background(), 42, "u"); err != nil {
		t.Fatal(err)
	}
	if d.execs[1].nargs != 3 {
		t.Fatalf("approve binds %d", d.execs[1].nargs)
	}
	if _, err := w.ApproveAdj(context.Background(), 42, strings.Repeat("x", 13)); err == nil || len(d.execs) != 2 {
		t.Fatal("approver uid > 12 must be refused before Oracle")
	}
}

func TestErpOracleWriter_ErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		commit   error
		wantIs   error
		wantCode int
	}{
		{"period frozen", network.NewOracleError(20901), nil, nil, 20901},
		{"guard wrong user", network.NewOracleError(20910), nil, nil, 20910},
		{"guard no data found", network.NewOracleError(1403), nil, nil, 1403},
		{"busy", network.NewOracleError(54), nil, domain.ErrOracleBusy, 0},
		{"busy wait", network.NewOracleError(30006), nil, domain.ErrOracleBusy, 0},
		{"cancelled", network.NewOracleError(1013), nil, domain.ErrOracleTimeout, 0},
		{"deadline", context.DeadlineExceeded, nil, domain.ErrOracleTimeout, 0},
		{"eof on channel", network.NewOracleError(3113), nil, domain.ErrOutcomeUnknown, 0},
		{"not connected", network.NewOracleError(3114), nil, domain.ErrOutcomeUnknown, 0},
		{"io", io.ErrUnexpectedEOF, nil, domain.ErrOutcomeUnknown, 0},
		{"commit lost", nil, network.NewOracleError(3113), domain.ErrOutcomeUnknown, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &recDriver{failErr: tc.err, commitErr: tc.commit}
			if tc.err != nil {
				d.failOn = 1
			}
			_, err := newRecWriter(d).ValuateAdj(context.Background(), 42)
			if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
				t.Fatalf("err %v, want %v", err, tc.wantIs)
			}
			if tc.wantCode != 0 {
				var app *domain.OracleAppError
				if !errors.As(err, &app) || app.Code != tc.wantCode {
					t.Fatalf("err %v, want ORA-%d app error", err, tc.wantCode)
				}
			}
			if tc.err != nil && (d.rollbacks != 1 || d.commits != 0) {
				t.Fatalf("failed call must roll back: commits %d rollbacks %d", d.commits, d.rollbacks)
			}
		})
	}
}

func TestErpOracleWriter_InsertCostFailureRollsBackBatch(t *testing.T) {
	d := &recDriver{failOn: 3, failErr: network.NewOracleError(20911)}
	rows := pushRowsN(1500)
	_, err := newRecWriter(d).InsertBatch(context.Background(), liveBatch(rows), rows)
	var app *domain.OracleAppError
	if !errors.As(err, &app) || app.Code != 20911 {
		t.Fatalf("err %v", err)
	}
	if d.commits != 0 || d.rollbacks != 1 {
		t.Fatalf("commits %d rollbacks %d", d.commits, d.rollbacks)
	}
}
