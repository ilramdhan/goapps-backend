// Package mbspin provides domain logic for Melange Batch Spin (child of MB Head) management.
package mbspin

import (
	"context"

	"github.com/google/uuid"
)

// Repository defines the persistence interface for MB Spin.
type Repository interface {
	// Create persists a new MB Spin.
	Create(ctx context.Context, entity *Entity) error

	// GetByID retrieves an MB Spin by its UUID primary key.
	GetByID(ctx context.Context, id uuid.UUID) (*Entity, error)

	// List retrieves MB Spins with filtering and pagination.
	List(ctx context.Context, filter ListFilter) ([]*Entity, int64, error)

	// Update persists changes to an existing MB Spin.
	Update(ctx context.Context, entity *Entity) error

	// SoftDelete marks an MB Spin as deleted.
	SoftDelete(ctx context.Context, id uuid.UUID, deletedBy string) error

	// ExistsByID checks if an MB Spin with the given UUID exists.
	ExistsByID(ctx context.Context, id uuid.UUID) (bool, error)

	// ListLiveByMBCosting returns every live MB Spin with this mb_costing (name is NOT
	// unique), inactive ones included, ordered by created_at, mbs_id.
	ListLiveByMBCosting(ctx context.Context, mbCosting string) ([]*Entity, error)

	// GetByOrionItemCode retrieves the first active MB Spin with the given ORION item code.
	// Returns ErrNotFound if no match exists.
	GetByOrionItemCode(ctx context.Context, code string) (*Entity, error)

	// DuplicateSpin transactionally clones one spin into a fresh R&D child that
	// records its origin in mbs_parent_spin_id. See DuplicateInput for exactly
	// which columns are copied, nulled, and set.
	//
	// Returns ErrNotFound when the source spin is absent or soft-deleted,
	// ErrAlreadyDuplicated when the source itself already has a non-nil
	// mbs_parent_spin_id (only a root spin may be duplicated; lineage depth is
	// capped at one level), or ErrParentCycle / ErrMaxDuplicateDepth when the
	// source's lineage chain is unusable.
	DuplicateSpin(ctx context.Context, in DuplicateInput) (DuplicateOutput, error)

	// ListChildren returns the direct recalc CANDIDATES of a parent spin:
	// mbs_parent_spin_id = parentID AND deleted_at IS NULL AND status = StatusRnD.
	//
	// ⚠ Deliberately NOT "all children". Non-R&D children (Spinning / Boughtout /
	// NULL status) are excluded here (A7) — the caller reports them as skipped
	// using its own query, and the caller must NOT recurse: recalc is ONE level
	// deep, grandchildren never participate (R13).
	ListChildren(ctx context.Context, parentID uuid.UUID) ([]*Entity, error)

	// ExistsByOrionItemCode reports whether any non-deleted spin already carries
	// this ORION item code.
	//
	// ⚠ Intended ONLY for checking a value that is CHANGING. Callers must skip
	// the check for empty codes and for unchanged codes: 177 legacy codes are
	// shared by 466 rows, and saving those rows must keep working. Because the
	// check runs only when the code changes, the row being saved can never be
	// its own match, so no self-exclusion parameter is needed.
	ExistsByOrionItemCode(ctx context.Context, code string) (bool, error)

	// ResolveUniqueByOrionItemCode looks up non-deleted spins by ORION item
	// code and reports whether EXACTLY ONE matched.
	//
	// ⚠ Unlike GetByOrionItemCode (read/display path, D20/M2a deterministic
	// tie-breaker via ORDER BY ... LIMIT 1), this method is for the SAVE-time
	// resolution of cpp_value_mb_spin_id and MUST NOT pick a winner among
	// duplicates: 177 legacy ORION codes are shared by up to 16 rows each
	// (466 rows total). ok=false (with a zero uuid.UUID and a nil error) means
	// "zero or more than one match" — the caller must leave the resolved
	// column NULL rather than guessing. A real error is returned only for a
	// genuine query failure.
	ResolveUniqueByOrionItemCode(ctx context.Context, code string) (id uuid.UUID, ok bool, err error)

	// ListByOrionItemCode returns every non-deleted mst_mb_spin row sharing
	// the given ORION item code — the full candidate set behind an ambiguous
	// MB_SPIN lookup value.
	//
	// ⚠ Uses the IDENTICAL matching rule as ResolveUniqueByOrionItemCode
	// (mbs_orion_item_code = code AND deleted_at IS NULL, no mbs_is_active
	// filter, no TRIM/UPPER normalization) so the candidate list shown to the
	// user never disagrees with what Upsert would resolve to on save.
	// Ordered by created_at, mbs_id for a stable, deterministic display order.
	ListByOrionItemCode(ctx context.Context, code string) ([]*Entity, error)

	// HasChildren reports whether any OTHER mst_mb_spin row still points at this
	// spin via mbs_parent_spin_id and is not soft-deleted. Unlike ListChildren,
	// this considers a child with ANY status (not just R&D candidates) — it
	// exists to protect lineage integrity for delete, a different concern from
	// the recalc fan-out that ListChildren serves.
	HasChildren(ctx context.Context, id uuid.UUID) (bool, error)

	// IsUsedByCostProduct reports whether any cost_product_parameter row
	// references this spin via cpp_value_mb_spin_id. cost_product_parameter has
	// no soft-delete column, so any matching row counts.
	IsUsedByCostProduct(ctx context.Context, id uuid.UUID) (bool, error)
}

