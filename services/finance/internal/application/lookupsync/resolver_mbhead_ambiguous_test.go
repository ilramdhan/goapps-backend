package lookupsync

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbhead"
)

// dupNameHeadRepo returns n active heads for any name (and nothing for id / sys id).
type dupNameHeadRepo struct {
	mbhead.Repository
	n int
}

func (dupNameHeadRepo) GetByOracleSysID(context.Context, string) (*mbhead.Entity, error) {
	return nil, mbhead.ErrNotFound
}

func (r dupNameHeadRepo) ListLiveByMBCosting(context.Context, string) ([]*mbhead.Entity, error) {
	out := make([]*mbhead.Entity, r.n)
	for i := range out {
		out[i], _ = mbhead.New(mbhead.NewParams{MBCosting: "DUP", CreatedBy: "u"})
	}
	return out, nil
}

func TestFillFromMBHead_TwoActiveSameName_ReturnsErrMBCostingAmbiguous(t *testing.T) {
	r := &Resolver{mbHeadRepo: dupNameHeadRepo{n: 2}}
	_, err := r.fillFromMBHead(context.Background(), "DUP", "MB_CODE")
	require.ErrorIs(t, err, mbhead.ErrMBCostingAmbiguous)
}
