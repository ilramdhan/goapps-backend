package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
)

// tqmQueryer is satisfied by both *sql.DB and *sql.Tx, so repositories can run inside a caller's tx.
type tqmQueryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const (
	tqmAuditCols = `created_at, created_by, updated_at, updated_by`
	// tqmUpsertTail turns an ON CONFLICT upsert into a 3-way outcome: no row = unchanged,
	// xmax = 0 = inserted, otherwise updated.
	tqmUpsertReturn = ` RETURNING (xmax = 0)`
)

// tqmAudit scans the four audit columns.
type tqmAudit struct {
	createdAt time.Time
	createdBy string
	updatedAt sql.NullTime
	updatedBy sql.NullString
}

func (a tqmAudit) domain() tqm.Audit {
	return tqm.Audit{CreatedAt: a.createdAt, CreatedBy: a.createdBy, UpdatedAt: nullTimePtr(a.updatedAt), UpdatedBy: nullStringPtr(a.updatedBy)}
}

// tqmOutcome runs an upsert statement that ends in tqmUpsertReturn.
func tqmOutcome(ctx context.Context, q tqmQueryer, query string, args ...any) (tqm.UpsertOutcome, error) {
	var inserted bool
	err := q.QueryRowContext(ctx, query, args...).Scan(&inserted)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return tqm.OutcomeSkipped, nil
	case err != nil:
		return tqm.OutcomeSkipped, err
	case inserted:
		return tqm.OutcomeInserted, nil
	default:
		return tqm.OutcomeUpdated, nil
	}
}

// tqmWhere builds " WHERE 1=1 ..." with search over the given columns and the active filter.
func tqmWhere(f tqm.ListFilter, searchCols ...string) (string, []any) {
	where, args := " WHERE 1=1", []any{}
	if f.Search != "" && len(searchCols) > 0 {
		args = append(args, "%"+escapeLikePattern(f.Search)+"%")
		parts := make([]string, len(searchCols))
		for i, c := range searchCols {
			parts[i] = fmt.Sprintf(`%s ILIKE $%d ESCAPE '\'`, c, len(args))
		}
		where += " AND (" + strings.Join(parts, " OR ") + ")"
	}
	if f.IsActive != nil {
		args = append(args, *f.IsActive)
		where += fmt.Sprintf(" AND is_active = $%d", len(args))
	}
	return where, args
}

// tqmOrder maps an API sort key to a column (unknown keys fall back to def) and appends the tie-breaker.
func tqmOrder(cols map[string]string, def, tie string, f tqm.ListFilter) string {
	col := def
	if mapped, ok := cols[f.SortBy]; ok {
		col = mapped
	}
	dir := sortASC
	if strings.EqualFold(f.SortOrder, "desc") {
		dir = sortDESC
	}
	return col + " " + dir + ", " + tie
}

