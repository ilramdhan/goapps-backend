package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

const kypAuditCols = `created_at, created_by, updated_at, updated_by`

// kypAudit scans the four audit columns.
type kypAudit struct {
	createdAt time.Time
	createdBy string
	updatedAt sql.NullTime
	updatedBy sql.NullString
}

func (a kypAudit) domain() kyp.Audit {
	return kyp.Audit{CreatedAt: a.createdAt, CreatedBy: a.createdBy, UpdatedAt: nullTimePtr(a.updatedAt), UpdatedBy: nullStringPtr(a.updatedBy)}
}

// kypSortCols maps the API sort keys to columns (shared by the three master tables).
var kypSortCols = map[string]string{"code": "code", "name": "name", "sort_order": "sort_order", "created_at": "created_at"}

// kypWhere builds the WHERE clause: search over code/name and the active filter.
func kypWhere(f kyp.ListFilter) (string, []any) {
	where, args := " WHERE 1=1", []any{}
	if f.Search != "" {
		args = append(args, "%"+escapeLikePattern(f.Search)+"%")
		where += fmt.Sprintf(` AND (code ILIKE $%[1]d ESCAPE '\' OR name ILIKE $%[1]d ESCAPE '\')`, len(args))
	}
	if f.IsActive != nil {
		args = append(args, *f.IsActive)
		where += fmt.Sprintf(" AND is_active = $%d", len(args))
	}
	return where, args
}

func kypOrder(f kyp.ListFilter) string {
	col := "sort_order"
	if mapped, ok := kypSortCols[f.SortBy]; ok {
		col = mapped
	}
	dir := sortASC
	if strings.EqualFold(f.SortOrder, "desc") {
		dir = sortDESC
	}
	return col + " " + dir + ", code ASC"
}

// kypList runs a counted, paged list over one master table.
func kypList(ctx context.Context, q interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, cols, table string, f kyp.ListFilter, scan func(rowScanner) error) (int64, error) {
	where, args := kypWhere(f)
	var total int64
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+where, args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count: %w", err)
	}
	args = append(args, f.PageSize, f.Offset())
	rows, err := q.QueryContext(ctx, fmt.Sprintf(`SELECT %s FROM %s%s ORDER BY %s LIMIT $%d OFFSET $%d`,
		cols, table, where, kypOrder(f), len(args)-1, len(args)), args...)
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

// kypExec runs an UPDATE and maps zero affected rows to notFound.
func kypExec(ctx context.Context, q interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}, query string, notFound error, args ...any) error {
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

// ------------------------------------------------------------ process types

// KypProcessTypeRepository implements kyp.ProcessTypeRepository.
type KypProcessTypeRepository struct{ db *DB }

// NewKypProcessTypeRepository creates the repository.
func NewKypProcessTypeRepository(db *DB) *KypProcessTypeRepository {
	return &KypProcessTypeRepository{db: db}
}

var _ kyp.ProcessTypeRepository = (*KypProcessTypeRepository)(nil)

const kypProcessTypeCols = `process_type_id, code, name, sort_order, is_active, ` + kypAuditCols

func scanKypProcessType(r rowScanner) (*kyp.ProcessType, error) {
	var (
		p kyp.ProcessType
		a kypAudit
	)
	if err := r.Scan(&p.ID, &p.Code, &p.Name, &p.SortOrder, &p.IsActive,
		&a.createdAt, &a.createdBy, &a.updatedAt, &a.updatedBy); err != nil {
		return nil, err
	}
	p.Audit = a.domain()
	p.Params = []kyp.ParamTemplate{}
	return &p, nil
}

// loadParams fills Params (ordered) for the given types in one query.
func (r *KypProcessTypeRepository) loadParams(ctx context.Context, items []*kyp.ProcessType) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, len(items))
	byID := make(map[int64]*kyp.ProcessType, len(items))
	for i, p := range items {
		ids[i], byID[p.ID] = p.ID, p
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT process_type_id, label, unit, sort_order FROM kyp_process_type_param
		WHERE process_type_id = ANY($1) ORDER BY process_type_id, sort_order, param_id`, pq.Array(ids))
	if err != nil {
		return fmt.Errorf("query params: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			_ = closeErr // close errors after a full read carry no actionable data
		}
	}()
	for rows.Next() {
		var (
			id int64
			t  kyp.ParamTemplate
		)
		if err := rows.Scan(&id, &t.Label, &t.Unit, &t.SortOrder); err != nil {
			return fmt.Errorf("scan param: %w", err)
		}
		byID[id].Params = append(byID[id].Params, t)
	}
	return rows.Err()
}

// execer is satisfied by *sql.DB and *sql.Tx.
type kypExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func insertKypParams(ctx context.Context, q kypExecer, id int64, params []kyp.ParamTemplate) error {
	for _, t := range params {
		if _, err := q.ExecContext(ctx,
			`INSERT INTO kyp_process_type_param (process_type_id, label, unit, sort_order) VALUES ($1, $2, $3, $4)`,
			id, t.Label, t.Unit, t.SortOrder); err != nil {
			return fmt.Errorf("insert param: %w", err)
		}
	}
	return nil
}

// Create inserts the type and its template in one transaction.
func (r *KypProcessTypeRepository) Create(ctx context.Context, p *kyp.ProcessType) error {
	err := r.db.Transaction(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO kyp_process_type (code, name, sort_order, is_active, created_at, created_by)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING process_type_id`,
			p.Code, p.Name, p.SortOrder, p.IsActive, p.CreatedAt, p.CreatedBy).Scan(&p.ID); err != nil {
			return err
		}
		return insertKypParams(ctx, tx, p.ID, p.Params)
	})
	if isUniqueViolation(err) {
		return kyp.ErrAlreadyExists
	}
	if err != nil {
		return fmt.Errorf("create kyp process type: %w", err)
	}
	return nil
}

