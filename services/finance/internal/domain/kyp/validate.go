package kyp

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	refKeyPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	labelPattern   = regexp.MustCompile(`^[A-Z][A-Z0-9]*$`)
	tpmPattern     = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,4})?$`)
	weightPattern  = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,3})?$`)
	machinePattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// Content is the writable content of a revision; Save replaces it whole (KD-03).
type Content struct {
	Header    Header
	Materials []Material
	Steps     []Step
	Packing   Packing
	Notes     string
}

func invalidf(base error, format string, args ...any) error {
	return fmt.Errorf("%w: %s", base, fmt.Sprintf(format, args...))
}

func tooLong(field, v string, maxLen int) error {
	if len([]rune(v)) > maxLen {
		return invalidf(ErrInvalidContent, "%s must be at most %d characters", field, maxLen)
	}
	return nil
}

// Normalize trims and validates the content in place, then checks the graph rules
// of PRD F3.4. Read-only fields (ids, joined names, display names) are cleared.
func (c *Content) Normalize() error {
	if err := c.Header.normalize(); err != nil {
		return err
	}
	if err := c.Packing.normalize(); err != nil {
		return err
	}
	c.Notes = strings.TrimSpace(c.Notes)
	if err := tooLong("notes", c.Notes, MaxRevisionNotesLen); err != nil {
		return err
	}
	if len(c.Materials) > MaxMaterials {
		return invalidf(ErrInvalidContent, "at most %d materials", MaxMaterials)
	}
	if len(c.Steps) > MaxSteps {
		return invalidf(ErrInvalidContent, "at most %d steps", MaxSteps)
	}
	for i := range c.Materials {
		if err := c.Materials[i].normalize(); err != nil {
			return fmt.Errorf("material %d: %w", i+1, err)
		}
	}
	for i := range c.Steps {
		if err := c.Steps[i].normalize(); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return ValidateGraph(c.Materials, c.Steps)
}

func (h *Header) normalize() error {
	h.ClassificationCode = strings.ToUpper(strings.TrimSpace(h.ClassificationCode))
	h.ClassificationName = ""
	h.DevelopmentDate = strings.TrimSpace(h.DevelopmentDate)
	h.ProductDescription = strings.TrimSpace(h.ProductDescription)
	h.ProductDescDisplay = strings.TrimSpace(h.ProductDescDisplay)
	h.SrNo = strings.TrimSpace(h.SrNo)
	h.CustomerCode = strings.TrimSpace(h.CustomerCode)
	h.CustomerName = strings.TrimSpace(h.CustomerName)
	if h.ClassificationCode != "" {
		if _, err := NormalizeCode(h.ClassificationCode); err != nil {
			return invalidf(ErrInvalidContent, "classification_code: %v", err)
		}
	}
	if h.DevelopmentDate != "" {
		if _, err := time.Parse(developmentDateFormat, h.DevelopmentDate); err != nil {
			return invalidf(ErrInvalidContent, "development_date must be YYYY-MM-DD")
		}
	}
	for _, f := range []struct {
		name, v string
		maxLen  int
	}{
		{"product_description", h.ProductDescription, MaxProductDescLen},
		{"product_desc_display", h.ProductDescDisplay, MaxProductDescLen},
		{"sr_no", h.SrNo, MaxSrNoLen},
		{"customer_code", h.CustomerCode, MaxCustomerCodeLen},
		{"customer_name", h.CustomerName, MaxCustomerNameLen},
	} {
		if err := tooLong(f.name, f.v, f.maxLen); err != nil {
			return err
		}
	}
	return nil
}

func (p *Packing) normalize() error {
	p.FinalDescription = strings.TrimSpace(p.FinalDescription)
	p.PackingWeightKg = strings.TrimSpace(p.PackingWeightKg)
	if err := tooLong("final_description", p.FinalDescription, MaxFinalDescLen); err != nil {
		return err
	}
	if p.PackingWeightKg != "" && !weightPattern.MatchString(p.PackingWeightKg) {
		return invalidf(ErrInvalidContent, "packing_weight_kg must be a decimal with at most 3 decimals")
	}
	return nil
}

func (m *Material) normalize() error {
	m.ID, m.MaterialTypeName = 0, ""
	m.RefKey = strings.TrimSpace(m.RefKey)
	if m.RefKey == "" || len(m.RefKey) > MaxRefKeyLen || !refKeyPattern.MatchString(m.RefKey) {
		return invalidf(ErrInvalidContent, "ref_key %q must match ^[A-Za-z0-9_-]+$ (max %d)", m.RefKey, MaxRefKeyLen)
	}
	code, err := NormalizeCode(m.MaterialTypeCode)
	if err != nil {
		return invalidf(ErrInvalidContent, "material %s: material_type_code: %v", m.RefKey, err)
	}
	m.MaterialTypeCode = code
	if m.GroupNo < 1 || m.GroupNo > MaxGroupNo {
		return invalidf(ErrInvalidContent, "material %s: group_no must be 1..%d", m.RefKey, MaxGroupNo)
	}
	if m.Denier < 0 || m.Denier > MaxDenier || m.Filament < 0 || m.Filament > MaxDenier {
		return invalidf(ErrInvalidContent, "material %s: denier/filament must be 0..%d", m.RefKey, MaxDenier)
	}
	if err := ValidateSortOrder(m.SortOrder); err != nil {
		return invalidf(ErrInvalidContent, "material %s: %v", m.RefKey, err)
	}
	if err := m.normalizeSources(); err != nil {
		return err
	}
	return m.normalizeText()
}

// normalizeSources checks the source rows of KD-11 on their own; whether each source
// exists and the material graph has no cycle is checked by ValidateGraph.
func (m *Material) normalizeSources() error {
	if len(m.Sources) > MaxMaterialSources {
		return invalidf(ErrInvalidContent, "material %s: at most %d sources", m.RefKey, MaxMaterialSources)
	}
	seen := make(map[string]bool, len(m.Sources))
	for i := range m.Sources {
		src := &m.Sources[i]
		src.SourceRef = strings.TrimSpace(src.SourceRef)
		if src.SourceRef == "" || len(src.SourceRef) > MaxRefKeyLen || !refKeyPattern.MatchString(src.SourceRef) {
			return invalidf(ErrInvalidContent, "material %s: source ref_key %q must match ^[A-Za-z0-9_-]+$ (max %d)", m.RefKey, src.SourceRef, MaxRefKeyLen)
		}
		key := strings.ToLower(src.SourceRef)
		if key == strings.ToLower(m.RefKey) {
			return invalidf(ErrInvalidContent, "material %s cannot be its own source", m.RefKey)
		}
		if src.Ends < 1 || src.Ends > MaxEnds {
			return invalidf(ErrInvalidEnds, "material %s: source %q ends must be 1..%d", m.RefKey, src.SourceRef, MaxEnds)
		}
		if src.SortOrder < 0 || src.SortOrder > MaxChildSortOrder {
			return invalidf(ErrInvalidContent, "material %s: source sort order must be 0..%d", m.RefKey, MaxChildSortOrder)
		}
		if seen[key] {
			return invalidf(ErrDuplicateInput, "material %s: source %q listed twice", m.RefKey, src.SourceRef)
		}
		seen[key] = true
	}
	return nil
}

func (m *Material) normalizeText() error {
	fields := []struct {
		name   string
		v      *string
		maxLen int
	}{
		{"suitable_line", &m.SuitableLine, MaxMaterialTextLen},
		{"luster", &m.Luster, MaxMaterialTextLen},
		{"shade_name", &m.ShadeName, MaxMaterialTextLen},
		{"cross_section", &m.CrossSection, MaxMaterialTextLen},
		{"trial_code", &m.TrialCode, MaxMaterialCodeLen},
		{"item_code", &m.ItemCode, MaxMaterialCodeLen},
	}
	for _, f := range fields {
		*f.v = strings.TrimSpace(*f.v)
		if err := tooLong("material "+m.RefKey+" "+f.name, *f.v, f.maxLen); err != nil {
			return err
		}
	}
	return nil
}

func (s *Step) normalize() error {
	s.ID, s.ProcessTypeName = 0, ""
	s.Label = strings.ToUpper(strings.TrimSpace(s.Label))
	if len(s.Label) > MaxStepLabelLen || !labelPattern.MatchString(s.Label) {
		return invalidf(ErrInvalidContent, "label %q must match ^[A-Z][A-Z0-9]*$ (max %d)", s.Label, MaxStepLabelLen)
	}
	code, err := NormalizeCode(s.ProcessTypeCode)
	if err != nil {
		return invalidf(ErrInvalidContent, "step %s: process_type_code: %v", s.Label, err)
	}
	s.ProcessTypeCode = code
	if err := ValidateSortOrder(s.SortOrder); err != nil {
		return invalidf(ErrInvalidContent, "step %s: %v", s.Label, err)
	}
	if err := s.normalizeText(); err != nil {
		return err
	}
	if err := s.normalizeInputs(); err != nil {
		return err
	}
	if err := s.normalizeMachines(); err != nil {
		return err
	}
	return s.normalizeParams()
}

func (s *Step) normalizeText() error {
	s.OutputText = strings.TrimSpace(s.OutputText)
	s.Notes = strings.TrimSpace(s.Notes)
	s.TPM = strings.TrimSpace(s.TPM)
	if err := tooLong("step "+s.Label+" output_text", s.OutputText, MaxOutputTextLen); err != nil {
		return err
	}
	if err := tooLong("step "+s.Label+" notes", s.Notes, MaxStepNotesLen); err != nil {
		return err
	}
	if s.TPM != "" && !tpmPattern.MatchString(s.TPM) {
		return invalidf(ErrInvalidContent, "step %s: tpm must be a decimal with at most 4 decimals", s.Label)
	}
	switch s.TwistDirection {
	case TwistNone, TwistS, TwistZ:
		return nil
	default:
		return invalidf(ErrInvalidContent, "step %s: twist direction must be S or Z", s.Label)
	}
}

func (s *Step) normalizeInputs() error {
	if len(s.Inputs) > MaxStepInputs {
		return invalidf(ErrInvalidContent, "step %s: at most %d inputs", s.Label, MaxStepInputs)
	}
	seen := make(map[string]bool, len(s.Inputs))
	for i := range s.Inputs {
		in := &s.Inputs[i]
		in.SourceRef = strings.TrimSpace(in.SourceRef)
		if err := in.validate(s.Label); err != nil {
			return err
		}
		if in.SourceType == SourceStep {
			in.SourceRef = strings.ToUpper(in.SourceRef)
		}
		// Material ref_keys match case-insensitively (as in ValidateGraph), so the
		// duplicate key folds case too; step labels are already upper-case.
		key := string(in.SourceType) + "|" + strings.ToLower(in.SourceRef) + "|" + string(in.Position)
		if seen[key] {
			return invalidf(ErrDuplicateInput, "step %s: %s %q at position %q listed twice", s.Label, in.SourceType, in.SourceRef, in.Position)
		}
		seen[key] = true
	}
	return nil
}

func (in StepInput) validate(label string) error {
	switch in.SourceType {
	case SourceMaterial, SourceStep:
	default:
		return invalidf(ErrInvalidContent, "step %s: input source type must be MATERIAL or STEP", label)
	}
	if in.SourceRef == "" || len(in.SourceRef) > MaxRefKeyLen {
		return invalidf(ErrInvalidContent, "step %s: input source_ref must be 1..%d characters", label, MaxRefKeyLen)
	}
	switch in.Position {
	case PositionNone, PositionTop, PositionBottom:
	default:
		return invalidf(ErrInvalidContent, "step %s: input position must be TOP or BOTTOM", label)
	}
	if in.Ends < 1 || in.Ends > MaxEnds {
		return invalidf(ErrInvalidEnds, "step %s: input %q ends must be 1..%d", label, in.SourceRef, MaxEnds)
	}
	if in.SortOrder < 0 || in.SortOrder > MaxChildSortOrder {
		return invalidf(ErrInvalidContent, "step %s: input sort order must be 0..%d", label, MaxChildSortOrder)
	}
	return nil
}

func (s *Step) normalizeMachines() error {
	if len(s.Machines) > MaxStepMachines {
		return invalidf(ErrInvalidContent, "step %s: at most %d machines", s.Label, MaxStepMachines)
	}
	seen := make(map[string]bool, len(s.Machines))
	for i := range s.Machines {
		m := &s.Machines[i]
		m.MachineID = strings.ToLower(strings.TrimSpace(m.MachineID))
		m.MachineCode, m.MachineName = "", ""
		if !machinePattern.MatchString(m.MachineID) {
			return invalidf(ErrInvalidContent, "step %s: machine_id %q is not a UUID", s.Label, m.MachineID)
		}
		if seen[m.MachineID] {
			return invalidf(ErrInvalidContent, "step %s: machine %s listed twice", s.Label, m.MachineID)
		}
		seen[m.MachineID] = true
	}
	return nil
}

func (s *Step) normalizeParams() error {
	if len(s.Params) > MaxStepParams {
		return invalidf(ErrInvalidContent, "step %s: at most %d parameters", s.Label, MaxStepParams)
	}
	for i := range s.Params {
		p := &s.Params[i]
		p.Label, p.Value, p.Unit = strings.TrimSpace(p.Label), strings.TrimSpace(p.Value), strings.TrimSpace(p.Unit)
		if p.Label == "" || len([]rune(p.Label)) > MaxLabelLen {
			return invalidf(ErrInvalidContent, "step %s: parameter label must be 1..%d characters", s.Label, MaxLabelLen)
		}
		if len([]rune(p.Value)) > MaxParamValueLen || len([]rune(p.Unit)) > MaxUnitLen {
			return invalidf(ErrInvalidContent, "step %s: parameter %q value/unit too long", s.Label, p.Label)
		}
		if p.SortOrder < 0 || p.SortOrder > MaxChildSortOrder {
			return invalidf(ErrInvalidContent, "step %s: parameter sort order must be 0..%d", s.Label, MaxChildSortOrder)
		}
	}
	return nil
}
