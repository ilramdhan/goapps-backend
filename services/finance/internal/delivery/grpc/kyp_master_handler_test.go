package grpc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	appkyp "github.com/mutugading/goapps-backend/services/finance/internal/application/kypmaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

type kypPtStub struct {
	kyp.ProcessTypeRepository
	row *kyp.ProcessType
	err error
}

func (s *kypPtStub) Create(_ context.Context, p *kyp.ProcessType) error {
	if s.err != nil {
		return s.err
	}
	p.ID = 11
	s.row = p
	return nil
}

func (s *kypPtStub) GetByID(context.Context, int64) (*kyp.ProcessType, error) {
	if s.row == nil {
		return nil, kyp.ErrProcessTypeNotFound
	}
	return s.row, nil
}

func newKypHandler(t *testing.T, pt kyp.ProcessTypeRepository) *KypMasterHandler {
	t.Helper()
	h, err := NewKypMasterHandler(appkyp.NewProcessTypeService(pt), appkyp.NewClassificationService(nil), appkyp.NewMaterialTypeService(nil))
	require.NoError(t, err)
	return h
}

func TestKypMasterHandler_CreateProcessType(t *testing.T) {
	stub := &kypPtStub{}
	h := newKypHandler(t, stub)

	r, err := h.CreateKypProcessType(context.Background(), &financev1.CreateKypProcessTypeRequest{
		Code: "PLY", Name: "Ply", SortOrder: 2,
		Params: []*financev1.KypParamTemplate{{Label: "TEMP", Unit: "C", SortOrder: 1}},
	})
	require.NoError(t, err)
	assert.True(t, r.GetBase().GetIsSuccess(), r.GetBase().GetMessage())
	assert.Equal(t, int64(11), r.GetData().GetProcessTypeId())
	assert.Equal(t, "PLY", r.GetData().GetCode())
	require.Len(t, r.GetData().GetParams(), 1)
	assert.Equal(t, "C", r.GetData().GetParams()[0].GetUnit())
	assert.NotEmpty(t, r.GetData().GetAudit().GetCreatedAt())
}

func TestKypMasterHandler_ErrorMapping(t *testing.T) {
	stub := &kypPtStub{}
	h := newKypHandler(t, stub)
	ctx := context.Background()

	// proto validation rejects a lower-case code before any use case runs
	r, err := h.CreateKypProcessType(ctx, &financev1.CreateKypProcessTypeRequest{Code: "ply", Name: "Ply"})
	require.NoError(t, err)
	assert.False(t, r.GetBase().GetIsSuccess())
	assert.Nil(t, stub.row)

	stub.err = kyp.ErrAlreadyExists
	r, err = h.CreateKypProcessType(ctx, &financev1.CreateKypProcessTypeRequest{Code: "PLY", Name: "Ply"})
	require.NoError(t, err)
	assert.Equal(t, "409", r.GetBase().GetStatusCode())

	g, err := h.GetKypProcessType(ctx, &financev1.GetKypProcessTypeRequest{ProcessTypeId: 5})
	require.NoError(t, err)
	assert.Equal(t, "404", g.GetBase().GetStatusCode())

	g, err = h.GetKypProcessType(ctx, &financev1.GetKypProcessTypeRequest{ProcessTypeId: 0})
	require.NoError(t, err)
	assert.False(t, g.GetBase().GetIsSuccess())
}

func TestKypErrToBase(t *testing.T) {
	for err, code := range map[error]string{
		kyp.ErrClassificationNotFound: "404", kyp.ErrMaterialTypeNotFound: "404", kyp.ErrAlreadyExists: "409",
		kyp.ErrInvalidField: "400", kyp.ErrDuplicateField: "400", kyp.ErrTooManyParams: "400", kyp.ErrInvalidCode: "400",
	} {
		assert.Equal(t, code, kypErrToBase(err).GetStatusCode(), err.Error())
	}
	assert.Equal(t, "500", kypErrToBase(assert.AnError).GetStatusCode())
}

func TestKypMaterialTypeProto_EmptyFields(t *testing.T) {
	p := kypMaterialTypeProto(&kyp.MaterialType{ID: 1, Code: "DTY", RelevantFields: []string{"DENIER"}})
	assert.Equal(t, []string{"DENIER"}, p.GetRelevantFields())
	assert.Equal(t, int64(1), p.GetMaterialTypeId())
}
