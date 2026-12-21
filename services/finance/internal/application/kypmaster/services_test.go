package kypmaster_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/kypmaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

type ptRepo struct {
	rows          map[int64]*kyp.ProcessType
	next          int64
	updates       int
	lastReplace   bool
	createErr     error
	lastListFlter kyp.ListFilter
}

func newPtRepo() *ptRepo { return &ptRepo{rows: map[int64]*kyp.ProcessType{}} }

func (r *ptRepo) Create(_ context.Context, p *kyp.ProcessType) error {
	if r.createErr != nil {
		return r.createErr
	}
	r.next++
	p.ID = r.next
	r.rows[p.ID] = p
	return nil
}

func (r *ptRepo) GetByID(_ context.Context, id int64) (*kyp.ProcessType, error) {
	p, ok := r.rows[id]
	if !ok {
		return nil, kyp.ErrProcessTypeNotFound
	}
	cp := *p
	return &cp, nil
}

func (r *ptRepo) List(_ context.Context, f kyp.ListFilter) ([]*kyp.ProcessType, int64, error) {
	r.lastListFlter = f
	return nil, 0, nil
}

func (r *ptRepo) Update(_ context.Context, p *kyp.ProcessType, replace bool) error {
	r.updates++
	r.lastReplace = replace
	r.rows[p.ID] = p
	return nil
}

func TestProcessTypeService_CreateGetUpdateDelete(t *testing.T) {
	ctx := context.Background()
	repo := newPtRepo()
	svc := kypmaster.NewProcessTypeService(repo)

	p, err := svc.Create(ctx, "ply", "Ply", 1, []kyp.ParamTemplate{{Label: "TEMP", Unit: "C"}}, "alice")
	require.NoError(t, err)
	assert.Equal(t, "PLY", p.Code)
	assert.NotZero(t, p.ID)

	got, err := svc.Get(ctx, p.ID)
	require.NoError(t, err)
	assert.Equal(t, "Ply", got.Name)

	name := "Plying"
	up, err := svc.Update(ctx, p.ID, kyp.MasterPatch{Name: &name}, false, nil, "bob")
	require.NoError(t, err)
	assert.Equal(t, "Plying", up.Name)
	assert.False(t, repo.lastReplace)
	assert.Len(t, up.Params, 1)

	_, err = svc.Update(ctx, p.ID, kyp.MasterPatch{}, true, nil, "bob")
	require.NoError(t, err)
	assert.True(t, repo.lastReplace)
	assert.Empty(t, repo.rows[p.ID].Params)

	require.NoError(t, svc.Delete(ctx, p.ID, "bob"))
	assert.False(t, repo.rows[p.ID].IsActive, "delete is a soft delete")
	assert.Equal(t, "bob", *repo.rows[p.ID].UpdatedBy)
}

func TestProcessTypeService_Errors(t *testing.T) {
	ctx := context.Background()
	repo := newPtRepo()
	svc := kypmaster.NewProcessTypeService(repo)

	_, err := svc.Create(ctx, "9bad", "x", 0, nil, "u")
	assert.ErrorIs(t, err, kyp.ErrInvalidCode)
	assert.Zero(t, repo.next, "invalid input never reaches the repository")

	repo.createErr = kyp.ErrAlreadyExists
	_, err = svc.Create(ctx, "PLY", "Ply", 0, nil, "u")
	assert.ErrorIs(t, err, kyp.ErrAlreadyExists)

	_, err = svc.Get(ctx, 99)
	assert.True(t, errors.Is(err, kyp.ErrProcessTypeNotFound))
	assert.ErrorIs(t, svc.Delete(ctx, 99, "u"), kyp.ErrProcessTypeNotFound)

	repo.createErr = nil
	p, err := svc.Create(ctx, "PLY", "Ply", 0, nil, "u")
	require.NoError(t, err)
	empty := " "
	_, err = svc.Update(ctx, p.ID, kyp.MasterPatch{Name: &empty}, false, nil, "u")
	assert.ErrorIs(t, err, kyp.ErrEmptyName)
	assert.Zero(t, repo.updates, "invalid patch never reaches the repository")
}

func TestProcessTypeService_ListNormalizesPaging(t *testing.T) {
	repo := newPtRepo()
	_, err := kypmaster.NewProcessTypeService(repo).List(context.Background(), kyp.ListFilter{PageSize: 1000})
	require.NoError(t, err)
	assert.Equal(t, 1, repo.lastListFlter.Page)
	assert.Equal(t, 100, repo.lastListFlter.PageSize)
}

type clRepo struct {
	row     *kyp.Classification
	updated *kyp.Classification
}

func (r *clRepo) Create(_ context.Context, c *kyp.Classification) error {
	c.ID = 7
	r.row = c
	return nil
}
func (r *clRepo) GetByID(context.Context, int64) (*kyp.Classification, error) {
	if r.row == nil {
		return nil, kyp.ErrClassificationNotFound
	}
	cp := *r.row
	return &cp, nil
}
func (r *clRepo) List(context.Context, kyp.ListFilter) ([]*kyp.Classification, int64, error) {
	return nil, 0, nil
}
func (r *clRepo) Update(_ context.Context, c *kyp.Classification) error { r.updated = c; return nil }

func TestClassificationService_SoftDelete(t *testing.T) {
	ctx := context.Background()
	repo := &clRepo{}
	svc := kypmaster.NewClassificationService(repo)
	assert.ErrorIs(t, svc.Delete(ctx, 1, "u"), kyp.ErrClassificationNotFound)

	c, err := svc.Create(ctx, "dopedyed", "Dope Dyed", 1, "u")
	require.NoError(t, err)
	require.NoError(t, svc.Delete(ctx, c.ID, "u"))
	require.NotNil(t, repo.updated)
	assert.False(t, repo.updated.IsActive)
	assert.Equal(t, "DOPEDYED", repo.updated.Code, "code is immutable")
}

type mtRepo struct{ updated *kyp.MaterialType }

func (r *mtRepo) Create(_ context.Context, m *kyp.MaterialType) error { m.ID = 3; return nil }
func (r *mtRepo) GetByID(context.Context, int64) (*kyp.MaterialType, error) {
	return &kyp.MaterialType{ID: 3, Code: "DTY", Name: "DTY", IsActive: true, RelevantFields: []string{"DENIER"}}, nil
}
func (r *mtRepo) List(context.Context, kyp.ListFilter) ([]*kyp.MaterialType, int64, error) {
	return nil, 0, nil
}
func (r *mtRepo) Update(_ context.Context, m *kyp.MaterialType) error { r.updated = m; return nil }

func TestMaterialTypeService_ReplaceFields(t *testing.T) {
	ctx := context.Background()
	repo := &mtRepo{}
	svc := kypmaster.NewMaterialTypeService(repo)

	_, err := svc.Create(ctx, "x", "X", 0, []string{"NOPE"}, "u")
	assert.ErrorIs(t, err, kyp.ErrInvalidField)

	m, err := svc.Update(ctx, 3, kyp.MasterPatch{}, true, []string{"LUSTER", "FILAMENT"}, "u")
	require.NoError(t, err)
	assert.Equal(t, []string{"LUSTER", "FILAMENT"}, m.RelevantFields)

	_, err = svc.Update(ctx, 3, kyp.MasterPatch{}, true, []string{"NOPE"}, "u")
	assert.ErrorIs(t, err, kyp.ErrInvalidField)
}