// MaxLineageDepth caps the mbs_parent_spin_id walk-up performed before a
// duplicate. A chain longer than this is treated as corrupt data rather than a
// legitimately deep lineage, so the walk can never run unbounded.
const MaxLineageDepth = 32

// MaxRecalcChildren caps the recalc fan-out from one parent. Beyond this the
// caller must fall back to a manual recalc (ErrTooManyChildren). The largest
// head observed in production carries 15 spins.
const MaxRecalcChildren = 20

// DuplicateInput is the payload for DuplicateSpin.
//
// Column policy, fixed by A5 / D19 as amended by D31/D32 — the persistence
// layer (insertClone in mb_spin_duplicate.go) implements exactly this. Kept
// in sync with the actual INSERT so this comment can be audited straight off
// the code — see mb_spin_column_parity_test.go, which fails the build if
// insertClone ever drops a column that the plain-create path (createSpinOn)
// still writes:
//
//	COPIED  : mbs_mbh_id, mbs_denier, mbs_filament, mbs_dozing, mbs_cc,
//	          mbs_cost_rate_mkt, mbs_ldr_prsn,
//	          mbs_final_product, mbs_lesture, mbs_shade_code, mbs_shade_name,
//	          mbs_cross_section (unless CrossSection overrides it),
//	          mbs_vs_number, mbs_lusture_code,
//	          mbs_mb_costing (D31=B — copied; previously nulled)
//	LDR     : RunLDRPct set => run_ldr = calculated = value, adjustment NULL,
//	          ACTUAL + fixed. RunLDRPct nil (mb-doz-cross) => run_ldr NULL,
//	          calculated = LDRCalculatedPct (scaled) or source, adjustment NULL,
//	          CALCULATED / NOT_CALCULATED, not actual, not fixed.
//	NULLED  : mbs_oracle_sys_id, mbs_orion_item_code
//	          (ERP/identity keys — a clone is not yet known to any ERP)
//	SET     : mbs_id (fresh uuid), mbs_mgt_name (source name + " (copy)"
//	          unless overridden), mbs_parent_spin_id = SourceSpinID,
//	          mbs_duplicated_at/by, mbs_status = StatusRnD (D5),
//	          mbs_is_active = TRUE,
//	          mbs_cost_product_id = the parent HEAD's mbh_cost_product_id
//	          (may be NULL, D18),
//	          mbs_ldr_is_fixed = FALSE and mbs_dozing_is_fixed = FALSE — written
//	          EXPLICITLY, never left NULL, because NULL means "fixed" and would
//	          permanently exclude the clone from recalc,
//	          created_at/by,
//	          mbs_fg_product_id/mbs_fg_item_code = DuplicateInput.FgProductID's
//	          POY (item code snapshot), mbs_fg_link_source = DUPLICATE — only
//	          when FgProductID is set; otherwise left NULL (legacy behavior)
//	DEFAULT : mbs_last_recalc_at/by, updated_at/by, deleted_at/by — left at
//	          their column defaults (not written by insertClone at all)
type DuplicateInput struct {
	// SourceSpinID is the spin to clone; it becomes the clone's mbs_parent_spin_id.
	SourceSpinID uuid.UUID
	// MgtName overrides the clone's name. nil => source name + " (copy)".
	MgtName *string
	// Denier overrides the copied mbs_denier. nil => copy the source value.
	Denier *float64
	// Filament overrides the copied mbs_filament. nil => copy the source value.
	Filament *int
	// ActorUserID lands in created_by and mbs_duplicated_by.
	ActorUserID string
	// FgProductID optionally links the clone to an FG (POY) product. nil => no
	// FG link (legacy behavior). The source spin's own FG is NEVER copied onto the
	// clone: same shade + same FG would immediately violate uix_mbs_shade_fg_live,
	// so an unset FgProductID yields NULL/NULL/NULL. When set, DuplicateSpin validates
	// POY-ness and shade (vs the SOURCE spin) in the same tx (ErrFgNotPoy,
	// ErrFgShadeMismatch) and maps a unique violation to ErrSpinShadeFgExists.
	FgProductID *int64
	// RunLDRPct, when non-nil (> 0), is the clone's own LDR: run_ldr and
	// ldr_calculated = value, adjustment NULL, LDR locked ACTUAL (immune to the
	// parent's LDR cascade). nil => run_ldr NULL, ldr_calculated =
	// LDRCalculatedPct (or the source's when that is nil too), adjustment NULL,
	// type CALCULATED (NOT_CALCULATED when calculated is NULL), not actual/fixed.
	RunLDRPct *float64
	// LDRCalculatedPct is the clone's calculated LDR, used only when RunLDRPct is
	// nil. The application layer passes the source LDR scaled to the clone's
	// denier/filament (mbdozing.ScaleLDR). nil => copy the source value.
	LDRCalculatedPct *float64
	// CrossSection overrides the copied mbs_cross_section (already validated
	// against active mst_mb_cross_section codes). nil => copy the source value.
	CrossSection *string
	// RequireLiveHead makes DuplicateSpin reject (ErrDuplicateSourceNotLive) a
	// source whose MB head is soft-deleted or inactive. Set by the user-facing
	// handler only; the active-sync tool duplicates onto inactive heads on purpose.
	RequireLiveHead bool
}

