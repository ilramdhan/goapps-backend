package kyp

import (
	"strconv"
	"strings"
	"time"
)

// Limits of the KYP document, shared with finance/v1/kyp.proto and the kyp_* table CHECKs.
const (
	MaxKypNameLen         = 100
	MaxDuplicateNoteLen   = 500
	MaxMaterials          = 100
	MaxSteps              = 100
	MaxStepInputs         = 20
	MaxMaterialSources    = 20
	MaxStepMachines       = 10
	MaxStepParams         = 50
	MaxRefKeyLen          = 30
	MaxStepLabelLen       = 10
	MaxGroupNo            = 50
	MaxDenier             = 100000
	MaxEnds               = 999
	MaxChildSortOrder     = 1000
	MaxRevisionNotesLen   = 2000
	MaxStepNotesLen       = 1000
	MaxOutputTextLen      = 500
	MaxParamValueLen      = 200
	MaxProductDescLen     = 200
	MaxSrNoLen            = 100
	MaxCustomerCodeLen    = 50
	MaxCustomerNameLen    = 200
	MaxFinalDescLen       = 200
	MaxMaterialTextLen    = 100
	MaxMaterialCodeLen    = 50
	developmentDateFormat = "2006-01-02"
)

// RevisionStatus is the lifecycle state of a revision (KD-03).
type RevisionStatus string

// Revision states (chk_kyp_revision_status).
const (
	StatusDraft      RevisionStatus = "DRAFT"
	StatusReleased   RevisionStatus = "RELEASED"
	StatusSuperseded RevisionStatus = "SUPERSEDED"
)

// SourceType says what a step input points at.
type SourceType string

// Step input sources.
const (
	SourceMaterial SourceType = "MATERIAL"
	SourceStep     SourceType = "STEP"
)

// Position is the TOP/BOTTOM position of a step input; empty = none.
type Position string

// Input positions (chk_kyp_step_input_position).
const (
	PositionNone   Position = ""
	PositionTop    Position = "TOP"
	PositionBottom Position = "BOTTOM"
)

// TwistDirection is the S/Z twist of a step output; empty = none.
type TwistDirection string

// Twist directions (chk_kyp_step_twist).
const (
	TwistNone TwistDirection = ""
	TwistS    TwistDirection = "S"
	TwistZ    TwistDirection = "Z"
)

// Header is the header block of a revision (PRD section 4, KD-08).
type Header struct {
	ClassificationCode string
	ClassificationName string // read-time join
	DevelopmentDate    string // YYYY-MM-DD or empty
	ProductDescription string
	ProductDescDisplay string
	SrNo               string
	CustomerCode       string // empty = free text or none
	CustomerName       string // master snapshot when CustomerCode is set, else typed text
}

// Material is one raw material of a revision, addressed by RefKey.
type Material struct {
	ID               int64
	RefKey           string
	GroupNo          int32
	MaterialTypeCode string
	MaterialTypeName string // read-time join
	SuitableLine     string
	Denier           int32
	Filament         int32
	Luster           string
	ShadeName        string
	CrossSection     string
	TrialCode        string
	ItemCode         string
	SortOrder        int32
	Sources          []MaterialSource // KD-11: materials this one is made from; empty for a raw material
	PositionX        float64
	PositionY        float64
}

// MaterialSource is one source of a material (KD-11, e.g. POY -> ATY): another material of
// the same revision, by ref_key, with the ends taken from it. Steps are never a source.
type MaterialSource struct {
	SourceRef string
	Ends      int32
	SortOrder int32
}

// StepInput is one input of a step: a material (by ref_key) or another step (by label).
type StepInput struct {
	SourceType SourceType
	SourceRef  string
	Position   Position
	Ends       int32
	SortOrder  int32
}

// StepMachine is a machine used by a step (mst_machine).
type StepMachine struct {
	MachineID   string
	MachineCode string // read-time join
	MachineName string // read-time join
}

// StepParam is one parameter row of a step (KD-02).
type StepParam struct {
	Label     string
	Value     string
	Unit      string
	SortOrder int32
}

// Step is one process step of a revision, addressed by Label.
type Step struct {
	ID              int64
	Label           string
	ProcessTypeCode string
	ProcessTypeName string // read-time join
	SortOrder       int32
	OutputText      string
	TPM             string // decimal string, empty = none
	TwistDirection  TwistDirection
	Notes           string
	Inputs          []StepInput
	Machines        []StepMachine
	Params          []StepParam
	PositionX       float64
	PositionY       float64
}

// Packing is the final/packing node of a revision.
type Packing struct {
	FinalDescription string
	PackingWeightKg  string // decimal string, empty = none
	PositionX        float64
	PositionY        float64
}

// Revision is the full content of one revision of a KYP (KD-02).
type Revision struct {
	ID         int64
	KypID      int64
	KypName    string // read-time join
	RevNo      int32
	Status     RevisionStatus
	Header     Header
	Materials  []Material
	Steps      []Step
	Packing    Packing
	Notes      string
	ReleasedAt *time.Time
	ReleasedBy string
	Audit
}

// RevisionSummary is one row of the revision history of a KYP.
type RevisionSummary struct {
	ID         int64
	RevNo      int32
	Status     RevisionStatus
	ReleasedAt *time.Time
	ReleasedBy string
	Notes      string
	Audit
}

