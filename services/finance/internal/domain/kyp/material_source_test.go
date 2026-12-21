package kyp_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp/kypfixture"
)

// helios2WithSources is HELIOS-2 with the "X3" lines of the PDF (KD-11): each ATY is made from two POY.
func helios2WithSources() kyp.Content {
	c := kypfixture.Helios2()
	ms := append([]kyp.Material{}, c.Materials...)
	ms[3].Sources = []kyp.MaterialSource{{SourceRef: "POY1", Ends: 3}, {SourceRef: "POY2", Ends: 3, SortOrder: 1}}
	ms[4].Sources = []kyp.MaterialSource{{SourceRef: "POY2", Ends: 3}, {SourceRef: "POY3", Ends: 3, SortOrder: 1}}
	ms[5].Sources = []kyp.MaterialSource{{SourceRef: "poy3", Ends: 3}, {SourceRef: "POY1", Ends: 3, SortOrder: 1}}
	c.Materials = ms
	return c
}

func withSources(c kyp.Content, ref string, src ...kyp.MaterialSource) kyp.Content {
	ms := append([]kyp.Material{}, c.Materials...)
	for i := range ms {
		if ms[i].RefKey == ref {
			ms[i].Sources = src
		}
	}
	c.Materials = ms
	return c
}

func TestContentNormalize_MaterialSources_Valid(t *testing.T) {
	c := helios2WithSources()
	require.NoError(t, c.Normalize())
	assert.Equal(t, "poy3", c.Materials[5].Sources[0].SourceRef, "source ref_key matches case-insensitively, kept as sent")
	assert.Equal(t, "C", kyp.FinalStepLabel(c.Steps), "step graph rules unchanged")
	// KD-04: the generated name ignores sources.
	assert.Equal(t, "ATY 1800/432 ALIMA GY + GUNMETAL GY", c.Materials[3].DisplayName())

	// A chain across materials (POY -> ATY -> DTY) is fine, as is a material without sources.
	chain := helios2WithSources()
	chain.Materials = append(chain.Materials, kyp.Material{RefKey: "DTY1", GroupNo: 2, MaterialTypeCode: "DTY",
		Sources: []kyp.MaterialSource{{SourceRef: "ATY1", Ends: 1}}})
	require.NoError(t, chain.Normalize())
}

func TestContentNormalize_MaterialSources_Rejected(t *testing.T) {
	src := func(ref string, ends int32) kyp.MaterialSource { return kyp.MaterialSource{SourceRef: ref, Ends: ends} }
	tests := []struct {
		name string
		c    kyp.Content
		want error
	}{
		{"self reference", withSources(kypfixture.Helios2(), "ATY1", src("aty1", 1)), kyp.ErrInvalidContent},
		{"unknown material", withSources(kypfixture.Helios2(), "ATY1", src("POY9", 1)), kyp.ErrUnknownReference},
		{"ends zero", withSources(kypfixture.Helios2(), "ATY1", src("POY1", 0)), kyp.ErrInvalidEnds},
		{"ends too big", withSources(kypfixture.Helios2(), "ATY1", src("POY1", 1000)), kyp.ErrInvalidEnds},
		{"bad ref_key", withSources(kypfixture.Helios2(), "ATY1", src("A B", 1)), kyp.ErrInvalidContent},
		{"listed twice", withSources(kypfixture.Helios2(), "ATY1", src("POY1", 1), src("poy1", 2)), kyp.ErrDuplicateInput},
		{"two-material cycle", withSources(withSources(kypfixture.Helios2(), "ATY1", src("POY1", 1)), "POY1", src("ATY1", 1)), kyp.ErrCycle},
		{"cycle across three materials", withSources(withSources(withSources(kypfixture.Helios2(),
			"ATY1", src("POY1", 1)), "POY1", src("POY2", 1)), "POY2", src("ATY1", 1)), kyp.ErrCycle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.c.Normalize()
			require.ErrorIs(t, err, tt.want)
		})
	}

	tooMany := make([]kyp.MaterialSource, kyp.MaxMaterialSources+1)
	for i := range tooMany {
		tooMany[i] = src("POY1", 1)
	}
	c := withSources(kypfixture.Helios2(), "ATY1", tooMany...)
	assert.ErrorIs(t, c.Normalize(), kyp.ErrInvalidContent)
}

func TestValidateGraph_MaterialCycleMessage(t *testing.T) {
	c := kypfixture.Helios2()
	require.NoError(t, c.Normalize())
	c = withSources(withSources(c, "ATY1", kyp.MaterialSource{SourceRef: "ATY2", Ends: 1}),
		"ATY2", kyp.MaterialSource{SourceRef: "ATY1", Ends: 1})
	err := kyp.ValidateGraph(c.Materials, c.Steps)
	require.ErrorIs(t, err, kyp.ErrCycle)
	assert.Contains(t, err.Error(), "ATY1 -> ATY2 -> ATY1")
}

func TestRevision_ValidateForRelease_OldRevisionWithoutSources(t *testing.T) {
	c := kypfixture.Helios2()
	require.NoError(t, c.Normalize())
	r := kyp.Revision{Status: kyp.StatusDraft, Materials: c.Materials, Steps: c.Steps}
	assert.NoError(t, r.ValidateForRelease())
	ws := helios2WithSources()
	require.NoError(t, ws.Normalize())
	rs := kyp.Revision{Status: kyp.StatusDraft, Materials: ws.Materials, Steps: ws.Steps}
	assert.NoError(t, rs.ValidateForRelease())
	assert.Equal(t, ws.Materials[3].Sources, rs.Content().Materials[3].Sources, "Content keeps sources for copies")
}
