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
