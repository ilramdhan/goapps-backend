package kyp_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp/kypfixture"
)

func TestContentNormalize_PDFFixtures_Valid(t *testing.T) {
	all := kypfixture.All()
	require.Len(t, all, 10, "one fixture per PDF in .docs-me/KYP")
	wantFinal := map[string]string{
		"BELMONT": "J", "CITRA-6": "C", "HELIOS-2": "C", "INFINITY": "I", "LIZA": "C",
		"MAGIC-1": "D", "NELSON-1": "K", "SPARTA": "M", "STAGE": "D", "VELOURA": "I",
	}
	for name, c := range all {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, c.Normalize())
			assert.Equal(t, wantFinal[name], kyp.FinalStepLabel(c.Steps))
		})
	}
}

func TestContentNormalize_Stage_ParallelBranches(t *testing.T) {
	c := kypfixture.Stage()
	require.NoError(t, c.Normalize())
	byLabel := map[string]kyp.Step{}
	for _, s := range c.Steps {
		byLabel[s.Label] = s
	}
	// A feeds both B1 and B2; C cables them TOP/BOTTOM.
	assert.Equal(t, "A", byLabel["B1"].Inputs[1].SourceRef)
	assert.Equal(t, "A", byLabel["B2"].Inputs[1].SourceRef)
	assert.Equal(t, kyp.PositionTop, byLabel["C"].Inputs[0].Position)
	assert.Equal(t, kyp.PositionBottom, byLabel["C"].Inputs[1].Position)
	assert.Equal(t, int32(2), byLabel["B1"].Inputs[0].Ends)
	assert.Len(t, byLabel["D"].Params, 12)
}

func TestContentNormalize_Belmont_NonAlphabeticalOrder(t *testing.T) {
	c := kypfixture.Belmont()
	require.NoError(t, c.Normalize())
	require.Len(t, c.Steps, 10)
	var order []string
	for _, s := range c.Steps {
		order = append(order, s.Label)
	}
	assert.Equal(t, []string{"A", "B", "C", "D", "F", "E", "G", "H", "I", "J"}, order)
}

func withStep(c kyp.Content, label string, fn func(*kyp.Step)) kyp.Content {
	steps := append([]kyp.Step{}, c.Steps...)
	for i := range steps {
		if steps[i].Label == label {
			s := steps[i]
			s.Inputs = append([]kyp.StepInput{}, s.Inputs...)
			fn(&s)
			steps[i] = s
		}
	}
	c.Steps = steps
	return c
}

func TestContentNormalize_GraphRules_Rejected(t *testing.T) {
	tests := []struct {
		name string
		mut  func(kyp.Content) kyp.Content
		want error
	}{
		{"cycle A<-C", func(c kyp.Content) kyp.Content {
			return withStep(c, "A", func(s *kyp.Step) {
				s.Inputs = append(s.Inputs, kyp.StepInput{SourceType: kyp.SourceStep, SourceRef: "C", Ends: 1})
			})
		}, kyp.ErrCycle},
		{"self input", func(c kyp.Content) kyp.Content {
			return withStep(c, "B", func(s *kyp.Step) {
				s.Inputs = append(s.Inputs, kyp.StepInput{SourceType: kyp.SourceStep, SourceRef: "B", Ends: 1})
			})
		}, kyp.ErrCycle},
		{"unknown material", func(c kyp.Content) kyp.Content {
			return withStep(c, "A", func(s *kyp.Step) { s.Inputs[0].SourceRef = "NOPE" })
		}, kyp.ErrUnknownReference},
		{"unknown step", func(c kyp.Content) kyp.Content {
			return withStep(c, "C", func(s *kyp.Step) { s.Inputs[0].SourceRef = "Z" })
		}, kyp.ErrUnknownReference},
		{"two final steps", func(c kyp.Content) kyp.Content {
			return withStep(c, "C", func(s *kyp.Step) {
				s.Inputs = []kyp.StepInput{{SourceType: kyp.SourceMaterial, SourceRef: "ATY3", Ends: 1}}
			})
		}, kyp.ErrNotOneFinalStep},
		{"duplicate label", func(c kyp.Content) kyp.Content {
			return withStep(c, "C", func(s *kyp.Step) { s.Label = "b" })
		}, kyp.ErrDuplicateLabel},
		{"duplicate ref_key (case-insensitive)", func(c kyp.Content) kyp.Content {
			ms := append([]kyp.Material{}, c.Materials...)
			ms[1].RefKey = "poy1"
			c.Materials = ms
			return c
		}, kyp.ErrDuplicateRefKey},
		{"ends 0", func(c kyp.Content) kyp.Content {
			return withStep(c, "A", func(s *kyp.Step) { s.Inputs[0].Ends = 0 })
		}, kyp.ErrInvalidEnds},
		{"same source and position twice", func(c kyp.Content) kyp.Content {
			return withStep(c, "C", func(s *kyp.Step) { s.Inputs = append(s.Inputs, s.Inputs[0]) })
		}, kyp.ErrDuplicateInput},
		{"same material, different case, same position", func(c kyp.Content) kyp.Content {
			return withStep(c, "A", func(s *kyp.Step) {
				dup := s.Inputs[0]
				dup.SourceRef = "aty1"
				s.Inputs = append(s.Inputs, dup)
			})
		}, kyp.ErrDuplicateInput},
		{"bad label", func(c kyp.Content) kyp.Content {
			return withStep(c, "C", func(s *kyp.Step) { s.Label = "1C" })
		}, kyp.ErrInvalidContent},
		{"bad tpm", func(c kyp.Content) kyp.Content {
			return withStep(c, "A", func(s *kyp.Step) { s.TPM = "-1" })
		}, kyp.ErrInvalidContent},
		{"bad machine id", func(c kyp.Content) kyp.Content {
			return withStep(c, "C", func(s *kyp.Step) { s.Machines = []kyp.StepMachine{{MachineID: "TVP-3"}} })
		}, kyp.ErrInvalidContent},
		{"bad development date", func(c kyp.Content) kyp.Content {
			c.Header.DevelopmentDate = "2026-13-40"
			return c
		}, kyp.ErrInvalidContent},
		{"bad packing weight", func(c kyp.Content) kyp.Content {
			c.Packing.PackingWeightKg = "2.0001"
			return c
		}, kyp.ErrInvalidContent},
		{"unspecified source type", func(c kyp.Content) kyp.Content {
			return withStep(c, "A", func(s *kyp.Step) { s.Inputs[0].SourceType = "" })
		}, kyp.ErrInvalidContent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.mut(kypfixture.Helios2())
			err := c.Normalize()
			require.Error(t, err)
			assert.True(t, errors.Is(err, tt.want), "got %v", err)
		})
	}
}

