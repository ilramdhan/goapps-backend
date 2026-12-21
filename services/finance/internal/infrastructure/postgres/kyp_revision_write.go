package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

// SaveDraft replaces the whole content of a DRAFT revision in one transaction (KD-03)
// and returns it as read back inside that transaction. The head row is locked first,
// the same lock K005 release/create-revision take.
func (r *KypDocumentRepository) SaveDraft(ctx context.Context, kypID int64, revNo int32, c kyp.Content, actor string) (*kyp.Revision, error) {
	var saved *kyp.Revision
	err := r.db.Transaction(ctx, func(tx *sql.Tx) error {
		revisionID, err := lockDraft(ctx, tx, kypID, revNo)
		if err != nil {
			return err
		}
		if err := checkMasterRefs(ctx, tx, c); err != nil {
			return err
		}
		now := time.Now().UTC()
		if err := saveRevisionHeader(ctx, tx, revisionID, c, actor, now); err != nil {
			return err
		}
		if err := replaceContent(ctx, tx, revisionID, c); err != nil {
			return err
		}
		if err := touchHead(ctx, tx, kypID, actor, now); err != nil {
			return err
		}
		saved, err = readRevision(ctx, tx, kypID, revNo)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("save kyp revision: %w", kypMapWriteErr(err))
	}
	return saved, nil
}

// replaceContent swaps the materials and steps (with their children) of a DRAFT for those of c.
func replaceContent(ctx context.Context, tx *sql.Tx, revisionID int64, c kyp.Content) error {
	// Children cascade: inputs, machines, params and material sources go with their steps/materials.
	if _, err := tx.ExecContext(ctx, `DELETE FROM kyp_step WHERE revision_id = $1`, revisionID); err != nil {
		return fmt.Errorf("clear kyp steps: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM kyp_material WHERE revision_id = $1`, revisionID); err != nil {
		return fmt.Errorf("clear kyp materials: %w", err)
	}
	matIDs, err := insertMaterials(ctx, tx, revisionID, c.Materials)
	if err != nil {
		return err
	}
	if err := insertMaterialSources(ctx, tx, revisionID, c.Materials, matIDs); err != nil {
		return err
	}
	stepIDs, err := insertSteps(ctx, tx, revisionID, c.Steps)
	if err != nil {
		return err
	}
	return insertStepChildren(ctx, tx, revisionID, c.Steps, matIDs, stepIDs)
}

// lockHead locks the kyp_head row (FOR UPDATE, or FOR SHARE when shared) so that save, release,
// create-revision and delete of one KYP are serialized; ErrKypNotFound when it does not exist.
func lockHead(ctx context.Context, tx *sql.Tx, kypID int64, shared bool) error {
	mode := "UPDATE"
	if shared {
		mode = "SHARE"
	}
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT kyp_id FROM kyp_head WHERE kyp_id = $1 FOR `+mode, kypID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return kyp.ErrKypNotFound
	}
	if err != nil {
		return fmt.Errorf("lock kyp head: %w", err)
	}
	return nil
}

// lockRevision locks one revision row and returns its id and status; ErrRevisionNotFound.
func lockRevision(ctx context.Context, tx *sql.Tx, kypID int64, revNo int32) (int64, kyp.RevisionStatus, error) {
	var (
		revisionID int64
		status     string
	)
	err := tx.QueryRowContext(ctx, `SELECT revision_id, status FROM kyp_revision WHERE kyp_id = $1 AND rev_no = $2 FOR UPDATE`,
		kypID, revNo).Scan(&revisionID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", kyp.ErrRevisionNotFound
	}
	if err != nil {
		return 0, "", fmt.Errorf("lock kyp revision: %w", err)
	}
	return revisionID, kyp.RevisionStatus(status), nil
}

// lockDraft locks the head, then returns the revision id when it is a DRAFT.
func lockDraft(ctx context.Context, tx *sql.Tx, kypID int64, revNo int32) (int64, error) {
	if err := lockHead(ctx, tx, kypID, false); err != nil {
		return 0, err
	}
	revisionID, status, err := lockRevision(ctx, tx, kypID, revNo)
	if err != nil {
		return 0, err
	}
	if err := status.EnsureEditable(); err != nil {
		return 0, err
	}
	return revisionID, nil
}

func saveRevisionHeader(ctx context.Context, tx *sql.Tx, revisionID int64, c kyp.Content, actor string, now time.Time) error {
	h, p := c.Header, c.Packing
	_, err := tx.ExecContext(ctx, `UPDATE kyp_revision SET classification_code = $2, development_date = $3,
		product_description = $4, product_desc_display = $5, sr_no = $6, customer_code = $7, customer_name = $8,
		notes = $9, final_description = $10, packing_weight_kg = $11, packing_pos_x = $12, packing_pos_y = $13,
		updated_at = $14, updated_by = $15 WHERE revision_id = $1`,
		revisionID, nullIfEmpty(h.ClassificationCode), nullIfEmpty(h.DevelopmentDate), h.ProductDescription,
		nullIfEmpty(h.ProductDescDisplay), nullIfEmpty(h.SrNo), nullIfEmpty(h.CustomerCode), nullIfEmpty(h.CustomerName),
		c.Notes, p.FinalDescription, nullIfEmpty(p.PackingWeightKg), p.PositionX, p.PositionY, now, actor)
	if err != nil {
		return fmt.Errorf("update kyp revision header: %w", err)
	}
	return nil
}

func insertMaterials(ctx context.Context, tx *sql.Tx, revisionID int64, materials []kyp.Material) (map[string]int64, error) {
	ids := make(map[string]int64, len(materials))
	for _, m := range materials {
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO kyp_material (revision_id, ref_key, group_no, material_type_code,
			suitable_line, denier, filament, luster, shade_name, cross_section, trial_code, item_code, sort_order,
			position_x, position_y) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) RETURNING material_id`,
			revisionID, m.RefKey, m.GroupNo, m.MaterialTypeCode, m.SuitableLine, m.Denier, m.Filament, m.Luster,
			m.ShadeName, m.CrossSection, m.TrialCode, m.ItemCode, m.SortOrder, m.PositionX, m.PositionY).Scan(&id); err != nil {
			return nil, fmt.Errorf("insert kyp material %s: %w", m.RefKey, err)
		}
		ids[strings.ToLower(m.RefKey)] = id
	}
	return ids, nil
}

