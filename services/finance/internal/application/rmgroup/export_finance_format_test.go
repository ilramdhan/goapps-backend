package rmgroup

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

func p(v float64) *float64 { return &v }

func TestMarketingItem(t *testing.T) {
	tests := []struct {
		name string
		rows []ExportRow
		idx  int
		want mktItem
	}{
		{"cons stage", []ExportRow{{ItemConsRate: p(10), ConsQty: p(5), DutyPct: p(0.05), FixFreightRate: p(0.8)}}, 0,
			mktItem{Rate: 10, Value: 50, Duty: 0.5, Fix: 0.8, Landed: 11.3}},
		{"fallback stock, no fix", []ExportRow{{StockRate: p(4), StockQty: p(2), DutyPct: p(0.1), FixFreightRate: p(1)}}, 0,
			mktItem{Rate: 4, Value: 8, Duty: 0.4, Landed: 4.4}},
		{"fallback po", []ExportRow{{PORate: p(3), POQty: p(10)}}, 0,
			mktItem{Rate: 3, Value: 30, Landed: 3}},
		{"zero cons item in cons group: fix 0", []ExportRow{{ItemConsRate: p(10), ConsQty: p(1)}, {FixFreightRate: p(2), StockRate: p(7)}}, 1,
			mktItem{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := marketingItem(tc.rows[tc.idx], groupStage(tc.rows))
			assert.InDelta(t, tc.want.Rate, got.Rate, 1e-9)
			assert.InDelta(t, tc.want.Value, got.Value, 1e-9)
			assert.InDelta(t, tc.want.Duty, got.Duty, 1e-9)
			assert.InDelta(t, tc.want.Fix, got.Fix, 1e-9)
			assert.InDelta(t, tc.want.Landed, got.Landed, 1e-9)
		})
	}
}

type fakeReader struct{ rows []ExportRow }

func (f fakeReader) ListExportRows(context.Context, ExportFilter) ([]ExportRow, error) {
	return f.rows, nil
}
func (fakeReader) LatestExportPeriod(context.Context) (string, error) { return "202612", nil }

func TestExportHandlerFinanceSheet(t *testing.T) {
	g1, g2 := uuid.New(), uuid.New()
	dt := time.Date(2026, 5, 28, 0, 0, 0, 0, time.UTC)
	rows := []ExportRow{
		{GroupHeadID: g1, GroupCode: "G1", GroupName: "One", CostVal: p(5), ItemCode: "I1", ItemConsRate: p(2), ConsQty: p(3), LastPODate1: &dt},
		{GroupHeadID: g1, GroupCode: "G1", GroupName: "One", CostVal: p(5), ItemCode: "I2"},
		{GroupHeadID: g2, GroupCode: "G2", GroupName: "Two"},
	}
	res, err := NewExportHandler(fakeReader{rows}).Handle(context.Background(), ExportQuery{})
	require.NoError(t, err)
	assert.Equal(t, "rm_groups_202612.xlsx", res.FileName)
	if out := os.Getenv("RMEXPORT_SAMPLE_OUT"); out != "" {
		require.NoError(t, os.WriteFile(out, res.FileContent, 0o600))
	}

	f, err := excelize.OpenReader(bytes.NewReader(res.FileContent))
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	assert.Equal(t, []string{"Sheet1"}, f.GetSheetList())
	all, err := f.GetRows("Sheet1")
	require.NoError(t, err)
	require.Len(t, all, 4)
	assert.Len(t, all[0], 43)
	assert.Equal(t, "1", all[1][0])
	assert.Equal(t, "1", all[1][17])
	assert.Equal(t, "2", all[2][17]) // second item no
	assert.Equal(t, "2", all[3][0])  // group 2, no items
}

func TestLegacyIdentity(t *testing.T) {
	x := ExportRow{GroupCode: "202209642", GroupName: "POY 160/36", GroupDesc: "POY 160/36 [legacy_code=160/36 SD] rmgd F2d 2026"}
	if legacyCode(x) != "160/36 SD" || legacyName(x) != "POY 160/36" || sysID(x.GroupCode) != int64(202209642) {
		t.Fatal(legacyCode(x), legacyName(x))
	}
	y := ExportRow{GroupName: "PIG1", GroupDesc: "RED K3911"}
	if legacyCode(y) != "PIG1" || legacyName(y) != "RED K3911" {
		t.Fatal("fallback")
	}
}

type emptyReader struct{ fakeReader }

func (emptyReader) LatestExportPeriod(context.Context) (string, error) { return "", nil }

// No calculated period: export still succeeds with identity/item cells and blank values.
func TestExportHandlerNoPeriodDegrades(t *testing.T) {
	g := uuid.New()
	rows := []ExportRow{{GroupHeadID: g, GroupCode: "G1", GroupName: "One", ItemCode: "I1"}}
	res, err := NewExportHandler(emptyReader{fakeReader{rows}}).Handle(context.Background(), ExportQuery{})
	require.NoError(t, err)
	assert.Equal(t, "rm_groups.xlsx", res.FileName)
	f, err := excelize.OpenReader(bytes.NewReader(res.FileContent))
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	all, err := f.GetRows("Sheet1")
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.Equal(t, "I1", all[1][18])
	assert.Len(t, all[1], 19) // nothing written past item code (no zero-filled values)
}
