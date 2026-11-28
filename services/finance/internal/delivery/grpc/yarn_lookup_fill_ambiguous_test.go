package grpc

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/lookupsync"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbhead"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

func TestFillErrorToBaseResponse_AmbiguousMBHead_Is409(t *testing.T) {
	base := fillErrorToBaseResponse(lookupsync.MasterMBHead, fmt.Errorf("%w: \"X\" matches 2 heads", mbhead.ErrMBCostingAmbiguous))
	assert.False(t, base.GetIsSuccess())
	assert.Equal(t, "409", base.GetStatusCode())
	assert.Equal(t, "MB Head name is ambiguous: more than one MB head has this name", base.GetMessage())
}

type dupHeadRepo struct {
	mbhead.Repository
}

func (dupHeadRepo) GetByOracleSysID(context.Context, string) (*mbhead.Entity, error) {
	return nil, mbhead.ErrNotFound
}

func (dupHeadRepo) ListLiveByMBCosting(context.Context, string) ([]*mbhead.Entity, error) {
	a, _ := mbhead.New(mbhead.NewParams{MBCosting: "DUP", CreatedBy: "u"})
	b, _ := mbhead.New(mbhead.NewParams{MBCosting: "DUP", CreatedBy: "u"})
	return []*mbhead.Entity{a, b}, nil
}

func TestGetLookupFillValues_AmbiguousMBHead_Conflict(t *testing.T) {
	h := &YarnLookupFillHandler{mbHeadRepo: dupHeadRepo{}}
	resp := h.fill(context.Background(), lookupsync.MasterMBHead, "DUP", "MB_CODE")
	assert.Equal(t, "409", resp.GetBase().GetStatusCode())
}

func TestFillErrorToBaseResponse_MBSpinNameAmbiguous_Is409(t *testing.T) {
	base := fillErrorToBaseResponse(lookupsync.MasterMBSpin, fmt.Errorf("%w: \"X\"", mbspin.ErrMBCostingAmbiguous))
	assert.Equal(t, "409", base.GetStatusCode())
}
