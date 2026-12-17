package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// Shipments live on TqmSampleRequestRepository so they share its tx.

var (
	_ tqm.ShipmentRepository = (*TqmSampleRequestRepository)(nil)
	_ tqm.ShipmentTx         = (*TqmSampleRequestRepository)(nil)
)

const (
	tqmShipmentCols = `s.shipment_id, s.request_id, COALESCE(r.request_no, ''), r.customer_name, COALESCE(s.shipment_no, ''),
	s.status, s.subject, s.recipient_user_id, s.recipient_name, s.notes, s.courier, s.ship_address, COALESCE(s.package_count, 0),
	s.dimensions, s.gross_weight_kg, s.rate_per_kg, s.currency_code, COALESCE(to_char(s.despatch_date, 'YYYY-MM-DD'), ''),
	COALESCE(s.despatched_by, ''), s.created_at, s.created_by, s.updated_at, s.updated_by`
	tqmShipmentFrom = ` FROM tqm_sample_shipment s JOIN tqm_sample_request r ON r.request_id = s.request_id`
	uqShipmentReq   = "uq_tqm_sample_shipment_request"
)

func scanTqmShipment(s rowScanner) (*tqm.Shipment, error) {
	var (
		sh    tqm.Shipment
		st    string
		upd   sql.NullTime
		updBy sql.NullString
	)
	if err := s.Scan(&sh.ID, &sh.RequestID, &sh.RequestNo, &sh.CustomerName, &sh.ShipmentNo, &st, &sh.Subject,
		&sh.RecipientUserID, &sh.RecipientName, &sh.Notes, &sh.Courier, &sh.ShipAddress, &sh.PackageCount, &sh.Dimensions,
		&sh.GrossWeightKg, &sh.RatePerKg, &sh.CurrencyCode, &sh.DespatchDate, &sh.DespatchedBy, &sh.CreatedAt, &sh.CreatedBy,
		&upd, &updBy); err != nil {
		return nil, err
	}
	sh.Status = tqm.ShipmentStatus(st)
	if upd.Valid {
		sh.UpdatedAt = &upd.Time
	}
	if updBy.Valid {
		sh.UpdatedBy = &updBy.String
	}
	return &sh, nil
}

