package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
)

// MlrStagingRow is one MLR entry to upsert into mlr_entry_staging (PL004). Pointer
// fields map to SQL NULL; empty strings in optional text columns are stored as NULL.
type MlrStagingRow struct {
	SysID         string
	TransNo       string
	Area          string
	Date          time.Time
	MachineNo     string
	LotNo         string
	SoNo          string
	SoiSysID      *int64
	ItemCode      string
	ItemDesc      string
	ShadeCode     string
	Grade         string
	Qty           *float64
	Status        string
	SubmitMlrAt   *time.Time
	SysIDRef      string
	SourceUpdated time.Time
}

// UpsertMlrEntries writes a batch of MLR entries keyed by mes_sys_id in one
// transaction, so a failed batch leaves no partial state and the watermark is not
// advanced past it. The matching columns (mes_plan_item_id, mes_match_*, mes_cpm_product_sys_id,
// mes_pinned_*) are owned by PL005 and are never touched here.
func (r *ETLRepository) UpsertMlrEntries(ctx context.Context, rows []MlrStagingRow) error {
	if len(rows) == 0 {
		return nil
	}
	return r.db.Transaction(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, upsertMlrEntryQuery)
		if err != nil {
			return fmt.Errorf("prepare mlr_entry_staging upsert: %w", err)
		}
		defer func() {
			if closeErr := stmt.Close(); closeErr != nil {
				log.Warn().Err(closeErr).Msg("failed to close mlr_entry_staging upsert statement")
			}
		}()
		for i := range rows {
			row := &rows[i]
			if _, err := stmt.ExecContext(ctx,
				row.SysID, row.TransNo, row.Area, row.Date, row.MachineNo,
				nullableText(row.LotNo), nullableText(row.SoNo), row.SoiSysID,
				nullableText(row.ItemCode), nullableText(row.ItemDesc), nullableText(row.Grade),
				row.Qty, row.Status, row.SubmitMlrAt, nullableText(row.SysIDRef), row.SourceUpdated,
				nullableText(row.ShadeCode),
			); err != nil {
				return fmt.Errorf("upsert mlr_entry_staging %s: %w", row.SysID, err)
			}
		}
		return nil
	})
}

const upsertMlrEntryQuery = `
	INSERT INTO mlr_entry_staging (
		mes_sys_id, mes_trans_no, mes_area, mes_date, mes_machine_no,
		mes_lot_no, mes_so_no, mes_soi_sys_id,
		mes_item_code, mes_item_desc, mes_grade,
		mes_qty, mes_status, mes_submit_mlr_at, mes_sys_id_ref, mes_source_updated_at,
		mes_shade_code, mes_synced_at)
	VALUES ($1, $2, $3, $4::DATE, $5, $6, $7, $8, $9, $10, $11, $12::DECIMAL, $13, $14, $15, $16, $17, NOW())
	ON CONFLICT (mes_sys_id) DO UPDATE SET
		mes_trans_no          = EXCLUDED.mes_trans_no,
		mes_area              = EXCLUDED.mes_area,
		mes_date              = EXCLUDED.mes_date,
		mes_machine_no        = EXCLUDED.mes_machine_no,
		mes_lot_no            = EXCLUDED.mes_lot_no,
		mes_so_no             = EXCLUDED.mes_so_no,
		mes_soi_sys_id        = EXCLUDED.mes_soi_sys_id,
		mes_item_code         = EXCLUDED.mes_item_code,
		mes_item_desc         = EXCLUDED.mes_item_desc,
		mes_grade             = EXCLUDED.mes_grade,
		mes_qty               = EXCLUDED.mes_qty,
		mes_status            = EXCLUDED.mes_status,
		mes_submit_mlr_at     = EXCLUDED.mes_submit_mlr_at,
		mes_sys_id_ref        = EXCLUDED.mes_sys_id_ref,
		mes_source_updated_at = EXCLUDED.mes_source_updated_at,
		mes_shade_code        = EXCLUDED.mes_shade_code,
		mes_synced_at         = NOW()`