func TestContentNormalize_EmptyRevisionAllowed(t *testing.T) {
	c := kyp.Content{}
	require.NoError(t, c.Normalize())
	assert.Empty(t, kyp.FinalStepLabel(c.Steps))
}

func TestContentNormalize_TrimsAndUppercases(t *testing.T) {
	c := kyp.Content{
		Header:    kyp.Header{ClassificationCode: " dopedyed ", ClassificationName: "ignored", CustomerName: "  BROTHER "},
		Materials: []kyp.Material{{ID: 9, RefKey: " M1 ", GroupNo: 1, MaterialTypeCode: "dty", MaterialTypeName: "x"}},
		Steps: []kyp.Step{{ID: 7, Label: " a ", ProcessTypeCode: "ply", Inputs: []kyp.StepInput{
			{SourceType: kyp.SourceMaterial, SourceRef: "m1", Ends: 3}}, Machines: []kyp.StepMachine{
			{MachineID: "00000000-0000-4000-8000-00000000C003", MachineCode: "x"}}}},
	}
	require.NoError(t, c.Normalize())
	assert.Equal(t, "DOPEDYED", c.Header.ClassificationCode)
	assert.Empty(t, c.Header.ClassificationName)
	assert.Equal(t, "BROTHER", c.Header.CustomerName)
	assert.Equal(t, "M1", c.Materials[0].RefKey)
	assert.Equal(t, "DTY", c.Materials[0].MaterialTypeCode)
	assert.Zero(t, c.Materials[0].ID)
	assert.Equal(t, "A", c.Steps[0].Label)
	assert.Equal(t, "00000000-0000-4000-8000-00000000c003", c.Steps[0].Machines[0].MachineID)
	assert.Empty(t, c.Steps[0].Machines[0].MachineCode)
}

