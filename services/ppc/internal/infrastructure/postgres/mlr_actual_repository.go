package postgres

import (
	"context"
	"fmt"
	"time"
)

// MlrProductionActualUpsert is one (lot, machine, date, shift) TXT/TWT bobbin
// aggregate of a lot that has no PPC work order (PL006, PLD-04). QtyBobbin is nil
// when the lot's standard weights are unknown.
type MlrProductionActualUpsert struct {
	LotNo         string
	MachineNo     string
	Date          time.Time
	Shift         string
	Area          string
	TotalBobbins  int
	FullBobbins   int
	UnfullBobbins int
	NormalBobs    int
	DowngradeBobs int
	PendingBobs   int
	PackCekBobs   int
	QtyBobbin     *float64
}

// UpsertMlrProductionActual records the bobbin actual of a lot running through the
// legacy MLR. The plan item is not stored: v_mlr_actual_allocation resolves it at
// read time from the MLR match, so re-matching or pinning moves the actual along.
func (r *ETLRepository) UpsertMlrProductionActual(ctx context.Context, in MlrProductionActualUpsert) error {
	const query = `
		INSERT INTO mlr_production_actual (
			mpa_lot_no, mpa_machine_no, mpa_date, mpa_shift, mpa_area,
			mpa_total_bobbins, mpa_full_bobbins, mpa_unfull_bobbins, mpa_normal_bobs,
			mpa_downgrade_bobs, mpa_pending_bobs, mpa_pack_cek_bobs, mpa_qty_bobbin, mpa_synced_at)
		VALUES ($1, $2, $3::DATE, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::DECIMAL, NOW())
		ON CONFLICT (mpa_lot_no, mpa_machine_no, mpa_date, mpa_shift) DO UPDATE SET
			mpa_area = EXCLUDED.mpa_area,
			mpa_total_bobbins = EXCLUDED.mpa_total_bobbins,
			mpa_full_bobbins = EXCLUDED.mpa_full_bobbins,
			mpa_unfull_bobbins = EXCLUDED.mpa_unfull_bobbins,
			mpa_normal_bobs = EXCLUDED.mpa_normal_bobs,
			mpa_downgrade_bobs = EXCLUDED.mpa_downgrade_bobs,
			mpa_pending_bobs = EXCLUDED.mpa_pending_bobs,
			mpa_pack_cek_bobs = EXCLUDED.mpa_pack_cek_bobs,
			mpa_qty_bobbin = EXCLUDED.mpa_qty_bobbin,
			mpa_synced_at = NOW()`
	_, err := r.db.ExecContext(ctx, query,
		in.LotNo, in.MachineNo, in.Date, in.Shift, in.Area,
		in.TotalBobbins, in.FullBobbins, in.UnfullBobbins, in.NormalBobs,
		in.DowngradeBobs, in.PendingBobs, in.PackCekBobs, in.QtyBobbin,
	)
	if err != nil {
		return fmt.Errorf("upsert mlr production actual (lot=%s machine=%s): %w", in.LotNo, in.MachineNo, err)
	}
	return nil
}

// MlrSpgActualUpsert is one (lot, parent line, MLR sub-line, doff date) SPG
// aggregate of a lot without a PPC work order (PL010, PLD-05). MlrMachineNo is
// empty when the doffing positions have no MLR sub-line (NO_POSITION_MAP). The kg
// are nil when neither a measured weight nor the lot's standard weights are known.
// QtyNormalKg is the transferred kg of NORMAL doffs only (PL012, PLD-06): the progress
// quantity, while QtyDoffedKg / QtyTransferredKg cover every doff category.
type MlrSpgActualUpsert struct {
	LotNo            string
	MachineLine      string
	MlrMachineNo     string
	Date             time.Time
	GrossBobbins     int
	TransferredBobs  int
	CutBobbins       int
	NotTransfer      int
	NormalBobs       int
	DowngradeBobs    int
	NotCheckedBobs   int
	QtyDoffedKg      *float64
	QtyTransferredKg *float64
	QtyNormalKg      *float64
}

// UpsertMlrSpgActual records the SPG actual of a lot running through the legacy
// MLR. As for TXT, the plan item is resolved at read time by v_mlr_actual_allocation.
func (r *ETLRepository) UpsertMlrSpgActual(ctx context.Context, in MlrSpgActualUpsert) error {
	const query = `
		INSERT INTO mlr_spg_actual (
			msa_lot_no, msa_machine_line, msa_mlr_machine_no, msa_date,
			msa_gross_bobbins, msa_transferred_bobs, msa_cut_bobbins, msa_not_transfer,
			msa_normal_bobs, msa_downgrade_bobs, msa_not_checked_bobs,
			msa_qty_doffed_kg, msa_qty_transferred_kg, msa_qty_normal_kg, msa_synced_at)
		VALUES ($1, $2, $3, $4::DATE, $5, $6, $7, $8, $9, $10, $11, $12::DECIMAL, $13::DECIMAL, $14::DECIMAL, NOW())
		ON CONFLICT (msa_lot_no, msa_machine_line, msa_mlr_machine_no, msa_date) DO UPDATE SET
			msa_gross_bobbins = EXCLUDED.msa_gross_bobbins,
			msa_transferred_bobs = EXCLUDED.msa_transferred_bobs,
			msa_cut_bobbins = EXCLUDED.msa_cut_bobbins,
			msa_not_transfer = EXCLUDED.msa_not_transfer,
			msa_normal_bobs = EXCLUDED.msa_normal_bobs,
			msa_downgrade_bobs = EXCLUDED.msa_downgrade_bobs,
			msa_not_checked_bobs = EXCLUDED.msa_not_checked_bobs,
			msa_qty_doffed_kg = EXCLUDED.msa_qty_doffed_kg,
			msa_qty_transferred_kg = EXCLUDED.msa_qty_transferred_kg,
			msa_qty_normal_kg = EXCLUDED.msa_qty_normal_kg,
			msa_synced_at = NOW()`
	_, err := r.db.ExecContext(ctx, query,
		in.LotNo, in.MachineLine, in.MlrMachineNo, in.Date,
		in.GrossBobbins, in.TransferredBobs, in.CutBobbins, in.NotTransfer,
		in.NormalBobs, in.DowngradeBobs, in.NotCheckedBobs,
		in.QtyDoffedKg, in.QtyTransferredKg, in.QtyNormalKg,
	)
	if err != nil {
		return fmt.Errorf("upsert mlr spg actual (lot=%s line=%s): %w", in.LotNo, in.MachineLine, err)
	}
	return nil
}

// SpgPositionMlrLines returns the SPG doffing position -> MLR sub-line map
// (spg_position_mlr_line, PLD-05 item 3).
func (r *ETLRepository) SpgPositionMlrLines(ctx context.Context) (map[int]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT spml_position_no, spml_mlr_machine_no FROM spg_position_mlr_line`)
	if err != nil {
		return nil, fmt.Errorf("list spg position mlr lines: %w", err)
	}
	defer closeRows(rows)

	out := make(map[int]string)
	for rows.Next() {
		var pos int
		var code string
		if err := rows.Scan(&pos, &code); err != nil {
			return nil, fmt.Errorf("scan spg position mlr line: %w", err)
		}
		out[pos] = code
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate spg position mlr lines: %w", err)
	}
	return out, nil
}
