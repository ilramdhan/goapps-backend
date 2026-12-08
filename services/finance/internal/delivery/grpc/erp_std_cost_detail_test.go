package grpc

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	domain "github.com/mutugading/goapps-backend/services/finance/internal/domain/erpintegration"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/erprule"
)

type recStd struct {
	fakeStd
	got  domain.StdDetailFilter
	rows []domain.StdDetailRow
}

func (f *recStd) ListDetail(_ context.Context, sf domain.StdDetailFilter) ([]domain.StdDetailRow, int, error) {
	f.got = sf
	return f.rows, 250, nil
}

func TestListErpStdCost_FilterAndPaging(t *testing.T) {
	fs := &recStd{}
	h := NewErpIntegrationGRPCHandler(ErpIntegrationDeps{StdCost: fs})
	resp, err := h.ListErpStdCost(ctxWith(), &financev1.ListErpStdCostRequest{
		BatchId: 7, Source: financev1.ErpStdSource_ERP_STD_SOURCE_GOAPPS_DERIVED,
		ReconStatus: financev1.ErpReconStatus_ERP_RECON_STATUS_NOT_IN_ADJ,
		Basis:       "SPPTY", Status: "OK", BacktestClass: "DIFF", Search: "  yrn ",
		Pagination: &commonv1.PaginationRequest{Page: 3, PageSize: 50},
	})
	require.NoError(t, err)
	assert.Equal(t, domain.StdDetailFilter{
		BatchID: 7, Source: "GOAPPS_DERIVED", ReconStatus: "NOT_IN_ADJ", Basis: "SPPTY", Status: "OK",
		BacktestClass: "DIFF", Search: "yrn", Offset: 100, Limit: 50,
	}, fs.got)
	assert.Equal(t, &commonv1.PaginationResponse{CurrentPage: 3, PageSize: 50, TotalItems: 250, TotalPages: 5}, resp.Pagination)

	// default page size stays 20; oversize pages are capped
	_, _ = h.ListErpStdCost(ctxWith(), &financev1.ListErpStdCostRequest{BatchId: 7})
	assert.Equal(t, 20, fs.got.Limit)
	assert.Equal(t, 0, fs.got.Offset)
	assert.Empty(t, fs.got.Source)
	assert.Empty(t, fs.got.ReconStatus)
	_, _ = h.ListErpStdCost(ctxWith(), &financev1.ListErpStdCostRequest{BatchId: 7,
		Pagination: &commonv1.PaginationRequest{PageSize: 5000}})
	assert.Equal(t, erpStdMaxPageSize, fs.got.Limit)
}

func TestListErpStdCost_Mapping(t *testing.T) {
	d := func(s string) decimal.NullDecimal { return decimal.NewNullDecimal(decimal.RequireFromString(s)) }
	ax, ver, pid := int64(11), int32(2), int64(33)
	row := domain.StdDetailRow{
		StdRow: domain.StdRow{
			Key:  domain.ErpKey{ItemCode: "YRN1", GradeCode: "A", ShadeCode: "S1"},
			Kind: domain.ItemKindYarn, ItemName: "Yarn one", ShadeName: "Raw",
			Source: domain.SourceDerived, Status: domain.DeriveOK, ProdType: erprule.ProdType("POY"),
			GradeGroup: erprule.GradeGroupAX, FgType: "Type 1", Basis: erprule.BasisCost,
			AxCostSysID: &ax, AxCostVersion: &ver, ProductSysID: &pid, ChpItemCode: "CHP1",
			ChpConKg: d("1.01"), ChpCost: d("1.5"), AxConvCost: d("0.1"), ConvCost: d("0.12345"),
			SellingPrice: d("3.25"), ValueLoss: d("0.5"), AxCost: d("2"), StdCost: d("2.5"), ProdValLoss: d("-0.00001"),
			Issues: []domain.Issue{{Message: "w1"}, {Message: "w2"}},
		},
		ID: 9, ReconStatus: "DIFF", ErpRate: d("2.4"),
		BacktestClass: "DIFF", LegacyRate: d("2.4"), LegacyDelta: d("0.1"), LegacyDeltaPct: d("4.1666666667"),
		QtyKg: d("12.3456789"),
	}
	h := NewErpIntegrationGRPCHandler(ErpIntegrationDeps{StdCost: &recStd{rows: []domain.StdDetailRow{row, {}}}})
	resp, err := h.ListErpStdCost(ctxWith(), &financev1.ListErpStdCostRequest{BatchId: 1})
	require.NoError(t, err)
	require.Len(t, resp.Data, 2)
	got := resp.Data[0]
	assert.Equal(t, int64(9), got.Id)
	assert.Equal(t, financev1.ErpStdSource_ERP_STD_SOURCE_GOAPPS_DERIVED, got.Source)
	assert.Equal(t, financev1.ErpDeriveStatus_ERP_DERIVE_STATUS_OK, got.DeriveStatus)
	assert.Equal(t, financev1.ErpReconStatus_ERP_RECON_STATUS_DIFF, got.ReconStatus)
	assert.Equal(t, []string{"2.5", "2.4", "0.1"}, []string{got.StdCost, got.OracleStdCost, got.Diff})
	assert.Equal(t, []string{"Yarn one", "Raw", "AX", "POY", "Type 1", "CHP1"},
		[]string{got.ItemName, got.ShadeName, got.GradeGroup, got.ProdType, got.FgType, got.ChpItemCode})
	assert.Equal(t, []string{"1.5", "1.01", "0.1", "2", "0.12345", "3.25", "0.5", "-0.00001"},
		[]string{got.ChpCost, got.ChpConKg, got.AxConvCost, got.AxCost, got.ConvCost, got.SellingPrice, got.ValueLoss, got.ProdValueLoss})
	assert.Equal(t, []int64{11, 33}, []int64{got.AxCostSysId, got.ProductSysId})
	assert.Equal(t, int32(2), got.AxCostVersion)
	assert.Equal(t, []string{"DIFF", "2.4", "0.1", "4.16667", "12.34568"},
		[]string{got.BacktestClass, got.LegacyRate, got.LegacyDelta, got.LegacyDeltaPct, got.QtyKg})
	assert.Equal(t, []string{"w1", "w2"}, got.Issues)

	empty := resp.Data[1]
	assert.Empty(t, empty.Diff)
	assert.Empty(t, empty.LegacyRate)
	assert.Empty(t, empty.QtyKg)
	assert.Zero(t, empty.AxCostVersion)
	assert.Nil(t, empty.Issues)
}
