package mbspin_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbspin"
	mbspindomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

type chanSync struct{ ch chan uuid.UUID }

func (f chanSync) TriggerSpinSync(_ context.Context, id uuid.UUID, _ string) error {
	f.ch <- id
	return nil
}

func TestUpdateHandler_LookupSyncOnFillChange(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	name := "Renamed"
	cases := []struct {
		name   string
		cmd    mbspin.UpdateCommand
		want   bool
		runLDR *float64 // nil = no run LDR, MB_SP_DOZING = calculated + adjustment
	}{
		{"run LDR change", mbspin.UpdateCommand{MBSRunLdrPct: f(2.5)}, true, f(1.2)},
		{"adjustment change", mbspin.UpdateCommand{LDRAdjustmentPct: f(0.3)}, true, nil},
		{"adjustment hidden by run LDR", mbspin.UpdateCommand{LDRAdjustmentPct: f(0.3)}, false, f(1.2)},
		{"rate change", mbspin.UpdateCommand{CostRateMkt: f(9)}, true, f(1.2)},
		{"name change (MB_SP_DYE)", mbspin.UpdateCommand{MgtName: &name}, true, f(1.2)},
		{"same run LDR", mbspin.UpdateCommand{MBSRunLdrPct: f(1.2)}, false, f(1.2)},
		{"status only", mbspin.UpdateCommand{MBSStatus: &name}, false, f(1.2)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, err := mbspindomain.New(uuid.New(), "Spin", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, tc.runLDR, nil, nil, nil, "u")
			require.NoError(t, err)
			c := f(1.0)
			e.HydrateShadeAndLDR(mbspindomain.ShadeAndLDR{LDRCalculatedPct: c})
			repo := new(MockRepository)
			repo.On("GetByID", mock.Anything, e.ID()).Return(e, nil)
			repo.On("Update", mock.Anything, mock.Anything).Return(nil)
			s := chanSync{ch: make(chan uuid.UUID, 4)}
			h := mbspin.NewUpdateHandler(repo).WithLookupSyncTrigger(s)

			cmd := tc.cmd
			cmd.ID, cmd.UpdatedBy = e.ID(), "u"
			_, err = h.Handle(context.Background(), cmd)
			require.NoError(t, err)

			select {
			case got := <-s.ch:
				require.True(t, tc.want, "unexpected sync")
				require.Equal(t, e.ID(), got)
			case <-time.After(200 * time.Millisecond):
				require.False(t, tc.want, "sync not queued")
			}
		})
	}
}
