// Integration guard for the TQM Sample phase 2 IAM seed (Q026). Same harness as
// migrations_tqm_sample_102_test.go: INTEGRATION_TEST=true plus TEST_DB_* pointing at
// a local server; it creates and drops its own database.
package postgres_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/iam/internal/infrastructure/postgres"
)

const (
	tqmP2UpFile   = "20261215085128_seed_tqm_sample_phase2_permissions.up.sql"
	tqmP2DownFile = "20261215085128_seed_tqm_sample_phase2_permissions.down.sql"
	tqmP2Count    = `SELECT COUNT(*) FROM mst_permission WHERE permission_code ~ '^finance\.tqmsample\.(labtrial|shipment|attachment)\.'`
)

// tqmP2User creates a user holding role.
func tqmP2User(t *testing.T, db *sql.DB, role string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	_, err := db.ExecContext(context.Background(), `INSERT INTO mst_user (user_id, username, email, password_hash, created_by)
		VALUES ($1, $2, $3, 'x', 'test')`, id, "u"+strings.ReplaceAll(id.String(), "-", "")[:10], id.String()[:8]+"@example.com")
	require.NoError(t, err)
	_, err = db.ExecContext(context.Background(), `INSERT INTO user_roles (user_id, role_id, assigned_by)
		SELECT $1, role_id, 'test' FROM mst_role WHERE role_code = $2`, id, role)
	require.NoError(t, err)
	return id
}

// tqmP2Leaves returns the menu codes the user sees under TQM > Sample.
func tqmP2Leaves(t *testing.T, db *sql.DB, uid uuid.UUID) []string {
	t.Helper()
	tree, err := postgres.NewMenuRepository(&postgres.DB{DB: db}).GetTreeForUser(context.Background(), uid, "finance")
	require.NoError(t, err)
	var out []string
	for _, root := range tree {
		if root.Menu.Code() != "TQM" {
			continue
		}
		for _, l2 := range root.Children {
			if l2.Menu.Code() != "TQM_SAMPLE" {
				continue
			}
			for _, l3 := range l2.Children {
				out = append(out, l3.Menu.Code())
			}
		}
	}
	return out
}

