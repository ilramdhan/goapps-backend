// Integration guard for the KYP IAM seed (K002, KD-09). Same harness as
// migrations_tqm_sample_102_test.go: INTEGRATION_TEST=true plus TEST_DB_* pointing at
// a local server; it creates and drops its own database.
package postgres_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/iam/internal/infrastructure/postgres"
)

const (
	kypUpFile   = "20261220102516_seed_kyp_roles_menus_permissions.up.sql"
	kypDownFile = "20261220102516_seed_kyp_roles_menus_permissions.down.sql"
	kypPermQ    = `SELECT COUNT(*) FROM mst_permission WHERE permission_code LIKE 'finance.kyp.%'`
)

func TestKypRolesMenusPermissionsMigration(t *testing.T) {
	db := tqmScratchDB(t, kypUpFile)
	ctx := context.Background()
	_, err := db.ExecContext(ctx, `INSERT INTO mst_role (role_id, role_code, role_name, is_system, is_active, created_by) VALUES
		(gen_random_uuid(), 'SUPER_ADMIN', 'Super Administrator', TRUE, TRUE, 'test'),
		(gen_random_uuid(), 'FINANCE_TEST', 'Other finance role', FALSE, TRUE, 'test'),
		(gen_random_uuid(), 'INACTIVE_TEST', 'Inactive role', FALSE, FALSE, 'test')`)
	require.NoError(t, err)

	tqmExec(t, db, kypUpFile)
	assert.Equal(t, 8, tqmCount(t, db, kypPermQ))
	assert.Equal(t, 1, tqmCount(t, db, `SELECT COUNT(*) FROM mst_role WHERE role_code = 'KYP_RND'`))

	// KYP_RND and SUPER_ADMIN: full document + master
	for _, role := range []string{"KYP_RND", "SUPER_ADMIN"} {
		for _, ent := range []string{"document", "master"} {
			for _, act := range []string{"view", "create", "update", "delete"} {
				assert.True(t, tqmRoleHas(t, db, role, "finance.kyp."+ent+"."+act), role+" "+ent+" "+act)
			}
		}
	}
	// every other active role: view only; inactive role: nothing
	for _, role := range []string{"FINANCE_TEST", "TQM_SAMPLE_LAB", "TQM_SAMPLE_REQUESTER"} {
		assert.True(t, tqmRoleHas(t, db, role, "finance.kyp.document.view"), role)
		assert.True(t, tqmRoleHas(t, db, role, "finance.kyp.master.view"), role)
		assert.Zero(t, tqmCount(t, db, `SELECT COUNT(*) FROM role_permissions rp
			JOIN mst_role r ON r.role_id = rp.role_id JOIN mst_permission p ON p.permission_id = rp.permission_id
			WHERE r.role_code = $1 AND p.permission_code LIKE 'finance.kyp.%' AND p.action_type <> 'view'`, role), role+" must not write")
	}
	assert.Zero(t, tqmCount(t, db, `SELECT COUNT(*) FROM role_permissions rp
		JOIN mst_role r ON r.role_id = rp.role_id JOIN mst_permission p ON p.permission_id = rp.permission_id
		WHERE r.role_code = 'INACTIVE_TEST' AND p.permission_code LIKE 'finance.kyp.%'`))

	// menus: Finance > KYP > Dokumen / Master visible to a view-only role and to R&D
	for _, role := range []string{"KYP_RND", "FINANCE_TEST"} {
		uid := tqmP2User(t, db, role)
		tree, err := postgres.NewMenuRepository(&postgres.DB{DB: db}).GetTreeForUser(ctx, uid, "finance")
		require.NoError(t, err)
		var leaves []string
		for _, root := range tree {
			for _, l2 := range root.Children {
				if l2.Menu.Code() != "FINANCE_KYP" {
					continue
				}
				for _, l3 := range l2.Children {
					leaves = append(leaves, l3.Menu.Code())
				}
			}
		}
		assert.ElementsMatch(t, []string{"FINANCE_KYP_DOCUMENT", "FINANCE_KYP_MASTER"}, leaves, role)
	}
	assert.Equal(t, 0, tqmCount(t, db, `SELECT COUNT(*) FROM mst_permission WHERE permission_code LIKE 'finance.kyp.%' AND menu_id IS NULL`))

	// idempotent re-run
	tqmExec(t, db, kypUpFile)
	assert.Equal(t, 8, tqmCount(t, db, kypPermQ))
	assert.Equal(t, 1, tqmCount(t, db, `SELECT COUNT(*) FROM mst_role WHERE role_code = 'KYP_RND'`))
	assert.Equal(t, 3, tqmCount(t, db, `SELECT COUNT(*) FROM mst_menu WHERE menu_code LIKE 'FINANCE\_KYP%'`))

	// down removes everything; up again restores it
	tqmExec(t, db, kypDownFile)
	assert.Zero(t, tqmCount(t, db, kypPermQ))
	assert.Zero(t, tqmCount(t, db, `SELECT COUNT(*) FROM mst_role WHERE role_code = 'KYP_RND'`))
	assert.Zero(t, tqmCount(t, db, `SELECT COUNT(*) FROM mst_menu WHERE menu_code LIKE 'FINANCE\_KYP%'`))
	tqmExec(t, db, kypUpFile)
	assert.Equal(t, 8, tqmCount(t, db, kypPermQ))
}
