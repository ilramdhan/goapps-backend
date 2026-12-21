package kyp_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

func TestNormalizeCode(t *testing.T) {
	c, err := kyp.NormalizeCode("  ply-2 ")
	require.NoError(t, err)
	assert.Equal(t, "PLY-2", c)

	_, err = kyp.NormalizeCode("   ")
	assert.ErrorIs(t, err, kyp.ErrEmptyCode)
	for _, bad := range []string{"1PLY", "-X", "A.B", "A/B", strings.Repeat("A", 31)} {
		_, err = kyp.NormalizeCode(bad)
		assert.ErrorIs(t, err, kyp.ErrInvalidCode, bad)
	}
	_, err = kyp.NormalizeCode(strings.Repeat("A", 30))
	assert.NoError(t, err)
}

func TestNewProcessType(t *testing.T) {
	p, err := kyp.NewProcessType(" tfo ", " Two For One ", 5, []kyp.ParamTemplate{{Label: " TEMP ", Unit: " C ", SortOrder: 1}}, "u")
	require.NoError(t, err)
	assert.Equal(t, "TFO", p.Code)
	assert.Equal(t, "Two For One", p.Name)
	assert.True(t, p.IsActive)
	assert.Equal(t, []kyp.ParamTemplate{{Label: "TEMP", Unit: "C", SortOrder: 1}}, p.Params)
	assert.Equal(t, "u", p.CreatedBy)

	cases := map[string]struct {
		code, name string
		sort       int32
		params     []kyp.ParamTemplate
		actor      string
		want       error
	}{
		"empty name":   {"A", " ", 0, nil, "u", kyp.ErrEmptyName},
		"long name":    {"A", strings.Repeat("x", 101), 0, nil, "u", kyp.ErrNameTooLong},
		"neg sort":     {"A", "n", -1, nil, "u", kyp.ErrInvalidSortOrder},
		"big sort":     {"A", "n", 10001, nil, "u", kyp.ErrInvalidSortOrder},
		"no actor":     {"A", "n", 0, nil, " ", kyp.ErrEmptyActor},
		"empty label":  {"A", "n", 0, []kyp.ParamTemplate{{Label: " "}}, "u", kyp.ErrInvalidParam},
		"long unit":    {"A", "n", 0, []kyp.ParamTemplate{{Label: "l", Unit: strings.Repeat("u", 31)}}, "u", kyp.ErrInvalidParam},
		"param sort":   {"A", "n", 0, []kyp.ParamTemplate{{Label: "l", SortOrder: 10001}}, "u", kyp.ErrInvalidParam},
		"too many":     {"A", "n", 0, make([]kyp.ParamTemplate, 51), "u", kyp.ErrTooManyParams},
		"invalid code": {"9", "n", 0, nil, "u", kyp.ErrInvalidCode},
	}
	for name, c := range cases {
		_, err := kyp.NewProcessType(c.code, c.name, c.sort, c.params, c.actor)
		assert.True(t, errors.Is(err, c.want), "%s: %v", name, err)
	}
}

func TestProcessTypeUpdate(t *testing.T) {
	p, err := kyp.NewProcessType("PLY", "Ply", 1, []kyp.ParamTemplate{{Label: "A"}, {Label: "B"}}, "u")
	require.NoError(t, err)

	name, off := "Plying", false
	// params ignored unless replace is set
	require.NoError(t, p.Update(kyp.MasterPatch{Name: &name, IsActive: &off}, false, []kyp.ParamTemplate{{Label: "X"}}, "v"))
	assert.Equal(t, "Plying", p.Name)
	assert.False(t, p.IsActive)
	assert.Len(t, p.Params, 2)
	require.NotNil(t, p.UpdatedBy)
	assert.Equal(t, "v", *p.UpdatedBy)
	assert.Equal(t, int32(1), p.SortOrder)

	// replace with empty clears the template
	require.NoError(t, p.Update(kyp.MasterPatch{}, true, nil, "v"))
	assert.Empty(t, p.Params)

	// invalid patch leaves the entity untouched
	bad := " "
	before := *p
	assert.ErrorIs(t, p.Update(kyp.MasterPatch{Name: &bad}, true, []kyp.ParamTemplate{{Label: "Z"}}, "v"), kyp.ErrEmptyName)
	assert.Equal(t, before.Name, p.Name)
	assert.Empty(t, p.Params)
	assert.ErrorIs(t, p.Update(kyp.MasterPatch{}, false, nil, ""), kyp.ErrEmptyActor)
}

func TestNewClassificationAndUpdate(t *testing.T) {
	c, err := kyp.NewClassification("dopedyed", "Dope Dyed", 2, "u")
	require.NoError(t, err)
	assert.Equal(t, "DOPEDYED", c.Code)
	_, err = kyp.NewClassification("", "x", 0, "u")
	assert.ErrorIs(t, err, kyp.ErrEmptyCode)

	sort := int32(-5)
	assert.ErrorIs(t, c.Update(kyp.MasterPatch{SortOrder: &sort}, "u"), kyp.ErrInvalidSortOrder)
	sort = 9
	require.NoError(t, c.Update(kyp.MasterPatch{SortOrder: &sort}, "u"))
	assert.Equal(t, int32(9), c.SortOrder)
	assert.NotNil(t, c.UpdatedAt)
}

func TestMaterialTypeFields(t *testing.T) {
	m, err := kyp.NewMaterialType("dty", "DTY", 1, []string{"DENIER", "FILAMENT"}, "u")
	require.NoError(t, err)
	assert.Equal(t, []string{"DENIER", "FILAMENT"}, m.RelevantFields)

	_, err = kyp.NewMaterialType("x", "X", 0, []string{"DENIER", "DENIER"}, "u")
	assert.ErrorIs(t, err, kyp.ErrDuplicateField)
	_, err = kyp.NewMaterialType("x", "X", 0, []string{"COLOR"}, "u")
	assert.ErrorIs(t, err, kyp.ErrInvalidField)
	_, err = kyp.NewMaterialType("x", "X", 0, make([]string, 9), "u")
	assert.ErrorIs(t, err, kyp.ErrTooManyFields)

	all := []string{"SUITABLE_LINE", "DENIER", "FILAMENT", "LUSTER", "CROSS_SECTION", "SHADE_NAME", "TRIAL_CODE", "ITEM_CODE"}
	_, err = kyp.NewMaterialType("x", "X", 0, all, "u")
	assert.NoError(t, err)

	require.NoError(t, m.Update(kyp.MasterPatch{}, false, []string{"LUSTER"}, "u"))
	assert.Len(t, m.RelevantFields, 2, "fields ignored unless replace is set")
	require.NoError(t, m.Update(kyp.MasterPatch{}, true, []string{"LUSTER"}, "u"))
	assert.Equal(t, []string{"LUSTER"}, m.RelevantFields)
	require.NoError(t, m.Update(kyp.MasterPatch{}, true, nil, "u"))
	assert.Empty(t, m.RelevantFields)
}

func TestListFilterNormalize(t *testing.T) {
	f := kyp.ListFilter{}
	f.Normalize()
	assert.Equal(t, 1, f.Page)
	assert.Equal(t, 10, f.PageSize)
	f = kyp.ListFilter{Page: 3, PageSize: 500}
	f.Normalize()
	assert.Equal(t, 100, f.PageSize)
	assert.Equal(t, 200, f.Offset())
}
