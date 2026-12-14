package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// Column lists and field pointers are kept side by side so scan and write
// order can never drift.

const tqmReqColorCols = `product, sample_form, customer_polymer, mgt_polymer, customer_luster, mgt_luster,
	customer_cross_section, mgt_cross_section, customer_denier, mgt_denier, customer_fastness, mgt_fastness,
	customer_end_use, mgt_end_use, customer_matching, mgt_matching, customer_light_source, mgt_light_source,
	customer_dosing, mgt_dosing, priority, reference, potential, notes, shade_id, shade_code, shade_name`

func tqmReqColorFields(c *tqm.ColorDetail) []any {
	return []any{&c.Product, &c.SampleForm, &c.CustomerPolymer, &c.MgtPolymer, &c.CustomerLuster, &c.MgtLuster,
		&c.CustomerCrossSection, &c.MgtCrossSection, &c.CustomerDenier, &c.MgtDenier, &c.CustomerFastness, &c.MgtFastness,
		&c.CustomerEndUse, &c.MgtEndUse, &c.CustomerMatching, &c.MgtMatching, &c.CustomerLightSource, &c.MgtLightSource,
		&c.CustomerDosing, &c.MgtDosing, &c.Priority, &c.Reference, &c.Potential, &c.Notes, &c.ShadeID, &c.ShadeCode, &c.ShadeName}
}

const tqmAdviceCols = `dept, agent, contact_person, country, ship_address, send_reason, insurance_cost, domestic_cost,
	estimated_selling_price, total_invoice, remarks, currency_code`

func tqmAdviceFields(a *tqm.AdviceDetail) []any {
	return []any{&a.Dept, &a.Agent, &a.ContactPerson, &a.Country, &a.ShipAddress, &a.SendReason, &a.InsuranceCost,
		&a.DomesticCost, &a.EstimatedSellingPrice, &a.TotalInvoice, &a.Remarks, &a.CurrencyCode}
}

const tqmItemCols = `line_no, product_name, denier, filament, qty, qty_uom, price, hs_code, net_weight_kg, shade_id,
	shade_code, shade_name, notes, bws, contraction, elongation, entanglement, fiber_shrinkage, knot_retention_1st,
	knot_retention_2nd, modulus, opu, paper_tube, stability, tenacity, torque, total_recovery, twist_direction, twist_per_m`

func tqmItemFields(it *tqm.AdviceItem) []any {
	return []any{&it.LineNo, &it.ProductName, &it.Denier, &it.Filament, &it.Qty, &it.QtyUOM, &it.Price, &it.HSCode,
		&it.NetWeightKg, &it.ShadeID, &it.ShadeCode, &it.ShadeName, &it.Notes, &it.BWS, &it.Contraction, &it.Elongation,
		&it.Entanglement, &it.FiberShrinkage, &it.KnotRetention1st, &it.KnotRetention2nd, &it.Modulus, &it.OPU,
		&it.PaperTube, &it.Stability, &it.Tenacity, &it.Torque, &it.TotalRecovery, &it.TwistDirection, &it.TwistPerM}
}

// placeholders returns "$from, ..., $(from+n-1)".
func placeholders(from, n int) string {
	p := make([]string, n)
	for i := range p {
		p[i] = fmt.Sprintf("$%d", from+i)
	}
	return strings.Join(p, ", ")
}

// upsertSet returns "col = EXCLUDED.col, ..." for a column list.
func upsertSet(cols string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		c = strings.TrimSpace(c)
		parts[i] = c + " = EXCLUDED." + c
	}
	return strings.Join(parts, ", ")
}

func (r *TqmSampleRequestRepository) loadDetail(ctx context.Context, req *tqm.Request) error {
	switch req.Type {
	case tqm.TypeColor:
		c := &tqm.ColorDetail{}
		err := r.q().QueryRowContext(ctx, `SELECT `+tqmReqColorCols+` FROM tqm_sample_request_color WHERE request_id = $1`, req.ID).
			Scan(tqmReqColorFields(c)...)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // detail missing: left nil, Save rejects it
		}
		if err != nil {
			return fmt.Errorf("load color detail: %w", err)
		}
		req.Color = c
	case tqm.TypeSample:
		a := &tqm.AdviceDetail{}
		// Unknown currency falls back to the stored scale (6), so nothing is hidden.
		err := r.q().QueryRowContext(ctx, `SELECT `+tqmAdviceCols+`, COALESCE((SELECT l.decimal_places FROM tqm_sample_lookup l
			WHERE l.category = 'CURRENCY' AND l.code = currency_code), 6)
			FROM tqm_sample_request_advice WHERE request_id = $1`, req.ID).
			Scan(append(tqmAdviceFields(a), &a.CurrencyDecimals)...)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("load advice detail: %w", err)
		}
		if a.Items, err = r.loadItems(ctx, req.ID); err != nil {
			return err
		}
		req.Advice = a
	}
	return nil
}

