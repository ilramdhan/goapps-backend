// Migration round-trip test for 20261218072607 (KYP tables, K002). Local PostgreSQL
// only, via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

const kypTablesVer uint64 = 20261218072607

func TestKypTablesMigration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "kyp_tables_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), kypTablesVer)
	require.NoError(t, m.UpTo(ctx, tqmSampleAttachmentVer))

	const tableQ = `SELECT count(*) FROM information_schema.tables WHERE table_name LIKE 'kyp\_%'`
	assert.Equal(t, 0, count(ctx, t, db, tableQ))
	require.NoError(t, m.UpTo(ctx, kypTablesVer))
	assert.Equal(t, 11, count(ctx, t, db, tableQ))

	// seed (PRD F1.1-F1.3); codes follow the kyp_master.proto pattern
	assert.Equal(t, 15, count(ctx, t, db, `SELECT count(*) FROM kyp_process_type`))
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM kyp_process_type WHERE code !~ '^[A-Z][A-Z0-9_ -]*$'`))
	assert.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM kyp_process_type WHERE code = 'WASHING_SOFTENING'`))
	assert.Equal(t, 4, count(ctx, t, db, `SELECT count(*) FROM kyp_classification`))
	assert.Equal(t, 4, count(ctx, t, db, `SELECT count(*) FROM kyp_material_type`))

	exec := func(q string, args ...any) error {
		_, e := db.ExecContext(ctx, q, args...)
		return e
	}
	one := func(q string, args ...any) int64 {
		var id int64
		require.NoError(t, db.QueryRowContext(ctx, q, args...).Scan(&id))
		return id
	}

	// head: unique name, case-insensitive
	head := one(`INSERT INTO kyp_head (name) VALUES ('HELIOS-2') RETURNING kyp_id`)
	assert.Error(t, exec(`INSERT INTO kyp_head (name) VALUES ('helios-2')`), "name unique ignoring case")
	assert.Error(t, exec(`INSERT INTO kyp_head (name) VALUES ('  ')`), "blank name")

	// revision: header text nullable (K7), one DRAFT, one RELEASED, status/release consistency
	rev0 := one(`INSERT INTO kyp_revision (kyp_id, rev_no) VALUES ($1, 0) RETURNING revision_id`, head)
	assert.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM kyp_revision WHERE sr_no IS NULL AND product_desc_display IS NULL`))
	assert.Error(t, exec(`INSERT INTO kyp_revision (kyp_id, rev_no) VALUES ($1, 1)`, head), "second DRAFT")
	assert.Error(t, exec(`INSERT INTO kyp_revision (kyp_id, rev_no, status) VALUES ($1, 1, 'RELEASED')`, head), "RELEASED needs released_at")
	assert.Error(t, exec(`INSERT INTO kyp_revision (kyp_id, rev_no, status, released_at) VALUES ($1, 1, 'DONE', NOW())`, head), "status enum")
	assert.Error(t, exec(`INSERT INTO kyp_revision (kyp_id, rev_no, classification_code) VALUES ($1, 5, 'NOPE')`, head), "classification FK")
	require.NoError(t, exec(`UPDATE kyp_revision SET status = 'RELEASED', released_at = NOW(), released_by = 'u' WHERE revision_id = $1`, rev0))
	rev1 := one(`INSERT INTO kyp_revision (kyp_id, rev_no) VALUES ($1, 1) RETURNING revision_id`, head)
	assert.Error(t, exec(`UPDATE kyp_revision SET status = 'RELEASED', released_at = NOW() WHERE revision_id = $1`, rev1),
		"second RELEASED until the previous one is superseded")
	require.NoError(t, exec(`UPDATE kyp_revision SET status = 'SUPERSEDED' WHERE revision_id = $1`, rev0))
	require.NoError(t, exec(`UPDATE kyp_revision SET status = 'RELEASED', released_at = NOW() WHERE revision_id = $1`, rev1))
	assert.Error(t, exec(`INSERT INTO kyp_revision (kyp_id, rev_no) VALUES ($1, 1)`, head), "rev_no unique per KYP")

	// materials and steps
	const insMat = `INSERT INTO kyp_material (revision_id, ref_key, group_no, material_type_code, denier, filament)
		VALUES ($1, $2, 1, 'DTY', 300, 96) RETURNING material_id`
	mat := one(insMat, rev1, "M1")
	assert.Error(t, exec(`INSERT INTO kyp_material (revision_id, ref_key, group_no, material_type_code) VALUES ($1, 'M1', 1, 'DTY')`, rev1), "ref_key unique")
	assert.Error(t, exec(`INSERT INTO kyp_material (revision_id, ref_key, group_no, material_type_code) VALUES ($1, 'M2', 1, 'XX')`, rev1), "material type FK")
	assert.Error(t, exec(`INSERT INTO kyp_material (revision_id, ref_key, group_no, material_type_code) VALUES ($1, 'bad key', 1, 'DTY')`, rev1), "ref_key pattern")
	const insStep = `INSERT INTO kyp_step (revision_id, label, process_type_code) VALUES ($1, $2, $3) RETURNING step_id`
	stepA := one(insStep, rev1, "A", "PLY")
	stepB := one(insStep, rev1, "B", "CABLING")
	assert.Error(t, exec(`INSERT INTO kyp_step (revision_id, label, process_type_code) VALUES ($1, 'A', 'PLY')`, rev1), "label unique")
	assert.Error(t, exec(`INSERT INTO kyp_step (revision_id, label, process_type_code) VALUES ($1, 'b1', 'PLY')`, rev1), "label upper-case")
	assert.Error(t, exec(`INSERT INTO kyp_step (revision_id, label, process_type_code, twist_direction) VALUES ($1, 'C', 'PLY', 'X')`, rev1), "twist S/Z")

	// inputs: exactly one source, ends >= 1, TOP/BOTTOM, source stays in the same revision, no self reference
	const insIn = `INSERT INTO kyp_step_input (revision_id, step_id, source_material_id, source_step_id, position, ends)
		VALUES ($1, $2, $3, $4, $5, $6)`
	require.NoError(t, exec(insIn, rev1, stepA, mat, nil, nil, 1), "material input")
	require.NoError(t, exec(insIn, rev1, stepB, nil, stepA, "TOP", 3), "step input with TOP and ends 3")
	assert.Error(t, exec(insIn, rev1, stepB, mat, stepA, nil, 1), "both sources")
	assert.Error(t, exec(insIn, rev1, stepB, nil, nil, nil, 1), "no source")
	assert.Error(t, exec(insIn, rev1, stepB, mat, nil, nil, 0), "ends >= 1")
	assert.Error(t, exec(insIn, rev1, stepB, mat, nil, "LEFT", 1), "position enum")
	assert.Error(t, exec(insIn, rev1, stepB, nil, stepB, nil, 1), "self reference")
	assert.Error(t, exec(insIn, rev1, stepB, nil, stepA, "TOP", 1), "same source twice at the same position")
	rev2 := one(`INSERT INTO kyp_revision (kyp_id, rev_no) VALUES ($1, 2) RETURNING revision_id`, head)
	mat2 := one(insMat, rev2, "M1")
	assert.Error(t, exec(insIn, rev1, stepB, mat2, nil, nil, 1), "material of another revision")
	assert.Error(t, exec(insIn, rev2, stepB, mat2, nil, nil, 1), "step of another revision")

	// machine + params
	var mc string
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO mst_machine (mc_code, mc_name, created_by) VALUES ('KYPTEST', 'kyp test', 'test') RETURNING mc_id`).Scan(&mc))
	require.NoError(t, exec(`INSERT INTO kyp_step_machine (step_id, machine_id) VALUES ($1, $2)`, stepA, mc))
	assert.Error(t, exec(`INSERT INTO kyp_step_machine (step_id, machine_id) VALUES ($1, $2)`, stepA, mc), "machine once per step")
	assert.Error(t, exec(`INSERT INTO kyp_step_machine (step_id, machine_id) VALUES ($1, gen_random_uuid())`, stepB), "machine FK")
	require.NoError(t, exec(`INSERT INTO kyp_step_param (step_id, label, value, unit) VALUES ($1, 'PRIMARY TEMP', '195', 'C')`, stepA))

	// deleting a revision removes its whole graph; deleting a head removes its revisions
	require.NoError(t, exec(`DELETE FROM kyp_revision WHERE revision_id = $1`, rev1))
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM kyp_step WHERE revision_id = `+itoa(rev1)))
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM kyp_step_input WHERE revision_id = `+itoa(rev1)))
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM kyp_step_param`))
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM kyp_step_machine`))
	dup := one(`INSERT INTO kyp_head (name, duplicated_from_kyp_id) VALUES ('HELIOS-3', $1) RETURNING kyp_id`, head)
	require.NoError(t, exec(`DELETE FROM kyp_head WHERE kyp_id = $1`, head))
	assert.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM kyp_head WHERE kyp_id = `+itoa(dup)+` AND duplicated_from_kyp_id IS NULL`),
		"deleting the source keeps the duplicate")
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM kyp_revision WHERE kyp_id = `+itoa(head)))

	up, err := os.ReadFile("20261218072607_create_kyp_tables.up.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(up))
	require.NoError(t, err, "up is idempotent")

	require.NoError(t, m.DownTo(ctx, tqmSampleAttachmentVer))
	assert.Equal(t, 0, count(ctx, t, db, tableQ))
	require.NoError(t, m.UpTo(ctx, kypTablesVer))
	assert.Equal(t, 11, count(ctx, t, db, tableQ))
	assert.Equal(t, 15, count(ctx, t, db, `SELECT count(*) FROM kyp_process_type`))
}
