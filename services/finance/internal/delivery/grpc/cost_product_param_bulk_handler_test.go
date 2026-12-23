package grpc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/productparambulk"
)

// spyParamBulkPublisher records the operations JSON of every published child.
type spyParamBulkPublisher struct{ operations []string }

func (s *spyParamBulkPublisher) PublishProductParamBulk(_ context.Context, _ string, _ int64, operationsJSON string, _ bool, _ string) error {
	s.operations = append(s.operations, operationsJSON)
	return nil
}

func TestBulkEditProductParams_ValueTextTrimmed(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string // "" = rejected with 400
	}{
		{"surrounding whitespace is trimmed", " \t00123 A\n", "00123 A"},
		{"empty is rejected", "", ""},
		{"whitespace-only is rejected like empty", " \t\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pub := &spyParamBulkPublisher{}
			jobRepo := newFakeBulkJobRepo()
			h := (&CostProductParamBulkHandler{}).WithSubmitHandler(
				productparambulk.NewRequestBulkEditHandler(jobRepo, pub, nil), jobRepo, nil)

			resp, err := h.BulkEditProductParams(context.Background(), &financev1.BulkEditProductParamsRequest{
				ProductSysIds: []int64{1},
				Operations: []*financev1.BulkParamOperation{{Op: &financev1.BulkParamOperation_UpsertValue{
					UpsertValue: &financev1.UpsertParamValueOp{ParamId: uuid.NewString(), ValueText: tt.text},
				}}},
			})
			require.NoError(t, err)
			if tt.want == "" {
				assert.Equal(t, "400", resp.GetBase().GetStatusCode())
				assert.Empty(t, pub.operations)
				return
			}
			require.True(t, resp.GetBase().GetIsSuccess(), resp.GetBase().GetMessage())
			require.Len(t, pub.operations, 1)
			var ops []productparambulk.OperationDTO
			require.NoError(t, json.Unmarshal([]byte(pub.operations[0]), &ops))
			require.Len(t, ops, 1)
			require.NotNil(t, ops[0].ValueText)
			assert.Equal(t, tt.want, *ops[0].ValueText)
		})
	}
}
