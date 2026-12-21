package grpc

import (
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

// Proto <-> domain mapping of KYP documents (K004).

func kypStatusProto(s kyp.RevisionStatus) financev1.KypRevisionStatus {
	switch s {
	case kyp.StatusDraft:
		return financev1.KypRevisionStatus_KYP_REVISION_STATUS_DRAFT
	case kyp.StatusReleased:
		return financev1.KypRevisionStatus_KYP_REVISION_STATUS_RELEASED
	case kyp.StatusSuperseded:
		return financev1.KypRevisionStatus_KYP_REVISION_STATUS_SUPERSEDED
	default:
		return financev1.KypRevisionStatus_KYP_REVISION_STATUS_UNSPECIFIED
	}
}

func kypStatusFromProto(s financev1.KypRevisionStatus) kyp.RevisionStatus {
	switch s {
	case financev1.KypRevisionStatus_KYP_REVISION_STATUS_DRAFT:
		return kyp.StatusDraft
	case financev1.KypRevisionStatus_KYP_REVISION_STATUS_RELEASED:
		return kyp.StatusReleased
	case financev1.KypRevisionStatus_KYP_REVISION_STATUS_SUPERSEDED:
		return kyp.StatusSuperseded
	default:
		return ""
	}
}

func kypSourceProto(s kyp.SourceType) financev1.KypSourceType {
	switch s {
	case kyp.SourceMaterial:
		return financev1.KypSourceType_KYP_SOURCE_TYPE_MATERIAL
	case kyp.SourceStep:
		return financev1.KypSourceType_KYP_SOURCE_TYPE_STEP
	default:
		return financev1.KypSourceType_KYP_SOURCE_TYPE_UNSPECIFIED
	}
}

// kypSourceFromProto maps UNSPECIFIED to an invalid value so the domain rejects it.
func kypSourceFromProto(s financev1.KypSourceType) kyp.SourceType {
	switch s {
	case financev1.KypSourceType_KYP_SOURCE_TYPE_MATERIAL:
		return kyp.SourceMaterial
	case financev1.KypSourceType_KYP_SOURCE_TYPE_STEP:
		return kyp.SourceStep
	default:
		return ""
	}
}

func kypPositionProto(p kyp.Position) financev1.KypInputPosition {
	switch p {
	case kyp.PositionTop:
		return financev1.KypInputPosition_KYP_INPUT_POSITION_TOP
	case kyp.PositionBottom:
		return financev1.KypInputPosition_KYP_INPUT_POSITION_BOTTOM
	default:
		return financev1.KypInputPosition_KYP_INPUT_POSITION_UNSPECIFIED
	}
}

func kypPositionFromProto(p financev1.KypInputPosition) kyp.Position {
	switch p {
	case financev1.KypInputPosition_KYP_INPUT_POSITION_TOP:
		return kyp.PositionTop
	case financev1.KypInputPosition_KYP_INPUT_POSITION_BOTTOM:
		return kyp.PositionBottom
	default:
		return kyp.PositionNone
	}
}

func kypTwistProto(t kyp.TwistDirection) financev1.KypTwistDirection {
	switch t {
	case kyp.TwistS:
		return financev1.KypTwistDirection_KYP_TWIST_DIRECTION_S
	case kyp.TwistZ:
		return financev1.KypTwistDirection_KYP_TWIST_DIRECTION_Z
	default:
		return financev1.KypTwistDirection_KYP_TWIST_DIRECTION_UNSPECIFIED
	}
}

func kypTwistFromProto(t financev1.KypTwistDirection) kyp.TwistDirection {
	switch t {
	case financev1.KypTwistDirection_KYP_TWIST_DIRECTION_S:
		return kyp.TwistS
	case financev1.KypTwistDirection_KYP_TWIST_DIRECTION_Z:
		return kyp.TwistZ
	default:
		return kyp.TwistNone
	}
}

func kypDocumentProto(d *kyp.Document) *financev1.Kyp {
	return &financev1.Kyp{
		KypId: d.ID, Name: d.Name, LatestRevNo: d.LatestRevNo, LatestStatus: kypStatusProto(d.LatestStatus),
		HasDraft: d.HasDraft, RevisionCount: d.RevisionCount, ClassificationCode: d.ClassificationCode,
		ClassificationName: d.ClassificationName, CustomerCode: d.CustomerCode, CustomerName: d.CustomerName,
		ProductDescription: d.ProductDescription, DevelopmentDate: d.DevelopmentDate,
		DuplicatedFromKypId: d.DuplicatedFromID, DuplicatedFromName: d.DuplicatedFromName, DuplicateNote: d.DuplicateNote,
		Audit: kypAuditProto(d.Audit),
	}
}

func kypRevisionProto(r *kyp.Revision) *financev1.KypRevision {
	h := r.Header
	out := &financev1.KypRevision{
		RevisionId: r.ID, KypId: r.KypID, KypName: r.KypName, RevNo: r.RevNo, Status: kypStatusProto(r.Status),
		Header: &financev1.KypHeader{
			ClassificationCode: h.ClassificationCode, ClassificationName: h.ClassificationName,
			DevelopmentDate: h.DevelopmentDate, ProductDescription: h.ProductDescription,
			ProductDescDisplay: h.ProductDescDisplay, SrNo: h.SrNo, CustomerCode: h.CustomerCode, CustomerName: h.CustomerName,
		},
		Materials: make([]*financev1.KypMaterial, len(r.Materials)),
		Steps:     make([]*financev1.KypStep, len(r.Steps)),
		Packing: &financev1.KypPacking{FinalDescription: r.Packing.FinalDescription, PackingWeightKg: r.Packing.PackingWeightKg,
			PositionX: r.Packing.PositionX, PositionY: r.Packing.PositionY},
		Notes: r.Notes, ReleasedAt: kypTime(r.ReleasedAt), ReleasedBy: r.ReleasedBy, Audit: kypAuditProto(r.Audit),
	}
	for i := range r.Materials {
		out.Materials[i] = kypMaterialProto(&r.Materials[i])
	}
	for i := range r.Steps {
		out.Steps[i] = kypStepProto(&r.Steps[i])
	}
	return out
}

func kypMaterialProto(m *kyp.Material) *financev1.KypMaterial {
	p := &financev1.KypMaterial{
		MaterialId: m.ID, RefKey: m.RefKey, GroupNo: m.GroupNo, MaterialTypeCode: m.MaterialTypeCode,
		MaterialTypeName: m.MaterialTypeName, SuitableLine: m.SuitableLine, Denier: m.Denier, Filament: m.Filament,
		Luster: m.Luster, ShadeName: m.ShadeName, CrossSection: m.CrossSection, TrialCode: m.TrialCode,
		ItemCode: m.ItemCode, SortOrder: m.SortOrder, MaterialDisplayName: m.DisplayName(),
		PositionX: m.PositionX, PositionY: m.PositionY,
		Sources: make([]*financev1.KypMaterialSource, len(m.Sources)),
	}
	for i, src := range m.Sources {
		p.Sources[i] = &financev1.KypMaterialSource{SourceRef: src.SourceRef, Ends: src.Ends, SortOrder: src.SortOrder}
	}
	return p
}

func kypStepProto(s *kyp.Step) *financev1.KypStep {
	p := &financev1.KypStep{
		StepId: s.ID, Label: s.Label, ProcessTypeCode: s.ProcessTypeCode, ProcessTypeName: s.ProcessTypeName,
		SortOrder: s.SortOrder, OutputText: s.OutputText, Tpm: s.TPM, TwistDirection: kypTwistProto(s.TwistDirection),
		Notes: s.Notes, PositionX: s.PositionX, PositionY: s.PositionY,
		Inputs:   make([]*financev1.KypStepSource, len(s.Inputs)),
		Machines: make([]*financev1.KypStepMachine, len(s.Machines)),
		Params:   make([]*financev1.KypStepParam, len(s.Params)),
	}
	for i, in := range s.Inputs {
		p.Inputs[i] = &financev1.KypStepSource{SourceType: kypSourceProto(in.SourceType), SourceRef: in.SourceRef,
			Position: kypPositionProto(in.Position), Ends: in.Ends, SortOrder: in.SortOrder}
	}
	for i, m := range s.Machines {
		p.Machines[i] = &financev1.KypStepMachine{MachineId: m.MachineID, MachineCode: m.MachineCode, MachineName: m.MachineName}
	}
	for i, prm := range s.Params {
		p.Params[i] = &financev1.KypStepParam{Label: prm.Label, Value: prm.Value, Unit: prm.Unit, SortOrder: prm.SortOrder}
	}
	return p
}

func kypHeaderFromProto(h *financev1.KypHeaderData) kyp.Header {
	return kyp.Header{
		ClassificationCode: h.GetClassificationCode(), DevelopmentDate: h.GetDevelopmentDate(),
		ProductDescription: h.GetProductDescription(), ProductDescDisplay: h.GetProductDescDisplay(), SrNo: h.GetSrNo(),
		CustomerCode: h.GetCustomerCode(), CustomerName: h.GetCustomerName(),
	}
}

func kypContentFromProto(req *financev1.SaveRevisionRequest) kyp.Content {
	pk := req.GetPacking()
	c := kyp.Content{
		Header:    kypHeaderFromProto(req.GetHeader()),
		Materials: make([]kyp.Material, len(req.GetMaterials())),
		Steps:     make([]kyp.Step, len(req.GetSteps())),
		Packing: kyp.Packing{FinalDescription: pk.GetFinalDescription(), PackingWeightKg: pk.GetPackingWeightKg(),
			PositionX: pk.GetPositionX(), PositionY: pk.GetPositionY()},
		Notes: req.GetNotes(),
	}
	for i, m := range req.GetMaterials() {
		c.Materials[i] = kyp.Material{
			RefKey: m.GetRefKey(), GroupNo: m.GetGroupNo(), MaterialTypeCode: m.GetMaterialTypeCode(),
			SuitableLine: m.GetSuitableLine(), Denier: m.GetDenier(), Filament: m.GetFilament(), Luster: m.GetLuster(),
			ShadeName: m.GetShadeName(), CrossSection: m.GetCrossSection(), TrialCode: m.GetTrialCode(),
			ItemCode: m.GetItemCode(), SortOrder: m.GetSortOrder(), PositionX: m.GetPositionX(), PositionY: m.GetPositionY(),
			Sources: make([]kyp.MaterialSource, len(m.GetSources())),
		}
		for j, src := range m.GetSources() {
			c.Materials[i].Sources[j] = kyp.MaterialSource{SourceRef: src.GetSourceRef(), Ends: src.GetEnds(), SortOrder: src.GetSortOrder()}
		}
	}
	for i, s := range req.GetSteps() {
		c.Steps[i] = kypStepFromProto(s)
	}
	return c
}

func kypStepFromProto(s *financev1.KypStepData) kyp.Step {
	st := kyp.Step{
		Label: s.GetLabel(), ProcessTypeCode: s.GetProcessTypeCode(), SortOrder: s.GetSortOrder(),
		OutputText: s.GetOutputText(), TPM: s.GetTpm(), TwistDirection: kypTwistFromProto(s.GetTwistDirection()),
		Notes: s.GetNotes(), PositionX: s.GetPositionX(), PositionY: s.GetPositionY(),
		Inputs:   make([]kyp.StepInput, len(s.GetInputs())),
		Machines: make([]kyp.StepMachine, len(s.GetMachines())),
		Params:   make([]kyp.StepParam, len(s.GetParams())),
	}
	for i, in := range s.GetInputs() {
		st.Inputs[i] = kyp.StepInput{SourceType: kypSourceFromProto(in.GetSourceType()), SourceRef: in.GetSourceRef(),
			Position: kypPositionFromProto(in.GetPosition()), Ends: in.GetEnds(), SortOrder: in.GetSortOrder()}
	}
	for i, m := range s.GetMachines() {
		st.Machines[i] = kyp.StepMachine{MachineID: m.GetMachineId()}
	}
	for i, p := range s.GetParams() {
		st.Params[i] = kyp.StepParam{Label: p.GetLabel(), Value: p.GetValue(), Unit: p.GetUnit(), SortOrder: p.GetSortOrder()}
	}
	return st
}
