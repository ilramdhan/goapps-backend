package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/customer"
)

// CustomerRepository implements customer.Repository on mst_customer.
type CustomerRepository struct {
	db *DB
}

// NewCustomerRepository creates a new CustomerRepository.
func NewCustomerRepository(db *DB) *CustomerRepository { return &CustomerRepository{db: db} }

var _ customer.Repository = (*CustomerRepository)(nil)

const customerSelectColumns = `
	customer_id, customer_code, customer_name, customer_short_name, customer_tax_no,
	customer_parent_code, customer_is_active, customer_source,
	source_created_at, source_updated_at, synced_at,
	created_at, created_by, updated_at, updated_by`

// Create persists a hand-authored customer and assigns its ID.
func (r *CustomerRepository) Create(ctx context.Context, e *customer.Customer) error {
	var id int64
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO mst_customer (
			customer_code, customer_name, customer_short_name, customer_tax_no, customer_parent_code,
			customer_is_active, customer_source, created_at, created_by
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING customer_id`,
		e.Code(), e.Name(), e.ShortName(), e.TaxNo(), e.ParentCode(),
		e.IsActive(), e.Source(), e.CreatedAt(), e.CreatedBy(),
	).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return customer.ErrAlreadyExists
		}
		return fmt.Errorf("failed to create customer: %w", err)
	}
	e.SetID(id)
	return nil
}

// GetByID retrieves a customer by its ID.
func (r *CustomerRepository) GetByID(ctx context.Context, id int64) (*customer.Customer, error) {
	return r.scanOne(r.db.QueryRowContext(ctx,
		`SELECT `+customerSelectColumns+` FROM mst_customer WHERE customer_id = $1`, id))
}

// GetByCode retrieves a customer by its code, matched case-insensitively.
func (r *CustomerRepository) GetByCode(ctx context.Context, code string) (*customer.Customer, error) {
	return r.scanOne(r.db.QueryRowContext(ctx,
		`SELECT `+customerSelectColumns+` FROM mst_customer WHERE LOWER(customer_code) = LOWER($1)`,
		customer.NormalizeCode(code)))
}

// customerSortColumns maps API sort keys to columns; unknown keys fall back to the code.
var customerSortColumns = map[string]string{
	"code": "customer_code", "name": "customer_name", "short_name": "customer_short_name",
	"is_active": "customer_is_active", "source": "customer_source",
	"synced_at": "synced_at", "created_at": "created_at",
}

// List retrieves customers with filtering and pagination.
func (r *CustomerRepository) List(ctx context.Context, f customer.ListFilter) ([]*customer.Customer, int64, error) {
	f.Validate()
	where := ` FROM mst_customer WHERE 1=1`
	args := []interface{}{}
	if f.Search != "" {
		args = append(args, "%"+escapeLikePattern(f.Search)+"%")
		where += fmt.Sprintf(` AND (customer_code ILIKE $%[1]d ESCAPE '\' OR customer_name ILIKE $%[1]d ESCAPE '\' OR customer_short_name ILIKE $%[1]d ESCAPE '\')`,
			len(args))
	}
	if f.IsActive != nil {
		args = append(args, *f.IsActive)
		where += fmt.Sprintf(` AND customer_is_active = $%d`, len(args))
	}
	if f.SourceFilter != "" {
		args = append(args, strings.ToUpper(f.SourceFilter))
		where += fmt.Sprintf(` AND customer_source = $%d`, len(args))
	}

	var total int64
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*)`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count customers: %w", err)
	}

	orderCol := "customer_code"
	if mapped, ok := customerSortColumns[f.SortBy]; ok {
		orderCol = mapped
	}
	orderDir := sortASC
	if strings.EqualFold(f.SortOrder, "desc") {
		orderDir = sortDESC
	}
	query := `SELECT ` + customerSelectColumns + where +
		fmt.Sprintf(` ORDER BY %s %s, customer_id LIMIT $%d OFFSET $%d`, orderCol, orderDir, len(args)+1, len(args)+2)
	args = append(args, f.PageSize, f.Offset())

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query customers: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			_ = closeErr // close errors after a full read carry no actionable data
		}
	}()

	items := make([]*customer.Customer, 0)
	for rows.Next() {
		c, scanErr := scanCustomer(rows)
		if scanErr != nil {
			return nil, 0, fmt.Errorf("failed to scan customer row: %w", scanErr)
		}
		items = append(items, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("failed to iterate customer rows: %w", err)
	}
	return items, total, nil
}

// Update persists changes to an existing customer. The code is not mutable.
func (r *CustomerRepository) Update(ctx context.Context, e *customer.Customer) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE mst_customer
		SET customer_name = $2, customer_short_name = $3, customer_tax_no = $4,
			customer_parent_code = $5, customer_is_active = $6, updated_at = $7, updated_by = $8
		WHERE customer_id = $1`,
		e.ID(), e.Name(), e.ShortName(), e.TaxNo(), e.ParentCode(), e.IsActive(), e.UpdatedAt(), e.UpdatedBy())
	if err != nil {
		return fmt.Errorf("failed to update customer: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to check update result: %w", err)
	}
	if n == 0 {
		return customer.ErrNotFound
	}
	return nil
}