// GetByID returns one process type with its template.
func (r *KypProcessTypeRepository) GetByID(ctx context.Context, id int64) (*kyp.ProcessType, error) {
	p, err := scanKypProcessType(r.db.QueryRowContext(ctx, `SELECT `+kypProcessTypeCols+` FROM kyp_process_type WHERE process_type_id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, kyp.ErrProcessTypeNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get kyp process type: %w", err)
	}
	if err := r.loadParams(ctx, []*kyp.ProcessType{p}); err != nil {
		return nil, err
	}
	return p, nil
}

// List returns process types with filters and paging.
func (r *KypProcessTypeRepository) List(ctx context.Context, f kyp.ListFilter) ([]*kyp.ProcessType, int64, error) {
	items := []*kyp.ProcessType{}
	total, err := kypList(ctx, r.db, kypProcessTypeCols, "kyp_process_type", f, func(s rowScanner) error {
		p, err := scanKypProcessType(s)
		if err == nil {
			items = append(items, p)
		}
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	if err := r.loadParams(ctx, items); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// Update persists name, sort order, active flag and (when replaceParams) the whole template in one tx.
func (r *KypProcessTypeRepository) Update(ctx context.Context, p *kyp.ProcessType, replaceParams bool) error {
	return r.db.Transaction(ctx, func(tx *sql.Tx) error {
		if err := kypExec(ctx, tx, `UPDATE kyp_process_type SET name=$2, sort_order=$3, is_active=$4, updated_at=$5, updated_by=$6 WHERE process_type_id=$1`,
			kyp.ErrProcessTypeNotFound, p.ID, p.Name, p.SortOrder, p.IsActive, p.UpdatedAt, p.UpdatedBy); err != nil {
			return err
		}
		if !replaceParams {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM kyp_process_type_param WHERE process_type_id = $1`, p.ID); err != nil {
			return fmt.Errorf("clear params: %w", err)
		}
		return insertKypParams(ctx, tx, p.ID, p.Params)
	})
}

// ----------------------------------------------------------- classifications

// KypClassificationRepository implements kyp.ClassificationRepository.
type KypClassificationRepository struct{ db *DB }

// NewKypClassificationRepository creates the repository.
func NewKypClassificationRepository(db *DB) *KypClassificationRepository {
	return &KypClassificationRepository{db: db}
}

var _ kyp.ClassificationRepository = (*KypClassificationRepository)(nil)

const kypClassificationCols = `classification_id, code, name, sort_order, is_active, ` + kypAuditCols

func scanKypClassification(r rowScanner) (*kyp.Classification, error) {
	var (
		c kyp.Classification
		a kypAudit
	)
	if err := r.Scan(&c.ID, &c.Code, &c.Name, &c.SortOrder, &c.IsActive,
		&a.createdAt, &a.createdBy, &a.updatedAt, &a.updatedBy); err != nil {
		return nil, err
	}
	c.Audit = a.domain()
	return &c, nil
}

// Create inserts a classification and assigns its ID.
func (r *KypClassificationRepository) Create(ctx context.Context, c *kyp.Classification) error {
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO kyp_classification (code, name, sort_order, is_active, created_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING classification_id`,
		c.Code, c.Name, c.SortOrder, c.IsActive, c.CreatedAt, c.CreatedBy).Scan(&c.ID)
	if isUniqueViolation(err) {
		return kyp.ErrAlreadyExists
	}
	if err != nil {
		return fmt.Errorf("create kyp classification: %w", err)
	}
	return nil
}

// GetByID returns one classification.
func (r *KypClassificationRepository) GetByID(ctx context.Context, id int64) (*kyp.Classification, error) {
	c, err := scanKypClassification(r.db.QueryRowContext(ctx, `SELECT `+kypClassificationCols+` FROM kyp_classification WHERE classification_id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, kyp.ErrClassificationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get kyp classification: %w", err)
	}
	return c, nil
}

