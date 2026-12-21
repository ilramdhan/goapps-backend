package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

// Release turns the DRAFT revision into RELEASED and the previous RELEASED one into
// SUPERSEDED in one transaction under the kyp_head row lock (KD-03). It refuses a
// revision without steps or with an invalid graph. Returns the released revision.
func (r *KypDocumentRepository) Release(ctx context.Context, kypID int64, revNo int32, actor string) (*kyp.Revision, error) {
	var released *kyp.Revision
	err := r.db.Transaction(ctx, func(tx *sql.Tx) error {
		if err := lockHead(ctx, tx, kypID, false); err != nil {
			return err
		}
		revisionID, status, err := lockRevision(ctx, tx, kypID, revNo)
		if err != nil {
			return err
		}
		if err := status.EnsureEditable(); err != nil {
			return err
		}
		draft, err := readRevision(ctx, tx, kypID, revNo)
		if err != nil {
			return err
		}
		if err := draft.ValidateForRelease(); err != nil {
			return err
		}
		now := time.Now().UTC()
		// The previous RELEASED goes first: uq_kyp_revision_one_released allows a single row.
		if _, err := tx.ExecContext(ctx, `UPDATE kyp_revision SET status = 'SUPERSEDED', updated_at = $2, updated_by = $3
			WHERE kyp_id = $1 AND status = 'RELEASED'`, kypID, now, actor); err != nil {
			return fmt.Errorf("supersede kyp revision: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE kyp_revision SET status = 'RELEASED', released_at = $2, released_by = $3,
			updated_at = $2, updated_by = $3 WHERE revision_id = $1`, revisionID, now, actor); err != nil {
			return fmt.Errorf("release kyp revision: %w", err)
		}
		if err := touchHead(ctx, tx, kypID, actor, now); err != nil {
			return err
		}
		released, err = readRevision(ctx, tx, kypID, revNo)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("release kyp: %w", kypMapWriteErr(err))
	}
	return released, nil
}

// CreateRevision copies the newest RELEASED revision into a new DRAFT (PRD F2.3) in one
// transaction under the head lock; ErrDraftExists when the KYP already has a DRAFT.
func (r *KypDocumentRepository) CreateRevision(ctx context.Context, kypID int64, actor string) (*kyp.Revision, error) {
	var created *kyp.Revision
	err := r.db.Transaction(ctx, func(tx *sql.Tx) error {
		if err := lockHead(ctx, tx, kypID, false); err != nil {
			return err
		}
		var drafts int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM kyp_revision WHERE kyp_id = $1 AND status = 'DRAFT'`,
			kypID).Scan(&drafts); err != nil {
			return fmt.Errorf("count kyp drafts: %w", err)
		}
		if drafts > 0 {
			return kyp.ErrDraftExists
		}
		srcNo, err := copySourceRevNo(ctx, tx, kypID, nil)
		if err != nil {
			return err
		}
		src, err := readRevision(ctx, tx, kypID, srcNo)
		if err != nil {
			return err
		}
		var next int32
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(rev_no), -1) + 1 FROM kyp_revision WHERE kyp_id = $1`,
			kypID).Scan(&next); err != nil {
			return fmt.Errorf("next kyp rev_no: %w", err)
		}
		now := time.Now().UTC()
		if err := copyRevision(ctx, tx, src, kypID, next, actor); err != nil {
			return err
		}
		if err := touchHead(ctx, tx, kypID, actor, now); err != nil {
			return err
		}
		created, err = readRevision(ctx, tx, kypID, next)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("create kyp revision: %w", kypMapWriteErr(err))
	}
	return created, nil
}

// Duplicate copies a revision of one KYP into a brand-new KYP (PRD F2.4): a new head
// named newName, remembering its origin, with the copy as DRAFT rev_no 0.
// srcRevNo nil = newest RELEASED, else the newest revision.
func (r *KypDocumentRepository) Duplicate(ctx context.Context, srcKypID int64, srcRevNo *int32, newName, note, actor string) (*kyp.Document, error) {
	var newID int64
	err := r.db.Transaction(ctx, func(tx *sql.Tx) error {
		// Shared lock: a concurrent save/release of the source waits, the copy sees a stable source.
		if err := lockHead(ctx, tx, srcKypID, true); err != nil {
			return err
		}
		no, err := copySourceRevNo(ctx, tx, srcKypID, srcRevNo)
		if err != nil {
			return err
		}
		src, err := readRevision(ctx, tx, srcKypID, no)
		if err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `INSERT INTO kyp_head (name, duplicated_from_kyp_id, duplicate_note, created_by)
			VALUES ($1, $2, $3, $4) RETURNING kyp_id`, newName, srcKypID, nullIfEmpty(note), actor).Scan(&newID); err != nil {
			return kypMapWriteErr(err)
		}
		return copyRevision(ctx, tx, src, newID, 0, actor)
	})
	if err != nil {
		return nil, fmt.Errorf("duplicate kyp: %w", kypMapWriteErr(err))
	}
	doc, _, err := r.Get(ctx, newID)
	return doc, err
}

// DeleteDraft deletes a DRAFT revision under the head lock. The head goes with it only
// when the DRAFT is the sole revision; a head with a RELEASED or SUPERSEDED revision is
// never deleted (K002 review: kyp_revision cascades from kyp_head).
func (r *KypDocumentRepository) DeleteDraft(ctx context.Context, kypID int64, revNo int32, actor string) (bool, error) {
	var headDeleted bool
	err := r.db.Transaction(ctx, func(tx *sql.Tx) error {
		if err := lockHead(ctx, tx, kypID, false); err != nil {
			return err
		}
		revisionID, status, err := lockRevision(ctx, tx, kypID, revNo)
		if err != nil {
			return err
		}
		if err := status.EnsureEditable(); err != nil {
			return err
		}
		var total int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM kyp_revision WHERE kyp_id = $1`, kypID).Scan(&total); err != nil {
			return fmt.Errorf("count kyp revisions: %w", err)
		}
		if total == 1 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM kyp_head WHERE kyp_id = $1`, kypID); err != nil {
				return fmt.Errorf("delete kyp head: %w", err)
			}
			headDeleted = true
			return nil
		}
		// Steps, materials, inputs, machines and params cascade from the revision.
		if _, err := tx.ExecContext(ctx, `DELETE FROM kyp_revision WHERE revision_id = $1 AND status = 'DRAFT'`, revisionID); err != nil {
			return fmt.Errorf("delete kyp draft: %w", err)
		}
		return touchHead(ctx, tx, kypID, actor, time.Now().UTC())
	})
	if err != nil {
		return false, fmt.Errorf("delete kyp draft: %w", err)
	}
	return headDeleted, nil
}

// copySourceRevNo picks the revision to copy: the given one, else the newest RELEASED,
// else the newest revision. ErrRevisionNotFound when there is none.
func copySourceRevNo(ctx context.Context, tx *sql.Tx, kypID int64, revNo *int32) (int32, error) {
	if revNo != nil {
		return *revNo, nil
	}
	var no int32
	err := tx.QueryRowContext(ctx, `SELECT rev_no FROM kyp_revision WHERE kyp_id = $1
		ORDER BY (status = 'RELEASED') DESC, rev_no DESC LIMIT 1`, kypID).Scan(&no)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, kyp.ErrRevisionNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("pick kyp source revision: %w", err)
	}
	return no, nil
}

// copyRevision inserts src as a new DRAFT revision revNo of kypID, with the whole content
// (header, materials with sources, steps with inputs/machines/params, packing, notes). The caller holds the head lock.
func copyRevision(ctx context.Context, tx *sql.Tx, src *kyp.Revision, kypID int64, revNo int32, actor string) error {
	c := src.Content()
	h, p := c.Header, c.Packing
	var revisionID int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO kyp_revision (kyp_id, rev_no, status, classification_code,
		development_date, product_description, product_desc_display, sr_no, customer_code, customer_name,
		notes, final_description, packing_weight_kg, packing_pos_x, packing_pos_y, created_by)
		VALUES ($1, $2, 'DRAFT', $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING revision_id`,
		kypID, revNo, nullIfEmpty(h.ClassificationCode), nullIfEmpty(h.DevelopmentDate), h.ProductDescription,
		nullIfEmpty(h.ProductDescDisplay), nullIfEmpty(h.SrNo), nullIfEmpty(h.CustomerCode), nullIfEmpty(h.CustomerName),
		c.Notes, p.FinalDescription, nullIfEmpty(p.PackingWeightKg), p.PositionX, p.PositionY, actor).Scan(&revisionID); err != nil {
		return kypMapWriteErr(err)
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