// DuplicateOutput is the result of a successful DuplicateSpin.
type DuplicateOutput struct {
	// NewSpinID is the primary key of the freshly inserted clone.
	NewSpinID uuid.UUID
	// ParentSpinID echoes the source, i.e. the value stored in mbs_parent_spin_id.
	ParentSpinID uuid.UUID
	// HeadID is the mbs_mbh_id shared by source and clone.
	HeadID uuid.UUID
	// MgtName is the name actually stored (override, or source + " (copy)").
	MgtName string
	// LineageDepth is how many ancestors the pre-insert walk-up traversed. Since
	// only a root spin (mbs_parent_spin_id IS NULL) may be duplicated —
	// ErrAlreadyDuplicated rejects any other source before this walk runs — this
	// is now always 0 in practice. Kept as a field (not removed) so a future
	// change to the depth cap does not require a wire/API change.
	LineageDepth int
}

// ListFilter contains filtering options for listing MB Spins.
type ListFilter struct {
	HeadID    uuid.UUID
	Search    string
	IsActive  *bool
	Page      int
	PageSize  int
	SortBy    string // "mbs_mgt_name", "mbs_denier", "created_at"
	SortOrder string // "asc", "desc"
	// FgProductID filters by mbs_fg_product_id; 0 = no filter.
	FgProductID int64
	// FgSearch matches the FG POY code/name or the FG Orion item code; "" = no filter.
	FgSearch string
	// IncludeSuperseded false (default) hides spins with mbs_superseded_by_spin_id set.
	IncludeSuperseded bool
	// ShadeCode filters by shade, loose match (case, spaces and dashes ignored); "" = no filter.
	ShadeCode string
}

// Validate normalizes filter values to safe defaults.
func (f *ListFilter) Validate() {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 {
		f.PageSize = 10
	}
	if f.PageSize > 100 {
		f.PageSize = 100
	}
	if f.SortBy == "" {
		f.SortBy = "mbs_mgt_name"
	}
	if f.SortOrder == "" {
		f.SortOrder = "asc"
	}
}

// Offset returns the pagination offset.
func (f *ListFilter) Offset() int {
	return (f.Page - 1) * f.PageSize
}

// FgProduct is the minimal cost_product_master projection needed to validate an FG (POY)
// link candidate.
type FgProduct struct {
	ID          int64
	Code        string
	Name        string
	ErpItemCode *string // cpm_erp_item_code (Orion code snapshot source)
	ShadeCode   *string // cpm_shade_code; nil/blank = empty
	TypeCode    string  // cost_product_type.cpt_type_code, e.g. "POY"
	IsActive    bool
}

// FgProductReader loads POY candidates and fills an empty POY shade.
type FgProductReader interface {
	// GetFgProduct returns the product, or ErrFgNotPoy when it does not exist.
	// POY-ness / active state are checked by the caller from TypeCode / IsActive.
	GetFgProduct(ctx context.Context, id int64) (*FgProduct, error)

	// FillEmptyFgShade sets cpm_shade_code on the product only while it is still empty.
	// Reports whether a row was updated.
	FillEmptyFgShade(ctx context.Context, id int64, shadeCode, actor string) (bool, error)
}
