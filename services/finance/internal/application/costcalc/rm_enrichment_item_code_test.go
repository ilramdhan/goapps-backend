package costcalc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
)

func TestResolveResultDisplay_ItemCodeParamThenHeader(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ param, want string }{
		"param set":   {"NEW1", "NEW1"},
		"param empty": {"", "TRIAL"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := costproductmaster.Reconstruct(1, "PRD-1", 1, "P", "", "AX", "",
				"TRIAL", "", "", nil, "", true, time.Time{}, "", time.Time{}, "", "", "", "", "", "", false)
			p.RestoreItemCode(tc.param)
			svc := &Service{loader: &sheetFakeLoader{products: map[int64]*costproductmaster.CostProductMaster{1: p}}}
			disp, err := svc.resolveResultDisplay(context.Background(), 1, nil)
			require.NoError(t, err)
			require.Equal(t, tc.want, disp.ItemCode)
		})
	}
}

type itemNameLoader struct {
	*sheetFakeLoader
	names map[string]string
}

func (l itemNameLoader) LoadItemNames(context.Context, []string) (map[string]string, error) {
	return l.names, nil
}

func TestResolveResultDisplay_ItemNameFollowsDisplayedCode(t *testing.T) {
	t.Parallel()
	p := costproductmaster.Reconstruct(1, "PRD-1", 1, "P", "", "AX", "",
		"OLD", "", "", nil, "", true, time.Time{}, "", time.Time{}, "", "", "", "", "", "", false)
	p.RestoreItemCode("NEW")
	for want, names := range map[string]map[string]string{
		"new name": {"NEW": "new name", "OLD": "old name"},
		"old name": {"OLD": "old name"},
		"":         {},
	} {
		svc := &Service{loader: itemNameLoader{
			sheetFakeLoader: &sheetFakeLoader{products: map[int64]*costproductmaster.CostProductMaster{1: p}}, names: names,
		}}
		disp, err := svc.resolveResultDisplay(context.Background(), 1, nil)
		require.NoError(t, err)
		require.Equal(t, want, disp.ItemName)
	}
}