// UpsertSourced merges one Oracle-sourced customer, keyed on code. A MANUAL row is
// never overwritten, and an ORACLE row identical to the source is left untouched
// (OutcomeSkipped) so a repeat sync reports 0 inserted / 0 updated.
func (r *CustomerRepository) UpsertSourced(ctx context.Context, src customer.Sourced) (customer.UpsertOutcome, error) {
	code := customer.NormalizeCode(src.Code)
	if code == "" {
		return customer.OutcomeSkipped, nil
	}
	name := strings.TrimSpace(src.Name)
	if name == "" {
		name = code // customer_name is NOT NULL; an empty label helps nobody.
	}

	var (
		id     int64
		source string
	)
	err := r.db.QueryRowContext(ctx,
		`SELECT customer_id, customer_source FROM mst_customer WHERE LOWER(customer_code) = LOWER($1)`, code,
	).Scan(&id, &source)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return r.insertSourced(ctx, code, name, src)
	case err != nil:
		return customer.OutcomeSkipped, fmt.Errorf("lookup customer %q: %w", code, err)
	case source == customer.SourceManual:
		return customer.OutcomeSkipped, nil // the finance user's edit outranks Orion
	default:
		return r.updateSourced(ctx, id, name, src)
	}
}

func (r *CustomerRepository) insertSourced(ctx context.Context, code, name string, src customer.Sourced) (customer.UpsertOutcome, error) {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO mst_customer (
			customer_code, customer_name, customer_short_name, customer_tax_no, customer_parent_code,
			customer_is_active, customer_source, source_created_at, source_updated_at, synced_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW())`,
		code, name, src.ShortName, src.TaxNo, src.ParentCode, src.IsActive, customer.SourceOracle,
		src.SourceCreatedAt, src.SourceUpdatedAt)
	if err != nil {
		return customer.OutcomeSkipped, fmt.Errorf("insert customer %q: %w", code, err)
	}
	return customer.OutcomeInserted, nil
}

// updateSourced refreshes an ORACLE row only when a mirrored column differs.
func (r *CustomerRepository) updateSourced(ctx context.Context, id int64, name string, src customer.Sourced) (customer.UpsertOutcome, error) {
	res, err := r.db.ExecContext(ctx, `
		UPDATE mst_customer SET
			customer_name = $2, customer_short_name = $3, customer_tax_no = $4, customer_parent_code = $5,
			customer_is_active = $6, source_created_at = $7, source_updated_at = $8,
			synced_at = NOW(), updated_at = NOW(), updated_by = 'system'
		WHERE customer_id = $1 AND (
			customer_name, customer_short_name, customer_tax_no, customer_parent_code,
			customer_is_active, source_created_at, source_updated_at
		) IS DISTINCT FROM ($2::text, $3::text, $4::text, $5::text, $6::boolean, $7::timestamptz, $8::timestamptz)`,
		id, name, src.ShortName, src.TaxNo, src.ParentCode, src.IsActive, src.SourceCreatedAt, src.SourceUpdatedAt)
	if err != nil {
		return customer.OutcomeSkipped, fmt.Errorf("update customer id %d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return customer.OutcomeSkipped, fmt.Errorf("update customer id %d result: %w", id, err)
	}
	if n == 0 {
		return customer.OutcomeSkipped, nil
	}
	return customer.OutcomeUpdated, nil
}

func (r *CustomerRepository) scanOne(row *sql.Row) (*customer.Customer, error) {
	c, err := scanCustomer(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, customer.ErrNotFound
		}
		return nil, fmt.Errorf("failed to scan customer: %w", err)
	}
	return c, nil
}

// scanCustomer reads one mst_customer row (rowScanner covers *sql.Row and *sql.Rows).
func scanCustomer(row rowScanner) (*customer.Customer, error) {
	var (
		p                                                     customer.ReconstructParams
		shortName, taxNo, parentCode, updatedBy               sql.NullString
		sourceCreatedAt, sourceUpdatedAt, syncedAt, updatedAt sql.NullTime
		createdAt                                             time.Time
	)
	if err := row.Scan(&p.ID, &p.Code, &p.Name, &shortName, &taxNo, &parentCode, &p.IsActive, &p.Source,
		&sourceCreatedAt, &sourceUpdatedAt, &syncedAt, &createdAt, &p.CreatedBy, &updatedAt, &updatedBy); err != nil {
		return nil, err
	}
	p.ShortName, p.TaxNo, p.ParentCode = nullStringPtr(shortName), nullStringPtr(taxNo), nullStringPtr(parentCode)
	p.SourceCreatedAt, p.SourceUpdatedAt, p.SyncedAt = nullTimePtr(sourceCreatedAt), nullTimePtr(sourceUpdatedAt), nullTimePtr(syncedAt)
	p.CreatedAt, p.UpdatedAt, p.UpdatedBy = createdAt, nullTimePtr(updatedAt), nullStringPtr(updatedBy)
	return customer.Reconstruct(p), nil
}
