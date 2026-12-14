package oracle

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/customer"
)

// CustomerRepository fetches customer rows from Oracle MGTDAT.OM_CUSTOMER.
// SELECT-only: Q004 never writes to Oracle. Ported from ppc customer_source.go.
type CustomerRepository struct {
	client *Client
}

// NewCustomerRepository creates a new repository instance.
func NewCustomerRepository(client *Client) *CustomerRepository {
	return &CustomerRepository{client: client}
}

var _ customer.Source = (*CustomerRepository)(nil)

// customerQuery is schema-qualified: the ETL user's default schema is not guaranteed to be MGTDAT.
const customerQuery = `
	SELECT CUST_CODE, CUST_NAME, CUST_SHORT_NAME, CUST_TAX_REGN_NO, CUST_PARENT_CODE,
	       CUST_FRZ_FLAG_NUM, CUST_CR_DT, CUST_UPD_DT
	FROM MGTDAT.OM_CUSTOMER`

// ListCustomers fetches every customer row from Oracle.
func (r *CustomerRepository) ListCustomers(ctx context.Context) ([]customer.Sourced, error) {
	r.client.logger.Info().Msg("Fetching customer master from Oracle")
	start := time.Now()

	rows, err := r.client.db.QueryContext(ctx, customerQuery)
	if err != nil {
		return nil, fmt.Errorf("oracle query customer master: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			r.client.logger.Warn().Err(closeErr).Msg("failed to close oracle customer rows")
		}
	}()

	var items []customer.Sourced
	for rows.Next() {
		item, scanErr := scanCustomer(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan oracle customer row: %w", scanErr)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("oracle customer rows iteration: %w", err)
	}
	r.client.logger.Info().Int("rows", len(items)).Dur("duration", time.Since(start)).
		Msg("Oracle customer master fetch completed")
	return items, nil
}

// scanCustomer reads one row defensively: every column goes through a nullable type.
func scanCustomer(rows *sql.Rows) (customer.Sourced, error) {
	var (
		code, name, shortName, taxNo, parentCode sql.NullString
		frozen                                   sql.NullInt64
		createdAt, updatedAt                     sql.NullTime
	)
	if err := rows.Scan(&code, &name, &shortName, &taxNo, &parentCode, &frozen, &createdAt, &updatedAt); err != nil {
		return customer.Sourced{}, err
	}
	return customer.Sourced{
		Code:       strings.TrimSpace(code.String),
		Name:       strings.TrimSpace(name.String),
		ShortName:  trimmedPtr(shortName),
		TaxNo:      trimmedPtr(taxNo),
		ParentCode: trimmedPtr(parentCode),
		// CUST_FRZ_FLAG_NUM = 1 means frozen in Orion -> inactive; NULL/other = active.
		IsActive:        !frozen.Valid || frozen.Int64 != 1,
		SourceCreatedAt: nullTimeToPtr(createdAt),
		SourceUpdatedAt: nullTimeToPtr(updatedAt),
	}, nil
}

func trimmedPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := strings.TrimSpace(v.String)
	if s == "" {
		return nil
	}
	return &s
}

func nullTimeToPtr(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}
