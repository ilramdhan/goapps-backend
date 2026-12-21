package kyp

import (
	"regexp"
	"strings"
	"time"
)

// Limits shared with finance/v1/kyp_master.proto and the kyp_* table CHECKs.
const (
	MaxCodeLen        = 30
	MaxNameLen        = 100
	MaxLabelLen       = 100
	MaxUnitLen        = 30
	MaxSortOrder      = 10000
	MaxTemplateParams = 50
)

var codePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_ -]*$`)

// Material attribute fields a material type may mark as relevant (chk_kyp_material_type_fields).
const (
	FieldSuitableLine = "SUITABLE_LINE"
	FieldDenier       = "DENIER"
	FieldFilament     = "FILAMENT"
	FieldLuster       = "LUSTER"
	FieldCrossSection = "CROSS_SECTION"
	FieldShadeName    = "SHADE_NAME"
	FieldTrialCode    = "TRIAL_CODE"
	FieldItemCode     = "ITEM_CODE"
)

var allowedFields = map[string]bool{
	FieldSuitableLine: true, FieldDenier: true, FieldFilament: true, FieldLuster: true,
	FieldCrossSection: true, FieldShadeName: true, FieldTrialCode: true, FieldItemCode: true,
}

// Audit holds the audit columns shared by the master tables.
type Audit struct {
	CreatedAt time.Time
	CreatedBy string
	UpdatedAt *time.Time
	UpdatedBy *string
}

// ParamTemplate is one parameter row of a process type template (label + unit).
type ParamTemplate struct {
	Label     string
	Unit      string
	SortOrder int32
}

// ProcessType is a process kind (PLY, TFO, CABLING, ...) with an optional parameter template.
type ProcessType struct {
	ID        int64
	Code      string
	Name      string
	SortOrder int32
	IsActive  bool
	Params    []ParamTemplate
	Audit
}

// Classification is a KYP classification (DOPEDYED, SPACE DYED, ...).
type Classification struct {
	ID        int64
	Code      string
	Name      string
	SortOrder int32
	IsActive  bool
	Audit
}

// MaterialType is a material kind (BASE POY, DTY, ...) with the attribute fields it uses.
type MaterialType struct {
	ID             int64
	Code           string
	Name           string
	SortOrder      int32
	IsActive       bool
	RelevantFields []string
	Audit
}

// NormalizeCode trims and upper-cases a code, then validates it.
func NormalizeCode(code string) (string, error) {
	c := strings.ToUpper(strings.TrimSpace(code))
	if c == "" {
		return "", ErrEmptyCode
	}
	if len(c) > MaxCodeLen || !codePattern.MatchString(c) {
		return "", ErrInvalidCode
	}
	return c, nil
}

// NormalizeName trims and validates a display name.
func NormalizeName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if n == "" {
		return "", ErrEmptyName
	}
	if len([]rune(n)) > MaxNameLen {
		return "", ErrNameTooLong
	}
	return n, nil
}

// ValidateSortOrder checks the display order range.
func ValidateSortOrder(s int32) error {
	if s < 0 || s > MaxSortOrder {
		return ErrInvalidSortOrder
	}
	return nil
}

// NormalizeParams trims and validates a parameter template (max 50 rows).
func NormalizeParams(in []ParamTemplate) ([]ParamTemplate, error) {
	if len(in) > MaxTemplateParams {
		return nil, ErrTooManyParams
	}
	out := make([]ParamTemplate, 0, len(in))
	for _, p := range in {
		label, unit := strings.TrimSpace(p.Label), strings.TrimSpace(p.Unit)
		if label == "" || len([]rune(label)) > MaxLabelLen || len([]rune(unit)) > MaxUnitLen {
			return nil, ErrInvalidParam
		}
		if err := ValidateSortOrder(p.SortOrder); err != nil {
			return nil, ErrInvalidParam
		}
		out = append(out, ParamTemplate{Label: label, Unit: unit, SortOrder: p.SortOrder})
	}
	return out, nil
}

// NormalizeFields validates the relevant attribute fields: allowed values, unique, max 8.
func NormalizeFields(in []string) ([]string, error) {
	if len(in) > len(allowedFields) {
		return nil, ErrTooManyFields
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, f := range in {
		if !allowedFields[f] {
			return nil, ErrInvalidField
		}
		if seen[f] {
			return nil, ErrDuplicateField
		}
		seen[f] = true
		out = append(out, f)
	}
	return out, nil
}

// basics validates the fields shared by every master entity.
func basics(code, name string, sort int32, actor string) (c, n string, err error) {
	if strings.TrimSpace(actor) == "" {
		return "", "", ErrEmptyActor
	}
	if c, err = NormalizeCode(code); err != nil {
		return "", "", err
	}
	if n, err = NormalizeName(name); err != nil {
		return "", "", err
	}
	if err = ValidateSortOrder(sort); err != nil {
		return "", "", err
	}
	return c, n, nil
}

// NewProcessType builds an active process type.
func NewProcessType(code, name string, sort int32, params []ParamTemplate, actor string) (*ProcessType, error) {
	c, n, err := basics(code, name, sort, actor)
	if err != nil {
		return nil, err
	}
	ps, err := NormalizeParams(params)
	if err != nil {
		return nil, err
	}
	return &ProcessType{Code: c, Name: n, SortOrder: sort, IsActive: true, Params: ps,
		Audit: Audit{CreatedAt: time.Now(), CreatedBy: actor}}, nil
}

// NewClassification builds an active classification.
func NewClassification(code, name string, sort int32, actor string) (*Classification, error) {
	c, n, err := basics(code, name, sort, actor)
	if err != nil {
		return nil, err
	}
	return &Classification{Code: c, Name: n, SortOrder: sort, IsActive: true,
		Audit: Audit{CreatedAt: time.Now(), CreatedBy: actor}}, nil
}

// NewMaterialType builds an active material type.
func NewMaterialType(code, name string, sort int32, fields []string, actor string) (*MaterialType, error) {
	c, n, err := basics(code, name, sort, actor)
	if err != nil {
		return nil, err
	}
	fs, err := NormalizeFields(fields)
	if err != nil {
		return nil, err
	}
	return &MaterialType{Code: c, Name: n, SortOrder: sort, IsActive: true, RelevantFields: fs,
		Audit: Audit{CreatedAt: time.Now(), CreatedBy: actor}}, nil
}

// MasterPatch is a partial update shared by the three master kinds; nil means unchanged.
type MasterPatch struct {
	Name      *string
	SortOrder *int32
	IsActive  *bool
}

// apply validates the patch and applies it to the common fields.
func (p MasterPatch) apply(name *string, sort *int32, active *bool, actor string) error {
	if strings.TrimSpace(actor) == "" {
		return ErrEmptyActor
	}
	if p.Name != nil {
		n, err := NormalizeName(*p.Name)
		if err != nil {
			return err
		}
		*name = n
	}
	if p.SortOrder != nil {
		if err := ValidateSortOrder(*p.SortOrder); err != nil {
			return err
		}
		*sort = *p.SortOrder
	}
	if p.IsActive != nil {
		*active = *p.IsActive
	}
	return nil
}

func stamp(a *Audit, actor string) {
	now := time.Now()
	a.UpdatedAt, a.UpdatedBy = &now, &actor
}

// Update applies a patch. ReplaceParams=true replaces the whole template (nil/empty clears it).
func (p *ProcessType) Update(patch MasterPatch, replaceParams bool, params []ParamTemplate, actor string) error {
	var ps []ParamTemplate
	if replaceParams {
		var err error
		if ps, err = NormalizeParams(params); err != nil {
			return err
		}
	}
	if err := patch.apply(&p.Name, &p.SortOrder, &p.IsActive, actor); err != nil {
		return err
	}
	if replaceParams {
		p.Params = ps
	}
	stamp(&p.Audit, actor)
	return nil
}

// Update applies a patch.
func (c *Classification) Update(patch MasterPatch, actor string) error {
	if err := patch.apply(&c.Name, &c.SortOrder, &c.IsActive, actor); err != nil {
		return err
	}
	stamp(&c.Audit, actor)
	return nil
}

// Update applies a patch. ReplaceFields=true replaces the relevant fields (nil/empty clears them).
func (m *MaterialType) Update(patch MasterPatch, replaceFields bool, fields []string, actor string) error {
	var fs []string
	if replaceFields {
		var err error
		if fs, err = NormalizeFields(fields); err != nil {
			return err
		}
	}
	if err := patch.apply(&m.Name, &m.SortOrder, &m.IsActive, actor); err != nil {
		return err
	}
	if replaceFields {
		m.RelevantFields = fs
	}
	stamp(&m.Audit, actor)
	return nil
}
