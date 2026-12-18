package oracle

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

// MlrEntryRow is one legacy MLR (machine lot request) entry from
// MGTAPPS.PRD_TXT_MLR_ENTRY. The table holds all three areas, told apart by
// PTME_TRN_CODE (TXT / SPG / TWT). Only the columns the plan bridge needs are read
// (PLD-02); the ~200 process-parameter columns stay in the legacy app.
type MlrEntryRow struct {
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

// mlrEntryQuery reads entries changed after the watermark. The change stamp is the
// greatest of created / modified / submit-to-machine: PKG_MLR_ENTRY moves an entry
// to status 5 by setting PTME_SUBMIT_MLR_DATE without touching
// PTME_MODIFIED_TIMESTAMP, so the modified stamp alone would miss that transition.
// GREATEST returns NULL if any argument is NULL, hence the NVLs.
const mlrEntryQuery = `SELECT * FROM (SELECT PTME_SYS_ID, PTME_TRANS_NO, PTME_TRN_CODE, PTME_DATE, ` +
	`PTME_MACH_NO, PTME_LOT_NO, PTME_SO_NO, PTME_SOI_SYS_ID, PTME_SOI_ITEM_CODE, ` +
	`PTME_SOI_ITEM_DESC, PTME_SHADE_CODE, PTME_GRADE, PTME_QTY, PTME_STATUS, PTME_SUBMIT_MLR_DATE, ` +
	`PTME_SYS_ID_REF, ` +
	`GREATEST(PTME_CREATED_TIMESTAMP, ` +
	`NVL(PTME_MODIFIED_TIMESTAMP, PTME_CREATED_TIMESTAMP), ` +
	`NVL(PTME_SUBMIT_MLR_DATE, PTME_CREATED_TIMESTAMP)) AS SOURCE_UPDATED ` +
	`FROM MGTAPPS.PRD_TXT_MLR_ENTRY) WHERE SOURCE_UPDATED > :1 ORDER BY SOURCE_UPDATED`

// ListMlrEntries reads MLR entries whose change stamp is strictly after the
// watermark. A nil client or nil pool (Oracle unavailable) yields (nil, nil).
// Read-only.
func (c *Client) ListMlrEntries(ctx context.Context, watermark time.Time) ([]MlrEntryRow, error) {
	if c == nil || c.db == nil {
		return nil, nil
	}
	rows, err := c.db.QueryContext(ctx, mlrEntryQuery, watermark)
	if err != nil {
		return nil, fmt.Errorf("query PRD_TXT_MLR_ENTRY: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			log.Warn().Err(closeErr).Msg("oracle: failed to close PRD_TXT_MLR_ENTRY rows")
		}
	}()

	var result []MlrEntryRow
	for rows.Next() {
		row, scanErr := scanMlrEntryRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate PRD_TXT_MLR_ENTRY rows: %w", err)
	}
	return result, nil
}

// scanMlrEntryRow scans one MLR entry. PRD_TXT_MLR_ENTRY is a legacy table: only
// PTME_SYS_ID, PTME_TRANS_NO, PTME_DATE, PTME_MACH_NO, PTME_STATUS and
// PTME_TRN_CODE are NOT NULL, so every other column is scanned nullable.
func scanMlrEntryRow(rows *sql.Rows) (MlrEntryRow, error) {
	var (
		sysID, transNo, area, machineNo, status string
		lotNo, soNo, itemCode, itemDesc, grade  sql.NullString
		shadeCode                               sql.NullString
		sysIDRef                                sql.NullString
		soiSysID                                sql.NullInt64
		qty                                     sql.NullFloat64
		date, sourceUpdated                     time.Time
		submitMlrAt                             sql.NullTime
	)
	if err := rows.Scan(
		&sysID, &transNo, &area, &date, &machineNo, &lotNo, &soNo, &soiSysID,
		&itemCode, &itemDesc, &shadeCode, &grade, &qty, &status, &submitMlrAt, &sysIDRef,
		&sourceUpdated,
	); err != nil {
		return MlrEntryRow{}, fmt.Errorf("scan PRD_TXT_MLR_ENTRY row: %w", err)
	}
	row := MlrEntryRow{
		SysID:         strings.TrimSpace(sysID),
		TransNo:       strings.TrimSpace(transNo),
		Area:          strings.TrimSpace(area),
		Date:          date,
		MachineNo:     strings.TrimSpace(machineNo),
		LotNo:         strings.TrimSpace(lotNo.String),
		SoNo:          strings.TrimSpace(soNo.String),
		ItemCode:      strings.TrimSpace(itemCode.String),
		ItemDesc:      strings.TrimSpace(itemDesc.String),
		ShadeCode:     strings.TrimSpace(shadeCode.String),
		Grade:         strings.TrimSpace(grade.String),
		Status:        strings.TrimSpace(status),
		SysIDRef:      strings.TrimSpace(sysIDRef.String),
		SourceUpdated: sourceUpdated,
	}
	if soiSysID.Valid {
		v := soiSysID.Int64
		row.SoiSysID = &v
	}
	if qty.Valid {
		v := qty.Float64
		row.Qty = &v
	}
	if submitMlrAt.Valid {
		v := submitMlrAt.Time
		row.SubmitMlrAt = &v
	}
	return row, nil
}