// Document is a KYP head plus a summary of its newest revision (PRD F2.1, F2.5).
type Document struct {
	ID                 int64
	Name               string
	DuplicatedFromID   int64 // 0 = none
	DuplicatedFromName string
	DuplicateNote      string
	LatestRevNo        int32
	LatestStatus       RevisionStatus
	HasDraft           bool
	RevisionCount      int32
	ClassificationCode string
	ClassificationName string
	CustomerCode       string
	CustomerName       string
	ProductDescription string
	DevelopmentDate    string
	Audit
}

// DocumentFilter is the list input of KYP documents (PRD F2.5). Filters apply to the newest revision.
type DocumentFilter struct {
	Search             string // KYP name or product description
	ClassificationCode string
	Status             RevisionStatus // empty = all
	Customer           string         // customer code (exact) or partial name
	Page               int
	PageSize           int
	SortBy             string // name, classification, customer, status, created_at, updated_at
	SortOrder          string // asc, desc
}

// Normalize applies paging defaults (page >= 1, page size 1..100, default size 10).
func (f *DocumentFilter) Normalize() {
	lf := ListFilter{Page: f.Page, PageSize: f.PageSize}
	lf.Normalize()
	f.Page, f.PageSize = lf.Page, lf.PageSize
	f.Search = strings.TrimSpace(f.Search)
	f.ClassificationCode = strings.ToUpper(strings.TrimSpace(f.ClassificationCode))
	f.Customer = strings.TrimSpace(f.Customer)
}

// Offset returns the SQL offset.
func (f DocumentFilter) Offset() int { return (f.Page - 1) * f.PageSize }

// NormalizeKypName trims and validates a KYP name (1..100 chars). Case is kept;
// uniqueness is case-insensitive (uq_kyp_head_name).
func NormalizeKypName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if n == "" || len([]rune(n)) > MaxKypNameLen {
		return "", ErrInvalidKypName
	}
	return n, nil
}

// MaterialDisplayName builds the material name of KD-04:
// "{type} {denier}/{filament} {luster/type of tex} {shade name}", empty parts skipped.
// typeLabel is the material type name (or code when the name is unknown).
func MaterialDisplayName(typeLabel string, denier, filament int32, luster, shade string) string {
	parts := make([]string, 0, 4)
	if t := strings.TrimSpace(typeLabel); t != "" {
		parts = append(parts, t)
	}
	if df := denierFilament(denier, filament); df != "" {
		parts = append(parts, df)
	}
	for _, s := range []string{luster, shade} {
		if t := strings.TrimSpace(s); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

func denierFilament(denier, filament int32) string {
	d, f := strconv.Itoa(int(denier)), strconv.Itoa(int(filament))
	switch {
	case denier > 0 && filament > 0:
		return d + "/" + f
	case denier > 0:
		return d
	case filament > 0:
		return "/" + f
	default:
		return ""
	}
}

// DisplayName returns the generated name of the material (KD-04). The type name is
// used when known (read-time join), else the type code with "_" shown as a space.
func (m Material) DisplayName() string {
	label := m.MaterialTypeName
	if strings.TrimSpace(label) == "" {
		label = strings.ReplaceAll(m.MaterialTypeCode, "_", " ")
	}
	return MaterialDisplayName(label, m.Denier, m.Filament, m.Luster, m.ShadeName)
}

// IsDraft reports whether the revision may still be edited (KD-03: RELEASED and SUPERSEDED are immutable).
func (s RevisionStatus) IsDraft() bool { return s == StatusDraft }

// EnsureEditable returns ErrRevisionNotDraft unless the status is DRAFT.
func (s RevisionStatus) EnsureEditable() error {
	if !s.IsDraft() {
		return ErrRevisionNotDraft
	}
	return nil
}

// NewDocument validates the inputs of CreateKyp: a name and the header of the
// empty DRAFT revision 0 (PRD F2.1).
func NewDocument(name string, header Header, actor string) (string, Content, error) {
	n, err := NormalizeKypName(name)
	if err != nil {
		return "", Content{}, err
	}
	if strings.TrimSpace(actor) == "" {
		return "", Content{}, ErrEmptyActor
	}
	c := Content{Header: header}
	if err := c.Normalize(); err != nil {
		return "", Content{}, err
	}
	return n, c, nil
}

// NormalizeDuplicateNote trims the origin note of DuplicateKyp and checks its length (max 500).
func NormalizeDuplicateNote(note string) (string, error) {
	n := strings.TrimSpace(note)
	if err := tooLong("note", n, MaxDuplicateNoteLen); err != nil {
		return "", err
	}
	return n, nil
}

// Content returns the writable content of the revision, used to copy it into a new
// revision or KYP (PRD F2.3, F2.4). Slices are shared with the receiver.
func (r *Revision) Content() Content {
	return Content{Header: r.Header, Materials: r.Materials, Steps: r.Steps, Packing: r.Packing, Notes: r.Notes}
}

// ValidateForRelease checks that the revision may be released: it must be a DRAFT, have
// at least one process step, and pass the graph rules of PRD F3.4. An empty draft is
// valid to save but not to release.
func (r *Revision) ValidateForRelease() error {
	if err := r.Status.EnsureEditable(); err != nil {
		return err
	}
	if len(r.Steps) == 0 {
		return ErrEmptyRevision
	}
	return ValidateGraph(r.Materials, r.Steps)
}