func TestTqmSamplePhase2Migration(t *testing.T) {
	db := tqmScratchDB(t, tqmP2UpFile)
	_, err := db.ExecContext(context.Background(), `INSERT INTO mst_role (role_id, role_code, role_name, is_system, is_active, created_by)
		VALUES (gen_random_uuid(), 'SUPER_ADMIN', 'Super Administrator', TRUE, TRUE, 'test')`)
	require.NoError(t, err)
	lab := tqmP2User(t, db, "TQM_SAMPLE_LAB")
	despatch := tqmP2User(t, db, "TQM_SAMPLE_DESPATCH")
	requester := tqmP2User(t, db, "TQM_SAMPLE_REQUESTER")

	tqmExec(t, db, tqmP2UpFile)
	assert.Equal(t, 12, tqmCount(t, db, tqmP2Count))

	// grants
	assert.Equal(t, 12, tqmCount(t, db, `SELECT COUNT(*) FROM role_permissions rp
		JOIN mst_role r ON r.role_id = rp.role_id JOIN mst_permission p ON p.permission_id = rp.permission_id
		WHERE r.role_code = 'TQM_SAMPLE_OFFICER' AND p.permission_code ~ '^finance\.tqmsample\.(labtrial|shipment|attachment)\.'`))
	assert.True(t, tqmRoleHas(t, db, "SUPER_ADMIN", "finance.tqmsample.labtrial.create"))
	assert.False(t, tqmRoleHas(t, db, "TQM_SAMPLE_LAB", "finance.tqmsample.labtrial.create"), "only the officer sends to lab")
	assert.True(t, tqmRoleHas(t, db, "TQM_SAMPLE_LAB", "finance.tqmsample.labtrial.submit"))
	assert.False(t, tqmRoleHas(t, db, "TQM_SAMPLE_LAB", "finance.tqmsample.attachment.delete"))
	assert.True(t, tqmRoleHas(t, db, "TQM_SAMPLE_DESPATCH", "finance.tqmsample.shipment.send"))
	assert.False(t, tqmRoleHas(t, db, "TQM_SAMPLE_DESPATCH", "finance.tqmsample.shipment.create"))
	assert.True(t, tqmRoleHas(t, db, "TQM_SAMPLE_REQUESTER", "finance.tqmsample.attachment.create"))
	assert.False(t, tqmRoleHas(t, db, "TQM_SAMPLE_APPROVER", "finance.tqmsample.labtrial.submit"))
	assert.False(t, tqmRoleHas(t, db, "TQM_SAMPLE_ADMIN", "finance.tqmsample.labtrial.view"))

	// menus: each role sees its own phase 2 page, gated by the new view permission
	assert.Contains(t, tqmP2Leaves(t, db, lab), "TQM_SAMPLE_LAB_TRIAL")
	assert.NotContains(t, tqmP2Leaves(t, db, lab), "TQM_SAMPLE_DESPATCH")
	assert.Contains(t, tqmP2Leaves(t, db, despatch), "TQM_SAMPLE_DESPATCH")
	assert.NotContains(t, tqmP2Leaves(t, db, despatch), "TQM_SAMPLE_LAB_TRIAL")
	assert.ElementsMatch(t, []string{"TQM_SAMPLE_MASTER", "TQM_SAMPLE_REQUEST", "TQM_SAMPLE_LAB_TRIAL", "TQM_SAMPLE_DESPATCH"},
		tqmP2Leaves(t, db, requester))
	menuLinkedTo := func(menuCode, perm string) int {
		return tqmCount(t, db, `SELECT COUNT(*) FROM menu_permissions mp
			JOIN mst_menu m ON m.menu_id = mp.menu_id JOIN mst_permission p ON p.permission_id = mp.permission_id
			WHERE m.menu_code = $1 AND p.permission_code = $2`, menuCode, perm)
	}
	assert.Zero(t, menuLinkedTo("TQM_SAMPLE_LAB_TRIAL", "finance.tqmsample.request.view"))
	assert.Zero(t, menuLinkedTo("TQM_SAMPLE_DESPATCH", "finance.tqmsample.request.view"))
	assert.Zero(t, tqmCount(t, db, `SELECT COUNT(*) FROM mst_role WHERE role_code LIKE 'TQM\_SAMPLE\_%' AND description LIKE '%read-only%'`))

	// idempotent re-run
	tqmExec(t, db, tqmP2UpFile)
	assert.Equal(t, 12, tqmCount(t, db, tqmP2Count))

	// down: menus inactive and back on request.view, no phase 2 permission left
	tqmExec(t, db, tqmP2DownFile)
	assert.Zero(t, tqmCount(t, db, tqmP2Count))
	assert.Zero(t, tqmCount(t, db, `SELECT COUNT(*) FROM mst_menu WHERE menu_code IN ('TQM_SAMPLE_LAB_TRIAL','TQM_SAMPLE_DESPATCH') AND is_active`))
	assert.Equal(t, 1, menuLinkedTo("TQM_SAMPLE_LAB_TRIAL", "finance.tqmsample.request.view"))
	assert.Equal(t, 1, menuLinkedTo("TQM_SAMPLE_DESPATCH", "finance.tqmsample.request.view"))
	assert.NotContains(t, tqmP2Leaves(t, db, lab), "TQM_SAMPLE_LAB_TRIAL")
	assert.Equal(t, 2, tqmCount(t, db, `SELECT COUNT(*) FROM mst_role WHERE role_code LIKE 'TQM\_SAMPLE\_%' AND description LIKE '%(read-only until phase 2)'`))

	// up again
	tqmExec(t, db, tqmP2UpFile)
	assert.Equal(t, 12, tqmCount(t, db, tqmP2Count))
	assert.Contains(t, tqmP2Leaves(t, db, lab), "TQM_SAMPLE_LAB_TRIAL")
}