// tqmList runs a counted, paged list. PageSize 0 means unpaged (export).
func tqmList(ctx context.Context, q tqmQueryer, cols, from, where string, args []any, order string, f tqm.ListFilter, scan func(rowScanner) error) (int64, error) {
	var total int64
	if f.PageSize > 0 {
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+from+where, args...).Scan(&total); err != nil {
			return 0, fmt.Errorf("count: %w", err)
		}
	}
	query := `SELECT ` + cols + ` FROM ` + from + where + ` ORDER BY ` + order
	if f.PageSize > 0 {
		query += fmt.Sprintf(` LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
		args = append(args, f.PageSize, f.Offset())
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("query: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			_ = closeErr // close errors after a full read carry no actionable data
		}
	}()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return 0, fmt.Errorf("scan: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate: %w", err)
	}
	return total, nil
}

// tqmUpdate runs an UPDATE ... WHERE <id> and maps zero rows to notFound.
func tqmUpdate(ctx context.Context, q tqmQueryer, query string, notFound error, args ...any) error {
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("update result: %w", err)
	}
	if n == 0 {
		return notFound
	}
	return nil
}

// ---------------------------------------------------------------- lookups

// TqmSampleLookupRepository implements tqmsamplemaster.LookupRepository.
type TqmSampleLookupRepository struct{ db *DB }

// NewTqmSampleLookupRepository creates the repository.
func NewTqmSampleLookupRepository(db *DB) *TqmSampleLookupRepository {
	return &TqmSampleLookupRepository{db: db}
}

var _ tqm.LookupRepository = (*TqmSampleLookupRepository)(nil)

const tqmLookupCols = `lookup_id, category, code, name, sort_order, COALESCE(decimal_places, 0), is_active, ` + tqmAuditCols

func scanTqmLookup(r rowScanner) (*tqm.Lookup, error) {
	var (
		l tqm.Lookup
		a tqmAudit
	)
	if err := r.Scan(&l.ID, &l.Category, &l.Code, &l.Name, &l.SortOrder, &l.DecimalPlaces, &l.IsActive,
		&a.createdAt, &a.createdBy, &a.updatedAt, &a.updatedBy); err != nil {
		return nil, err
	}
	l.Audit = a.domain()
	return &l, nil
}

func (r *TqmSampleLookupRepository) one(ctx context.Context, where string, args ...any) (*tqm.Lookup, error) {
	l, err := scanTqmLookup(r.db.QueryRowContext(ctx, `SELECT `+tqmLookupCols+` FROM tqm_sample_lookup WHERE `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tqm.ErrLookupNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get lookup: %w", err)
	}
	return l, nil
}

// Create inserts a lookup and assigns its ID.
func (r *TqmSampleLookupRepository) Create(ctx context.Context, l *tqm.Lookup) error {
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO tqm_sample_lookup (category, code, name, sort_order, is_active, created_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING lookup_id`,
		string(l.Category), l.Code, l.Name, l.SortOrder, l.IsActive, l.CreatedAt, l.CreatedBy).Scan(&l.ID)
	if isUniqueViolation(err) {
		return tqm.ErrAlreadyExists
	}
	if err != nil {
		return fmt.Errorf("create lookup: %w", err)
	}
	return nil
}

// GetByID returns a lookup by ID.
func (r *TqmSampleLookupRepository) GetByID(ctx context.Context, id int64) (*tqm.Lookup, error) {
	return r.one(ctx, `lookup_id = $1`, id)
}

// GetByCode returns a lookup regardless of its active flag.
func (r *TqmSampleLookupRepository) GetByCode(ctx context.Context, c tqm.Category, code string) (*tqm.Lookup, error) {
	return r.one(ctx, `category = $1 AND code = $2`, string(c), code)
}

// GetActive returns an active lookup, or ErrLookupNotFound when missing or inactive.
func (r *TqmSampleLookupRepository) GetActive(ctx context.Context, c tqm.Category, code string) (*tqm.Lookup, error) {
	return r.one(ctx, `category = $1 AND code = $2 AND is_active`, string(c), code)
}

var tqmLookupSort = map[string]string{"category": "category", "code": "code", "name": "name", "sort_order": "sort_order", "created_at": "created_at"}

// List returns lookups with filters and paging.
func (r *TqmSampleLookupRepository) List(ctx context.Context, f tqm.ListFilter) ([]*tqm.Lookup, int64, error) {
	where, args := tqmWhere(f, "code", "name")
	if f.Category != "" {
		args = append(args, f.Category)
		where += fmt.Sprintf(" AND category = $%d", len(args))
	}
	items := []*tqm.Lookup{}
	total, err := tqmList(ctx, r.db, tqmLookupCols, "tqm_sample_lookup", where, args,
		tqmOrder(tqmLookupSort, "category", "sort_order, code", f), f, func(s rowScanner) error {
			l, err := scanTqmLookup(s)
			if err == nil {
				items = append(items, l)
			}
			return err
		})
	return items, total, err
}