// insertMaterialSources writes the material sources of KD-11; matIDs maps lower-case ref_key to material_id.
func insertMaterialSources(ctx context.Context, tx *sql.Tx, revisionID int64, materials []kyp.Material, matIDs map[string]int64) error {
	for _, m := range materials {
		matID := matIDs[strings.ToLower(m.RefKey)]
		for _, src := range m.Sources {
			srcID, ok := matIDs[strings.ToLower(src.SourceRef)]
			if !ok {
				return fmt.Errorf("%w: material %s: source material %q", kyp.ErrUnknownReference, m.RefKey, src.SourceRef)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO kyp_material_source (revision_id, material_id, source_material_id,
				ends, sort_order) VALUES ($1,$2,$3,$4,$5)`, revisionID, matID, srcID, src.Ends, src.SortOrder); err != nil {
				return fmt.Errorf("insert kyp material source %s<-%s: %w", m.RefKey, src.SourceRef, err)
			}
		}
	}
	return nil
}

func insertSteps(ctx context.Context, tx *sql.Tx, revisionID int64, steps []kyp.Step) (map[string]int64, error) {
	ids := make(map[string]int64, len(steps))
	for _, s := range steps {
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO kyp_step (revision_id, label, process_type_code, sort_order,
			output_text, tpm, twist_direction, notes, position_x, position_y)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING step_id`,
			revisionID, s.Label, s.ProcessTypeCode, s.SortOrder, s.OutputText, nullIfEmpty(s.TPM),
			nullIfEmpty(string(s.TwistDirection)), s.Notes, s.PositionX, s.PositionY).Scan(&id); err != nil {
			return nil, fmt.Errorf("insert kyp step %s: %w", s.Label, err)
		}
		ids[strings.ToUpper(s.Label)] = id
	}
	return ids, nil
}

func insertStepChildren(ctx context.Context, tx *sql.Tx, revisionID int64, steps []kyp.Step, matIDs, stepIDs map[string]int64) error {
	for _, s := range steps {
		stepID := stepIDs[strings.ToUpper(s.Label)]
		for _, in := range s.Inputs {
			var matID, srcStepID sql.NullInt64
			if in.SourceType == kyp.SourceMaterial {
				matID = sql.NullInt64{Int64: matIDs[strings.ToLower(in.SourceRef)], Valid: true}
			} else {
				srcStepID = sql.NullInt64{Int64: stepIDs[strings.ToUpper(in.SourceRef)], Valid: true}
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO kyp_step_input (revision_id, step_id, source_material_id,
				source_step_id, position, ends, sort_order) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
				revisionID, stepID, matID, srcStepID, nullIfEmpty(string(in.Position)), in.Ends, in.SortOrder); err != nil {
				return fmt.Errorf("insert kyp step input %s<-%s: %w", s.Label, in.SourceRef, err)
			}
		}
		for _, m := range s.Machines {
			if _, err := tx.ExecContext(ctx, `INSERT INTO kyp_step_machine (step_id, machine_id) VALUES ($1, $2::uuid)`,
				stepID, m.MachineID); err != nil {
				return fmt.Errorf("insert kyp step machine %s: %w", s.Label, err)
			}
		}
		for _, p := range s.Params {
			if _, err := tx.ExecContext(ctx, `INSERT INTO kyp_step_param (step_id, label, value, unit, sort_order)
				VALUES ($1,$2,$3,$4,$5)`, stepID, p.Label, p.Value, p.Unit, p.SortOrder); err != nil {
				return fmt.Errorf("insert kyp step param %s: %w", s.Label, err)
			}
		}
	}
	return nil
}
