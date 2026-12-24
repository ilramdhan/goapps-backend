package grpc

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costauditlog"
	domain "github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
)

type copyDeleteRepo struct {
	fakeCPMRepo
	err error
}

func (r *copyDeleteRepo) GetBySysID(_ context.Context, id int64) (*domain.CostProductMaster, error) {
	now := time.Now()
	return domain.Reconstruct(id, "POY0001", 1, "POY 270/36", "7A16-01", "AX", "", "", "", "", nil, "",
		true, now, "u", now, "u", "", "", "", "", "", false), nil
}

func (r *copyDeleteRepo) CopyParams(_ context.Context, _ domain.CopyParamsInput) (domain.CopyParamsOutput, error) {
	return domain.CopyParamsOutput{ApplicableCount: 5, ValueCount: 4, SkippedParamCodes: []string{"ORION_ITEM"}}, r.err
}

func (r *copyDeleteRepo) Delete(_ context.Context, _ int64) error { return r.err }

type captureAuditRepo struct{ got []costauditlog.NewInput }

func (a *captureAuditRepo) Emit(_ context.Context, in costauditlog.NewInput) error {
	a.got = append(a.got, in)
	return in.Validate()
}

func (a *captureAuditRepo) List(_ context.Context, _ costauditlog.Filter) ([]*costauditlog.Log, int64, error) {
	return nil, 0, nil
}

func newCopyDeleteHandler(t *testing.T, repoErr error) (*CostProductMasterHandler, *captureAuditRepo) {
	t.Helper()
	h, err := NewCostProductMasterHandler(&copyDeleteRepo{err: repoErr}, &fakeCPTRepo{})
	require.NoError(t, err)
	audit := &captureAuditRepo{}
	h.WithAuditSupport(audit)
	return h, audit
}

func TestCopyProductParams_Success_ReportsCountsAndAuditsTarget(t *testing.T) {
	h, audit := newCopyDeleteHandler(t, nil)
	resp, err := h.CopyProductParams(context.Background(), &financev1.CopyProductParamsRequest{ProductSysId: 7, SourceProductSysId: 3})
	require.NoError(t, err)
	require.True(t, resp.GetBase().GetIsSuccess(), resp.GetBase().GetMessage())
	assert.Equal(t, int32(5), resp.GetApplicableCount())
	assert.Equal(t, int32(4), resp.GetValueCount())
	assert.Equal(t, []string{"ORION_ITEM"}, resp.GetSkippedParamCodes())
	require.Len(t, audit.got, 1)
	assert.Equal(t, int64(7), audit.got[0].EntityID)
	assert.Equal(t, costauditlog.OpUpdate, audit.got[0].Operation)
	assert.Contains(t, audit.got[0].AfterData, `"source_product_sys_id":3`)
}

func TestCopyProductParams_SameProduct_Returns400(t *testing.T) {
	h, audit := newCopyDeleteHandler(t, nil)
	resp, err := h.CopyProductParams(context.Background(), &financev1.CopyProductParamsRequest{ProductSysId: 7, SourceProductSysId: 7})
	require.NoError(t, err)
	assert.Equal(t, "400", resp.GetBase().GetStatusCode())
	assert.Empty(t, audit.got)
}

func TestDeleteCostProductMaster_Success_AuditsDeletedIdentity(t *testing.T) {
	h, audit := newCopyDeleteHandler(t, nil)
	resp, err := h.DeleteCostProductMaster(context.Background(), &financev1.DeleteCostProductMasterRequest{ProductSysId: 7})
	require.NoError(t, err)
	require.True(t, resp.GetBase().GetIsSuccess(), resp.GetBase().GetMessage())
	require.Len(t, audit.got, 1)
	assert.Equal(t, costauditlog.OpDelete, audit.got[0].Operation)
	assert.Contains(t, audit.got[0].BeforeData, `"product_code":"POY0001"`)
}

func TestCopyDelete_RepositoryErrors_MapToStatus(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want string
	}{
		{domain.ErrNotFound, "404"},
		{domain.ErrInactive, "400"},
		{domain.ErrLocked, "400"},
		{domain.ErrMBProductNotSupported, "400"},
		{fmt.Errorf("%w: it has cost results", domain.ErrInUse), "409"},
	} {
		t.Run(tt.err.Error(), func(t *testing.T) {
			h, audit := newCopyDeleteHandler(t, tt.err)
			del, err := h.DeleteCostProductMaster(context.Background(), &financev1.DeleteCostProductMasterRequest{ProductSysId: 7})
			require.NoError(t, err)
			assert.Equal(t, tt.want, del.GetBase().GetStatusCode())
			assert.Equal(t, tt.err.Error(), del.GetBase().GetMessage())
			cp, err := h.CopyProductParams(context.Background(), &financev1.CopyProductParamsRequest{ProductSysId: 7, SourceProductSysId: 3})
			require.NoError(t, err)
			assert.Equal(t, tt.want, cp.GetBase().GetStatusCode())
			assert.Empty(t, audit.got)
		})
	}
}

func TestCopyDelete_Permissions(t *testing.T) {
	assert.Equal(t, "finance.product.route.create", getRequiredPermission("/finance.v1.CostProductMasterService/CopyProductParams"))
	assert.Equal(t, "finance.product.master.delete", getRequiredPermission("/finance.v1.CostProductMasterService/DeleteCostProductMaster"))
}
