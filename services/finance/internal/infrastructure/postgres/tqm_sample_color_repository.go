package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
)

// TqmSampleColorRepository implements tqmsamplemaster.ColorRepository. When tx is
// set (inside InTx) every call runs in that transaction.
type TqmSampleColorRepository struct {
	db *DB
	tx *sql.Tx
}

// NewTqmSampleColorRepository creates the repository.
func NewTqmSampleColorRepository(db *DB) *TqmSampleColorRepository {
	return &TqmSampleColorRepository{db: db}
}

var _ tqm.ColorRepository = (*TqmSampleColorRepository)(nil)

func (r *TqmSampleColorRepository) q() tqmQueryer {
	if r.tx != nil {
		return r.tx
	}
	return r.db
}

// InTx runs fn with a repository bound to one transaction; an error from fn rolls everything back.
func (r *TqmSampleColorRepository) InTx(ctx context.Context, fn func(tqm.ColorRepository) error) error {
	return r.inTx(ctx, func(tr *TqmSampleColorRepository) error { return fn(tr) })
}

// InSavepoint isolates one unit of work inside the surrounding tx, so a SQL error
// (which would otherwise abort the tx with SQLSTATE 25P02) only fails that unit.
func (r *TqmSampleColorRepository) InSavepoint(ctx context.Context, fn func() error) error {
	if r.tx == nil {
		return fn()
	}
	if _, err := r.tx.ExecContext(ctx, `SAVEPOINT tqm_row`); err != nil {
		return fmt.Errorf("savepoint: %w", err)
	}
	if err := fn(); err != nil {
		if _, rbErr := r.tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT tqm_row`); rbErr != nil {
			return errors.Join(err, fmt.Errorf("rollback to savepoint: %w", rbErr))
		}
		return err
	}
	if _, err := r.tx.ExecContext(ctx, `RELEASE SAVEPOINT tqm_row`); err != nil {
		return fmt.Errorf("release savepoint: %w", err)
	}
	return nil
}

func (r *TqmSampleColorRepository) inTx(ctx context.Context, fn func(*TqmSampleColorRepository) error) error {
	if r.tx != nil {
		return fn(r)
	}
	return r.db.Transaction(ctx, func(tx *sql.Tx) error {
		return fn(&TqmSampleColorRepository{db: r.db, tx: tx})
	})
}

const (
	tqmColorFrom = `tqm_sample_color c JOIN tqm_sample_base_color b ON b.base_color_id = c.base_color_id`
	tqmColorCols = `c.color_id, c.base_color_id, b.code, b.name, c.color_code, c.name, c.is_active,
		c.created_at, c.created_by, c.updated_at, c.updated_by`
)

func scanTqmColor(r rowScanner) (*tqm.Color, error) {
	var (
		c tqm.Color
		a tqmAudit
	)
	if err := r.Scan(&c.ID, &c.BaseColorID, &c.BaseColorCode, &c.BaseColorName, &c.ColorCode, &c.Name, &c.IsActive,
		&a.createdAt, &a.createdBy, &a.updatedAt, &a.updatedBy); err != nil {
		return nil, err
	}
	c.Audit = a.domain()
	return &c, nil
}

func (r *TqmSampleColorRepository) one(ctx context.Context, where string, arg any) (*tqm.Color, error) {
	c, err := scanTqmColor(r.q().QueryRowContext(ctx, `SELECT `+tqmColorCols+` FROM `+tqmColorFrom+` WHERE `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tqm.ErrColorNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get color: %w", err)
	}
	return c, nil
}

// GetByID returns a color by ID.
func (r *TqmSampleColorRepository) GetByID(ctx context.Context, id int64) (*tqm.Color, error) {
	return r.one(ctx, `c.color_id = $1`, id)
}

// GetByCode returns a color by exact code.
func (r *TqmSampleColorRepository) GetByCode(ctx context.Context, code string) (*tqm.Color, error) {
	return r.one(ctx, `c.color_code = $1`, code)
}

// CreateNext issues the next color code of an active base color. The atomic
// last_seq bump (not MAX()+1) makes concurrent callers get distinct codes.
func (r *TqmSampleColorRepository) CreateNext(ctx context.Context, baseColorID int64, name, actor string) (*tqm.Color, error) {
	var created *tqm.Color
	err := r.inTx(ctx, func(tr *TqmSampleColorRepository) error {
		c, err := tr.createNext(ctx, baseColorID, name, actor)
		created = c
		return err
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

func (r *TqmSampleColorRepository) createNext(ctx context.Context, baseColorID int64, name, actor string) (*tqm.Color, error) {
	q := r.q()
	var (
		baseCode string
		seq      int
	)
	err := q.QueryRowContext(ctx, `
		UPDATE tqm_sample_base_color SET last_seq = last_seq + 1
		WHERE base_color_id = $1 AND is_active AND last_seq < $2
		RETURNING code, last_seq`, baseColorID, tqm.MaxColorSeq).Scan(&baseCode, &seq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, r.classifyNoSeq(ctx, baseColorID)
	}
	if err != nil {
		return nil, fmt.Errorf("bump color sequence: %w", err)
	}
	code, err := tqm.FormatColorCode(baseCode, seq)
	if err != nil {
		return nil, err
	}
	var id int64
	if err := q.QueryRowContext(ctx, `
		INSERT INTO tqm_sample_color (base_color_id, color_code, name, created_by) VALUES ($1, $2, $3, $4)
		RETURNING color_id`, baseColorID, code, name, actor).Scan(&id); err != nil {
		if isUniqueViolation(err) {
			return nil, tqm.ErrAlreadyExists
		}
		return nil, fmt.Errorf("insert color: %w", err)
	}
	return r.GetByID(ctx, id)
}

// classifyNoSeq explains why the sequence bump matched no row.
func (r *TqmSampleColorRepository) classifyNoSeq(ctx context.Context, baseColorID int64) error {
	var active bool
	err := r.q().QueryRowContext(ctx, `SELECT is_active FROM tqm_sample_base_color WHERE base_color_id = $1`, baseColorID).Scan(&active)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return tqm.ErrBaseColorInactive
	case err != nil:
		return fmt.Errorf("check base color: %w", err)
	case !active:
		return tqm.ErrBaseColorInactive
	default:
		return tqm.ErrColorSeqExhausted
	}
}

var tqmColorSort = map[string]string{"color_code": "c.color_code", "name": "c.name", "base_color": "b.code", "created_at": "c.created_at"}

// List returns colors with filters and paging.
func (r *TqmSampleColorRepository) List(ctx context.Context, f tqm.ListFilter) ([]*tqm.Color, int64, error) {
	where, args := tqmWhere(f, "c.color_code", "c.name", "b.code")
	where = strings.ReplaceAll(where, "is_active =", "c.is_active =")
	if f.BaseColor > 0 {
		args = append(args, f.BaseColor)
		where += fmt.Sprintf(" AND c.base_color_id = $%d", len(args))
	}
	items := []*tqm.Color{}
	total, err := tqmList(ctx, r.q(), tqmColorCols, tqmColorFrom, where, args,
		tqmOrder(tqmColorSort, "c.color_code", "c.color_id", f), f, func(s rowScanner) error {
			c, err := scanTqmColor(s)
			if err == nil {
				items = append(items, c)
			}
			return err
		})
	return items, total, err
}

// Update persists name and active flag.
func (r *TqmSampleColorRepository) Update(ctx context.Context, c *tqm.Color) error {
	return tqmUpdate(ctx, r.q(), `UPDATE tqm_sample_color SET name=$2, is_active=$3, updated_at=$4, updated_by=$5 WHERE color_id=$1`,
		tqm.ErrColorNotFound, c.ID, c.Name, c.IsActive, c.UpdatedAt, c.UpdatedBy)
}

// UpsertLegacy stores a legacy color code verbatim and raises the base color's
// last_seq to the code's sequence when the code matches <base>\d{3}.
func (r *TqmSampleColorRepository) UpsertLegacy(ctx context.Context, baseColorID int64, code, name string, active bool) (tqm.UpsertOutcome, error) {
	var out tqm.UpsertOutcome
	err := r.inTx(ctx, func(tr *TqmSampleColorRepository) error {
		var err error
		out, err = tr.upsertLegacy(ctx, baseColorID, code, name, active)
		return err
	})
	return out, err
}

func (r *TqmSampleColorRepository) upsertLegacy(ctx context.Context, baseColorID int64, code, name string, active bool) (tqm.UpsertOutcome, error) {
	q := r.q()
	var baseCode string
	err := q.QueryRowContext(ctx, `SELECT code FROM tqm_sample_base_color WHERE base_color_id = $1 FOR UPDATE`, baseColorID).Scan(&baseCode)
	if errors.Is(err, sql.ErrNoRows) {
		return tqm.OutcomeSkipped, tqm.ErrBaseColorNotFound
	}
	if err != nil {
		return tqm.OutcomeSkipped, fmt.Errorf("lock base color: %w", err)
	}
	out, err := tqmOutcome(ctx, q, `
		INSERT INTO tqm_sample_color (base_color_id, color_code, name, is_active, created_by) VALUES ($1, $2, $3, $4, 'system')
		ON CONFLICT (color_code) DO UPDATE SET name = EXCLUDED.name, is_active = EXCLUDED.is_active,
			updated_at = NOW(), updated_by = 'system'
		WHERE (tqm_sample_color.name, tqm_sample_color.is_active) IS DISTINCT FROM (EXCLUDED.name, EXCLUDED.is_active)`+tqmUpsertReturn,
		baseColorID, code, name, active)
	if err != nil {
		return out, fmt.Errorf("upsert legacy color %q: %w", code, err)
	}
	if seq, ok := tqm.LegacySeq(baseCode, code); ok {
		if _, err := q.ExecContext(ctx, `UPDATE tqm_sample_base_color SET last_seq = GREATEST(last_seq, $2) WHERE base_color_id = $1`, baseColorID, seq); err != nil {
			return out, fmt.Errorf("bump last_seq: %w", err)
		}
	}
	return out, nil
}
