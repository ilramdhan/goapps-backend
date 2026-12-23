package postgres

import (
	"database/sql"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// ImpactBySpinID matches what the lookup sync would update: pointer first, then spin id
// text, then the ORION code while only one live spin carries it.
func (s *MBHeadCascadeSuite) TestImpactBySpinID_MatchesLikeLookupSync() {
	repo := NewMBDozingImpactRepository(s.db)
	var paramID string
	require.NoError(s.T(), s.db.QueryRowContext(s.ctx,
		`SELECT id FROM mst_parameter WHERE param_code = 'MB_SP_CODE' AND deleted_at IS NULL`).Scan(&paramID))
	set := func(text string, ptr any) {
		s.exec(`DELETE FROM cost_product_parameter WHERE cpp_product_sys_id = $1 AND cpp_param_id = CAST($2 AS uuid)`, s.productSysID, paramID)
		s.exec(`INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_text, cpp_value_mb_spin_id, cpp_filled_by, cpp_created_by)
			VALUES ($1, CAST($2 AS uuid), $3, $4, 'COSTING', 'itest')`, s.productSysID, paramID, text, ptr)
	}
	count := func(id uuid.UUID) int {
		rows, totals, err := repo.ImpactBySpinID(s.ctx, id, 10)
		require.NoError(s.T(), err)
		require.Len(s.T(), rows, totals.TotalAffected)
		return totals.TotalAffected
	}

	orion := mbCascFixturePrefix + "ORI"
	s.exec(`UPDATE mst_mb_spin SET mbs_orion_item_code = $2 WHERE mbs_id = $1`, s.rootSpin, orion)
	s.exec(`UPDATE mst_mb_spin SET mbs_orion_item_code = NULL WHERE mbs_id = $1`, s.childSpin)

	set("anything", s.childSpin)
	require.Equal(s.T(), 1, count(s.childSpin), "pointer, spin without a code")
	require.Zero(s.T(), count(s.rootSpin))

	set(orion, s.childSpin)
	require.Zero(s.T(), count(s.rootSpin), "pointer wins over the text")

	set(s.childSpin.String(), sql.NullString{})
	require.Equal(s.T(), 1, count(s.childSpin), "spin id text")

	set(orion, sql.NullString{})
	require.Equal(s.T(), 1, count(s.rootSpin), "unique ORION code text")

	s.exec(`UPDATE mst_mb_spin SET mbs_orion_item_code = $2 WHERE mbs_id = $1`, s.childSpin, orion)
	require.Zero(s.T(), count(s.rootSpin), "shared ORION code is ambiguous")
}