// Update persists name, sort order and active flag.
func (r *TqmSampleLookupRepository) Update(ctx context.Context, l *tqm.Lookup) error {
	return tqmUpdate(ctx, r.db, `UPDATE tqm_sample_lookup SET name=$2, sort_order=$3, is_active=$4, updated_at=$5, updated_by=$6 WHERE lookup_id=$1`,
		tqm.ErrLookupNotFound, l.ID, l.Name, l.SortOrder, l.IsActive, l.UpdatedAt, l.UpdatedBy)
}

// UpsertByCode merges one lookup keyed on (category, code); decimal_places is stored for CURRENCY only.
func (r *TqmSampleLookupRepository) UpsertByCode(ctx context.Context, l tqm.Lookup) (tqm.UpsertOutcome, error) {
	var dp *int32
	if l.Category == tqm.CategoryCurrency {
		dp = &l.DecimalPlaces
	}
	actor := l.CreatedBy
	if actor == "" {
		actor = attrBackfillDefaultActor
	}
	out, err := tqmOutcome(ctx, r.db, `
		INSERT INTO tqm_sample_lookup (category, code, name, sort_order, decimal_places, is_active, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (category, code) DO UPDATE SET
			name = EXCLUDED.name, sort_order = EXCLUDED.sort_order, decimal_places = EXCLUDED.decimal_places,
			is_active = EXCLUDED.is_active, updated_at = NOW(), updated_by = EXCLUDED.created_by
		WHERE (tqm_sample_lookup.name, tqm_sample_lookup.sort_order, tqm_sample_lookup.decimal_places, tqm_sample_lookup.is_active)
			IS DISTINCT FROM (EXCLUDED.name, EXCLUDED.sort_order, EXCLUDED.decimal_places, EXCLUDED.is_active)`+tqmUpsertReturn,
		string(l.Category), l.Code, l.Name, l.SortOrder, dp, l.IsActive, actor)
	if err != nil {
		return out, fmt.Errorf("upsert lookup %s/%s: %w", l.Category, l.Code, err)
	}
	return out, nil
}

// ------------------------------------------------------------ base colors

// TqmSampleBaseColorRepository implements tqmsamplemaster.BaseColorRepository.
type TqmSampleBaseColorRepository struct{ db *DB }

// NewTqmSampleBaseColorRepository creates the repository.
func NewTqmSampleBaseColorRepository(db *DB) *TqmSampleBaseColorRepository {
	return &TqmSampleBaseColorRepository{db: db}
}

var _ tqm.BaseColorRepository = (*TqmSampleBaseColorRepository)(nil)

const tqmBaseCols = `base_color_id, code, name, last_seq, is_active, ` + tqmAuditCols

func scanTqmBase(r rowScanner) (*tqm.BaseColor, error) {
	var (
		b tqm.BaseColor
		a tqmAudit
	)
	if err := r.Scan(&b.ID, &b.Code, &b.Name, &b.LastSeq, &b.IsActive, &a.createdAt, &a.createdBy, &a.updatedAt, &a.updatedBy); err != nil {
		return nil, err
	}
	b.Audit = a.domain()
	return &b, nil
}