func (r *TqmSampleRequestRepository) loadItems(ctx context.Context, requestID int64) ([]tqm.AdviceItem, error) {
	rows, err := r.q().QueryContext(ctx, `SELECT item_id, `+tqmItemCols+` FROM tqm_sample_advice_item
		WHERE request_id = $1 ORDER BY line_no, item_id`, requestID)
	if err != nil {
		return nil, fmt.Errorf("load advice items: %w", err)
	}
	defer closeRows(rows)
	items := []tqm.AdviceItem{}
	for rows.Next() {
		var it tqm.AdviceItem
		if err := rows.Scan(append([]any{&it.ID}, tqmItemFields(&it)...)...); err != nil {
			return nil, fmt.Errorf("scan advice item: %w", err)
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// saveDetail writes the detail matching req.Type; a missing or mismatched detail is an error.
func (r *TqmSampleRequestRepository) saveDetail(ctx context.Context, req *tqm.Request) error {
	switch {
	case req.Type == tqm.TypeColor && req.Color != nil && req.Advice == nil:
		args := append([]any{req.ID}, tqmReqColorFields(req.Color)...)
		_, err := r.q().ExecContext(ctx, `INSERT INTO tqm_sample_request_color (request_id, `+tqmReqColorCols+`)
			VALUES ($1, `+placeholders(2, len(args)-1)+`)
			ON CONFLICT (request_id) DO UPDATE SET `+upsertSet(tqmReqColorCols), args...)
		if err != nil {
			return fmt.Errorf("save color detail: %w", err)
		}
		return nil
	case req.Type == tqm.TypeSample && req.Advice != nil && req.Color == nil:
		args := append([]any{req.ID}, tqmAdviceFields(req.Advice)...)
		_, err := r.q().ExecContext(ctx, `INSERT INTO tqm_sample_request_advice (request_id, `+tqmAdviceCols+`)
			VALUES ($1, `+placeholders(2, len(args)-1)+`)
			ON CONFLICT (request_id) DO UPDATE SET `+upsertSet(tqmAdviceCols), args...)
		if err != nil {
			return fmt.Errorf("save advice detail: %w", err)
		}
		return r.saveItems(ctx, req.ID, req.Advice.Items)
	}
	return fmt.Errorf("%w: detail does not match type %s", tqm.ErrInvalidInput, req.Type)
}

// saveItems keeps items with an id (updated in place, ids stay stable), inserts
// id 0, and deletes the rest. uq (request_id, line_no) is deferred, so lines can
// be renumbered freely inside the tx.
func (r *TqmSampleRequestRepository) saveItems(ctx context.Context, requestID int64, items []tqm.AdviceItem) error {
	keep := make([]int64, 0, len(items))
	for _, it := range items {
		if it.ID > 0 {
			keep = append(keep, it.ID)
		}
	}
	if _, err := r.q().ExecContext(ctx, `DELETE FROM tqm_sample_advice_item WHERE request_id = $1 AND NOT (item_id = ANY($2))`,
		requestID, keep); err != nil {
		return fmt.Errorf("delete removed advice items: %w", err)
	}
	n := len(tqmItemFields(&tqm.AdviceItem{}))
	for i := range items {
		it := &items[i]
		fields := tqmItemFields(it)
		if it.ID > 0 {
			args := append([]any{it.ID, requestID}, fields...)
			res, err := r.q().ExecContext(ctx, `UPDATE tqm_sample_advice_item SET (`+tqmItemCols+`) = (`+placeholders(3, n)+`)
				WHERE item_id = $1 AND request_id = $2`, args...)
			if err != nil {
				return fmt.Errorf("update advice item %d: %w", it.ID, err)
			}
			if k, err := res.RowsAffected(); err != nil || k != 1 {
				return fmt.Errorf("%w: advice item %d does not belong to request %d", tqm.ErrInvalidInput, it.ID, requestID)
			}
			continue
		}
		args := append([]any{requestID}, fields...)
		if err := r.q().QueryRowContext(ctx, `INSERT INTO tqm_sample_advice_item (request_id, `+tqmItemCols+`)
			VALUES ($1, `+placeholders(2, n)+`) RETURNING item_id`, args...).Scan(&it.ID); err != nil {
			return fmt.Errorf("insert advice item: %w", err)
		}
	}
	return nil
}