func TestMaterialDisplayName_KD04(t *testing.T) {
	tests := []struct {
		name string
		m    kyp.Material
		want string
	}{
		{"PRD F3.2 example", kyp.Material{MaterialTypeCode: "DTY", MaterialTypeName: "DTY", Denier: 300, Filament: 96,
			Luster: "DBR SH NI S", ShadeName: "GORDIN BN BR"}, "DTY 300/96 DBR SH NI S GORDIN BN BR"},
		{"HELIOS-2 ATY, no luster", kyp.Material{MaterialTypeCode: "ATY", MaterialTypeName: "ATY", Denier: 1800, Filament: 432,
			ShadeName: "ALIMA GY + GUNMETAL GY"}, "ATY 1800/432 ALIMA GY + GUNMETAL GY"},
		{"type code fallback", kyp.Material{MaterialTypeCode: "BASE_POY", Denier: 500, Filament: 72, Luster: " SD "},
			"BASE POY 500/72 SD"},
		{"denier only", kyp.Material{MaterialTypeCode: "DTY", Denier: 150}, "DTY 150"},
		{"filament only", kyp.Material{MaterialTypeCode: "DTY", Filament: 24}, "DTY /24"},
		{"type only", kyp.Material{MaterialTypeCode: "CATIONIC_DTY", MaterialTypeName: "CATIONIC DTY"}, "CATIONIC DTY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, tt.m.DisplayName()) })
	}
}

func TestNewDocument(t *testing.T) {
	n, c, err := kyp.NewDocument("  HELIOS-2 ", kyp.Header{ClassificationCode: "dopedyed"}, "rnd")
	require.NoError(t, err)
	assert.Equal(t, "HELIOS-2", n)
	assert.Equal(t, "DOPEDYED", c.Header.ClassificationCode)

	_, _, err = kyp.NewDocument(" ", kyp.Header{}, "rnd")
	assert.ErrorIs(t, err, kyp.ErrInvalidKypName)
	_, _, err = kyp.NewDocument("X", kyp.Header{}, "")
	assert.ErrorIs(t, err, kyp.ErrEmptyActor)
	_, _, err = kyp.NewDocument("X", kyp.Header{DevelopmentDate: "2 NOVEMBER"}, "rnd")
	assert.ErrorIs(t, err, kyp.ErrInvalidContent)
}

func TestRevisionStatus_EnsureEditable(t *testing.T) {
	assert.NoError(t, kyp.StatusDraft.EnsureEditable())
	assert.ErrorIs(t, kyp.StatusReleased.EnsureEditable(), kyp.ErrRevisionNotDraft)
	assert.ErrorIs(t, kyp.StatusSuperseded.EnsureEditable(), kyp.ErrRevisionNotDraft)
}

func TestDocumentFilter_Normalize(t *testing.T) {
	f := kyp.DocumentFilter{Page: 0, PageSize: 500, ClassificationCode: " dopedyed ", Search: " hel "}
	f.Normalize()
	assert.Equal(t, 1, f.Page)
	assert.Equal(t, 100, f.PageSize)
	assert.Equal(t, "DOPEDYED", f.ClassificationCode)
	assert.Equal(t, "hel", f.Search)
	assert.Equal(t, 0, f.Offset())
}

func TestRevision_ValidateForRelease(t *testing.T) {
	good := kypfixture.Helios2()
	require.NoError(t, good.Normalize())
	rev := func(status kyp.RevisionStatus, c kyp.Content) *kyp.Revision {
		return &kyp.Revision{Status: status, Header: c.Header, Materials: c.Materials, Steps: c.Steps, Packing: c.Packing, Notes: c.Notes}
	}
	assert.NoError(t, rev(kyp.StatusDraft, good).ValidateForRelease())
	assert.ErrorIs(t, rev(kyp.StatusReleased, good).ValidateForRelease(), kyp.ErrRevisionNotDraft)
	assert.ErrorIs(t, rev(kyp.StatusSuperseded, good).ValidateForRelease(), kyp.ErrRevisionNotDraft)
	assert.ErrorIs(t, rev(kyp.StatusDraft, kyp.Content{}).ValidateForRelease(), kyp.ErrEmptyRevision, "an empty draft saves but does not release")

	cyclic := kypfixture.Helios2()
	require.NoError(t, cyclic.Normalize())
	cyclic.Steps[0].Inputs = append(cyclic.Steps[0].Inputs, kyp.StepInput{SourceType: kyp.SourceStep, SourceRef: "C", Ends: 1})
	assert.ErrorIs(t, rev(kyp.StatusDraft, cyclic).ValidateForRelease(), kyp.ErrCycle)

	twoFinals := kypfixture.Helios2()
	require.NoError(t, twoFinals.Normalize())
	twoFinals.Steps = append(twoFinals.Steps, kyp.Step{Label: "Z", ProcessTypeCode: "CABLING",
		Inputs: []kyp.StepInput{{SourceType: kyp.SourceMaterial, SourceRef: twoFinals.Materials[0].RefKey, Ends: 1}}})
	assert.ErrorIs(t, rev(kyp.StatusDraft, twoFinals).ValidateForRelease(), kyp.ErrNotOneFinalStep)
}

func TestRevision_Content(t *testing.T) {
	c := kypfixture.Liza()
	require.NoError(t, c.Normalize())
	r := &kyp.Revision{Header: c.Header, Materials: c.Materials, Steps: c.Steps, Packing: c.Packing, Notes: "n"}
	got := r.Content()
	assert.Equal(t, c.Header, got.Header)
	assert.Equal(t, c.Steps, got.Steps)
	assert.Equal(t, c.Packing, got.Packing)
	assert.Equal(t, "n", got.Notes)
	assert.NoError(t, got.Normalize(), "a copied revision is valid content for a new revision")
}

func TestNormalizeDuplicateNote(t *testing.T) {
	n, err := kyp.NormalizeDuplicateNote("  dari HELIOS-1 ")
	require.NoError(t, err)
	assert.Equal(t, "dari HELIOS-1", n)
	n, err = kyp.NormalizeDuplicateNote("   ")
	require.NoError(t, err)
	assert.Empty(t, n)
	_, err = kyp.NormalizeDuplicateNote(strings.Repeat("x", kyp.MaxDuplicateNoteLen+1))
	assert.ErrorIs(t, err, kyp.ErrInvalidContent)
	_, err = kyp.NormalizeDuplicateNote(strings.Repeat("x", kyp.MaxDuplicateNoteLen))
	assert.NoError(t, err)
}