func (r *TqmSampleBaseColorRepository) one(ctx context.Context, where string, arg any) (*tqm.BaseColor, error) {
	b, err := scanTqmBase(r.db.QueryRowContext(ctx, `SELECT `+tqmBaseCols+` FROM tqm_sample_base_color WHERE `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tqm.ErrBaseColorNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get base color: %w", err)
	}
	return b, nil
}

// Create inserts a base color and assigns its ID.
func (r *TqmSampleBaseColorRepository) Create(ctx context.Context, b *tqm.BaseColor) error {
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO tqm_sample_base_color (code, name, is_active, created_at, created_by)
		VALUES ($1, $2, $3, $4, $5) RETURNING base_color_id`,
		b.Code, b.Name, b.IsActive, b.CreatedAt, b.CreatedBy).Scan(&b.ID)
	if isUniqueViolation(err) {
		return tqm.ErrAlreadyExists
	}
	if err != nil {
		return fmt.Errorf("create base color: %w", err)
	}
	return nil
}

// GetByID returns a base color by ID.
func (r *TqmSampleBaseColorRepository) GetByID(ctx context.Context, id int64) (*tqm.BaseColor, error) {
	return r.one(ctx, `base_color_id = $1`, id)
}

// GetByCode returns a base color by exact code.
func (r *TqmSampleBaseColorRepository) GetByCode(ctx context.Context, code string) (*tqm.BaseColor, error) {
	return r.one(ctx, `code = $1`, code)
}

var tqmBaseSort = map[string]string{"code": "code", "name": "name", "created_at": "created_at"}

// List returns base colors with filters and paging.
func (r *TqmSampleBaseColorRepository) List(ctx context.Context, f tqm.ListFilter) ([]*tqm.BaseColor, int64, error) {
	where, args := tqmWhere(f, "code", "name")
	items := []*tqm.BaseColor{}
	total, err := tqmList(ctx, r.db, tqmBaseCols, "tqm_sample_base_color", where, args,
		tqmOrder(tqmBaseSort, "code", "base_color_id", f), f, func(s rowScanner) error {
			b, err := scanTqmBase(s)
			if err == nil {
				items = append(items, b)
			}
			return err
		})
	return items, total, err
}

// Update persists name and active flag.
func (r *TqmSampleBaseColorRepository) Update(ctx context.Context, b *tqm.BaseColor) error {
	return tqmUpdate(ctx, r.db, `UPDATE tqm_sample_base_color SET name=$2, is_active=$3, updated_at=$4, updated_by=$5 WHERE base_color_id=$1`,
		tqm.ErrBaseColorNotFound, b.ID, b.Name, b.IsActive, b.UpdatedAt, b.UpdatedBy)
}

// UpsertByCode merges one base color keyed on code; last_seq is never touched.
func (r *TqmSampleBaseColorRepository) UpsertByCode(ctx context.Context, b tqm.BaseColor) (tqm.UpsertOutcome, error) {
	actor := b.CreatedBy
	if actor == "" {
		actor = attrBackfillDefaultActor
	}
	out, err := tqmOutcome(ctx, r.db, `
		INSERT INTO tqm_sample_base_color (code, name, is_active, created_by) VALUES ($1, $2, $3, $4)
		ON CONFLICT (code) DO UPDATE SET name = EXCLUDED.name, is_active = EXCLUDED.is_active,
			updated_at = NOW(), updated_by = EXCLUDED.created_by
		WHERE (tqm_sample_base_color.name, tqm_sample_base_color.is_active) IS DISTINCT FROM (EXCLUDED.name, EXCLUDED.is_active)`+tqmUpsertReturn,
		b.Code, b.Name, b.IsActive, actor)
	if err != nil {
		return out, fmt.Errorf("upsert base color %q: %w", b.Code, err)
	}
	return out, nil
}

// --------------------------------------------------------------- suppliers

// TqmSampleSupplierRepository implements tqmsamplemaster.SupplierRepository.
type TqmSampleSupplierRepository struct{ db *DB }

// NewTqmSampleSupplierRepository creates the repository.
func NewTqmSampleSupplierRepository(db *DB) *TqmSampleSupplierRepository {
	return &TqmSampleSupplierRepository{db: db}
}

var _ tqm.SupplierRepository = (*TqmSampleSupplierRepository)(nil)

const tqmSupplierCols = `supplier_id, code, name, is_internal, is_active, ` + tqmAuditCols

func scanTqmSupplier(r rowScanner) (*tqm.Supplier, error) {
	var (
		s tqm.Supplier
		a tqmAudit
	)
	if err := r.Scan(&s.ID, &s.Code, &s.Name, &s.IsInternal, &s.IsActive, &a.createdAt, &a.createdBy, &a.updatedAt, &a.updatedBy); err != nil {
		return nil, err
	}
	s.Audit = a.domain()
	return &s, nil
}

func (r *TqmSampleSupplierRepository) one(ctx context.Context, where string, arg any) (*tqm.Supplier, error) {
	s, err := scanTqmSupplier(r.db.QueryRowContext(ctx, `SELECT `+tqmSupplierCols+` FROM tqm_sample_supplier WHERE `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tqm.ErrSupplierNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get supplier: %w", err)
	}
	return s, nil
}

// Create inserts a supplier and assigns its ID.
func (r *TqmSampleSupplierRepository) Create(ctx context.Context, s *tqm.Supplier) error {
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO tqm_sample_supplier (code, name, is_internal, is_active, created_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING supplier_id`,
		s.Code, s.Name, s.IsInternal, s.IsActive, s.CreatedAt, s.CreatedBy).Scan(&s.ID)
	if isUniqueViolation(err) {
		return tqm.ErrAlreadyExists
	}
	if err != nil {
		return fmt.Errorf("create supplier: %w", err)
	}
	return nil
}