// shipmentOne loads one shipment with its items; no row = ErrShipmentNotFound.
func (r *TqmSampleRequestRepository) shipmentOne(ctx context.Context, where string, args ...any) (*tqm.Shipment, error) {
	sh, err := scanTqmShipment(r.q().QueryRowContext(ctx, `SELECT `+tqmShipmentCols+tqmShipmentFrom+` WHERE `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tqm.ErrShipmentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get tqm sample shipment: %w", err)
	}
	if sh.Items, err = r.loadShipmentItems(ctx, sh.ID); err != nil {
		return nil, err
	}
	return sh, nil
}

func (r *TqmSampleRequestRepository) loadShipmentItems(ctx context.Context, shipmentID int64) ([]tqm.ShipmentItem, error) {
	rows, err := r.q().QueryContext(ctx, `SELECT i.item_id, COALESCE(i.variant_id, 0), COALESCE(i.advice_item_id, 0),
		COALESCE(NULLIF(trim(v.dev_no || ' ' || v.shade_code), ''), a.product_name, '')
		FROM tqm_sample_shipment_item i
		LEFT JOIN tqm_sample_lab_result v ON v.variant_id = i.variant_id
		LEFT JOIN tqm_sample_advice_item a ON a.item_id = i.advice_item_id
		WHERE i.shipment_id = $1 ORDER BY i.item_id`, shipmentID)
	if err != nil {
		return nil, fmt.Errorf("load shipment items: %w", err)
	}
	defer closeRows(rows)
	out := []tqm.ShipmentItem{}
	for rows.Next() {
		var it tqm.ShipmentItem
		if err := rows.Scan(&it.ID, &it.VariantID, &it.AdviceItemID, &it.Description); err != nil {
			return nil, fmt.Errorf("scan shipment item: %w", err)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// InShipmentTx runs fn with a repository bound to one transaction.
func (r *TqmSampleRequestRepository) InShipmentTx(ctx context.Context, fn func(tqm.ShipmentTx) error) error {
	if r.tx != nil {
		return fn(r)
	}
	return r.db.Transaction(ctx, func(tx *sql.Tx) error {
		return fn(&TqmSampleRequestRepository{db: r.db, tx: tx})
	})
}

// ShipmentByRequest returns the request's shipment with its items.
func (r *TqmSampleRequestRepository) ShipmentByRequest(ctx context.Context, requestID int64) (*tqm.Shipment, error) {
	return r.shipmentOne(ctx, `s.request_id = $1`, requestID)
}

// GetShipmentForUpdate locks the owning request row, then the shipment row.
func (r *TqmSampleRequestRepository) GetShipmentForUpdate(ctx context.Context, shipmentID int64) (*tqm.Shipment, error) {
	if r.tx == nil {
		return nil, errors.New("GetShipmentForUpdate needs InTx")
	}
	var reqID int64
	err := r.q().QueryRowContext(ctx, `SELECT request_id FROM tqm_sample_request
		WHERE request_id = (SELECT request_id FROM tqm_sample_shipment WHERE shipment_id = $1) FOR UPDATE`, shipmentID).Scan(&reqID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tqm.ErrShipmentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock request of shipment: %w", err)
	}
	return r.shipmentOne(ctx, `s.shipment_id = $1 FOR UPDATE OF s`, shipmentID)
}

// SaveShipment inserts (ID 0) or updates the shipment, then syncs its items.
func (r *TqmSampleRequestRepository) SaveShipment(ctx context.Context, s *tqm.Shipment) error {
	var err error
	if s.ID == 0 {
		err = r.q().QueryRowContext(ctx, `INSERT INTO tqm_sample_shipment (request_id, shipment_no, status, subject,
			recipient_user_id, recipient_name, notes, created_at, created_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			RETURNING shipment_id`, s.RequestID, nullStr(s.ShipmentNo), string(s.Status), s.Subject, s.RecipientUserID,
			s.RecipientName, s.Notes, s.CreatedAt, s.CreatedBy).Scan(&s.ID)
	} else {
		err = tqmUpdate(ctx, r.q(), `UPDATE tqm_sample_shipment SET status = $2, subject = $3, notes = $4, courier = $5,
			ship_address = $6, package_count = $7, dimensions = $8, gross_weight_kg = $9, rate_per_kg = $10, currency_code = $11,
			despatch_date = NULLIF($12, '')::date, despatched_by = $13, updated_at = $14, updated_by = $15 WHERE shipment_id = $1`,
			tqm.ErrShipmentNotFound, s.ID, string(s.Status), s.Subject, s.Notes, s.Courier, s.ShipAddress,
			sql.NullInt32{Int32: s.PackageCount, Valid: s.PackageCount > 0}, s.Dimensions, s.GrossWeightKg, s.RatePerKg,
			s.CurrencyCode, s.DespatchDate, nullStr(s.DespatchedBy), s.UpdatedAt, s.UpdatedBy)
	}
	if err != nil {
		if state, c, ok := pgErrorInfo(err); ok && state == sqlStateUniqueViolation && c == uqShipmentReq {
			return tqm.ErrShipmentExists
		}
		return fmt.Errorf("save tqm sample shipment: %w", err)
	}
	if err := r.syncShipmentItems(ctx, s.ID, s.Items); err != nil {
		return err
	}
	s.Items, err = r.loadShipmentItems(ctx, s.ID)
	return err
}

// syncShipmentItems keeps rows whose ref is still wanted (ids stay stable for
// phase 3 feedback), adds new refs and deletes the rest.
func (r *TqmSampleRequestRepository) syncShipmentItems(ctx context.Context, shipmentID int64, items []tqm.ShipmentItem) error {
	vids, aids := make([]int64, 0, len(items)), make([]int64, 0, len(items))
	for _, it := range items {
		if it.VariantID > 0 {
			vids = append(vids, it.VariantID)
		} else {
			aids = append(aids, it.AdviceItemID)
		}
	}
	if _, err := r.q().ExecContext(ctx, `DELETE FROM tqm_sample_shipment_item WHERE shipment_id = $1 AND
		((variant_id IS NOT NULL AND NOT (variant_id = ANY($2))) OR (advice_item_id IS NOT NULL AND NOT (advice_item_id = ANY($3))))`,
		shipmentID, vids, aids); err != nil {
		return fmt.Errorf("delete removed shipment items: %w", err)
	}
	for _, it := range items {
		if _, err := r.q().ExecContext(ctx, `INSERT INTO tqm_sample_shipment_item (shipment_id, variant_id, advice_item_id)
			VALUES ($1, NULLIF($2, 0), NULLIF($3, 0)) ON CONFLICT DO NOTHING`, shipmentID, it.VariantID, it.AdviceItemID); err != nil {
			return fmt.Errorf("insert shipment item: %w", err)
		}
	}
	return nil
}

// ListShipments returns a page of shipments, newest first; cancelled requests are left out.
func (r *TqmSampleRequestRepository) ListShipments(ctx context.Context, f tqm.ShipmentFilter) ([]*tqm.Shipment, int64, error) {
	conds, args := []string{`r.status <> 'CANCELLED'`}, []any{}
	if s := strings.TrimSpace(f.Search); s != "" {
		args = append(args, "%"+escapeLikePattern(s)+"%")
		conds = append(conds, fmt.Sprintf(`(s.shipment_no ILIKE $%[1]d ESCAPE '\' OR r.request_no ILIKE $%[1]d ESCAPE '\'
			OR r.customer_name ILIKE $%[1]d ESCAPE '\')`, len(args)))
	}
	if f.Status != "" {
		args = append(args, string(f.Status))
		conds = append(conds, fmt.Sprintf(`s.status = $%d`, len(args)))
	}
	where := ` WHERE ` + strings.Join(conds, " AND ")
	var total int64
	if err := r.q().QueryRowContext(ctx, `SELECT COUNT(*)`+tqmShipmentFrom+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count tqm sample shipments: %w", err)
	}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := r.q().QueryContext(ctx, `SELECT `+tqmShipmentCols+tqmShipmentFrom+where+
		fmt.Sprintf(` ORDER BY s.shipment_id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list tqm sample shipments: %w", err)
	}
	defer closeRows(rows)
	out := []*tqm.Shipment{}
	for rows.Next() {
		sh, err := scanTqmShipment(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan tqm sample shipment: %w", err)
		}
		out = append(out, sh)
	}
	return out, total, rows.Err()
}