// List returns classifications with filters and paging.
func (r *KypClassificationRepository) List(ctx context.Context, f kyp.ListFilter) ([]*kyp.Classification, int64, error) {
	items := []*kyp.Classification{}
	total, err := kypList(ctx, r.db, kypClassificationCols, "kyp_classification", f, func(s rowScanner) error {
		c, err := scanKypClassification(s)
		if err == nil {
			items = append(items, c)
		}
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// Update persists name, sort order and active flag.
func (r *KypClassificationRepository) Update(ctx context.Context, c *kyp.Classification) error {
	return kypExec(ctx, r.db, `UPDATE kyp_classification SET name=$2, sort_order=$3, is_active=$4, updated_at=$5, updated_by=$6 WHERE classification_id=$1`,
		kyp.ErrClassificationNotFound, c.ID, c.Name, c.SortOrder, c.IsActive, c.UpdatedAt, c.UpdatedBy)
}

// ------------------------------------------------------------ material types

// KypMaterialTypeRepository implements kyp.MaterialTypeRepository.
type KypMaterialTypeRepository struct{ db *DB }

// NewKypMaterialTypeRepository creates the repository.
func NewKypMaterialTypeRepository(db *DB) *KypMaterialTypeRepository {
	return &KypMaterialTypeRepository{db: db}
}

var _ kyp.MaterialTypeRepository = (*KypMaterialTypeRepository)(nil)

const kypMaterialTypeCols = `material_type_id, code, name, sort_order, is_active, relevant_fields, ` + kypAuditCols

func scanKypMaterialType(r rowScanner) (*kyp.MaterialType, error) {
	var (
		m      kyp.MaterialType
		a      kypAudit
		fields []string
	)
	if err := r.Scan(&m.ID, &m.Code, &m.Name, &m.SortOrder, &m.IsActive, pq.Array(&fields),
		&a.createdAt, &a.createdBy, &a.updatedAt, &a.updatedBy); err != nil {
		return nil, err
	}
	m.Audit = a.domain()
	if fields == nil {
		fields = []string{}
	}
	m.RelevantFields = fields
	return &m, nil
}

// Create inserts a material type and assigns its ID.
func (r *KypMaterialTypeRepository) Create(ctx context.Context, m *kyp.MaterialType) error {
	fields := m.RelevantFields
	if fields == nil {
		fields = []string{}
	}
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO kyp_material_type (code, name, sort_order, is_active, relevant_fields, created_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING material_type_id`,
		m.Code, m.Name, m.SortOrder, m.IsActive, pq.Array(fields), m.CreatedAt, m.CreatedBy).Scan(&m.ID)
	if isUniqueViolation(err) {
		return kyp.ErrAlreadyExists
	}
	if err != nil {
		return fmt.Errorf("create kyp material type: %w", err)
	}
	return nil
}

// GetByID returns one material type.
func (r *KypMaterialTypeRepository) GetByID(ctx context.Context, id int64) (*kyp.MaterialType, error) {
	m, err := scanKypMaterialType(r.db.QueryRowContext(ctx, `SELECT `+kypMaterialTypeCols+` FROM kyp_material_type WHERE material_type_id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, kyp.ErrMaterialTypeNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get kyp material type: %w", err)
	}
	return m, nil
}

// List returns material types with filters and paging.
func (r *KypMaterialTypeRepository) List(ctx context.Context, f kyp.ListFilter) ([]*kyp.MaterialType, int64, error) {
	items := []*kyp.MaterialType{}
	total, err := kypList(ctx, r.db, kypMaterialTypeCols, "kyp_material_type", f, func(s rowScanner) error {
		m, err := scanKypMaterialType(s)
		if err == nil {
			items = append(items, m)
		}
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// Update persists name, sort order, active flag and relevant fields.
func (r *KypMaterialTypeRepository) Update(ctx context.Context, m *kyp.MaterialType) error {
	fields := m.RelevantFields
	if fields == nil {
		fields = []string{}
	}
	return kypExec(ctx, r.db, `UPDATE kyp_material_type SET name=$2, sort_order=$3, is_active=$4, relevant_fields=$5, updated_at=$6, updated_by=$7 WHERE material_type_id=$1`,
		kyp.ErrMaterialTypeNotFound, m.ID, m.Name, m.SortOrder, m.IsActive, pq.Array(fields), m.UpdatedAt, m.UpdatedBy)
}