// GetByID returns a supplier by ID.
func (r *TqmSampleSupplierRepository) GetByID(ctx context.Context, id int64) (*tqm.Supplier, error) {
	return r.one(ctx, `supplier_id = $1`, id)
}

// GetByCode returns a supplier by exact code.
func (r *TqmSampleSupplierRepository) GetByCode(ctx context.Context, code string) (*tqm.Supplier, error) {
	return r.one(ctx, `code = $1`, code)
}

var tqmSupplierSort = map[string]string{"code": "code", "name": "name", "is_internal": "is_internal", "created_at": "created_at"}

// List returns suppliers with filters and paging.
func (r *TqmSampleSupplierRepository) List(ctx context.Context, f tqm.ListFilter) ([]*tqm.Supplier, int64, error) {
	where, args := tqmWhere(f, "code", "name")
	items := []*tqm.Supplier{}
	total, err := tqmList(ctx, r.db, tqmSupplierCols, "tqm_sample_supplier", where, args,
		tqmOrder(tqmSupplierSort, "code", "supplier_id", f), f, func(s rowScanner) error {
			v, err := scanTqmSupplier(s)
			if err == nil {
				items = append(items, v)
			}
			return err
		})
	return items, total, err
}

// Update persists name, internal and active flags.
func (r *TqmSampleSupplierRepository) Update(ctx context.Context, s *tqm.Supplier) error {
	return tqmUpdate(ctx, r.db, `UPDATE tqm_sample_supplier SET name=$2, is_internal=$3, is_active=$4, updated_at=$5, updated_by=$6 WHERE supplier_id=$1`,
		tqm.ErrSupplierNotFound, s.ID, s.Name, s.IsInternal, s.IsActive, s.UpdatedAt, s.UpdatedBy)
}

// UpsertByCode merges one supplier keyed on code.
func (r *TqmSampleSupplierRepository) UpsertByCode(ctx context.Context, s tqm.Supplier) (tqm.UpsertOutcome, error) {
	actor := s.CreatedBy
	if actor == "" {
		actor = attrBackfillDefaultActor
	}
	out, err := tqmOutcome(ctx, r.db, `
		INSERT INTO tqm_sample_supplier (code, name, is_internal, is_active, created_by) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (code) DO UPDATE SET name = EXCLUDED.name, is_internal = EXCLUDED.is_internal,
			is_active = EXCLUDED.is_active, updated_at = NOW(), updated_by = EXCLUDED.created_by
		WHERE (tqm_sample_supplier.name, tqm_sample_supplier.is_internal, tqm_sample_supplier.is_active)
			IS DISTINCT FROM (EXCLUDED.name, EXCLUDED.is_internal, EXCLUDED.is_active)`+tqmUpsertReturn,
		s.Code, s.Name, s.IsInternal, s.IsActive, actor)
	if err != nil {
		return out, fmt.Errorf("upsert supplier %q: %w", s.Code, err)
	}
	return out, nil
}
