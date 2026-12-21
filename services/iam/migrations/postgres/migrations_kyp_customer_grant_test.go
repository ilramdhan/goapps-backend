// Integration guard for the KYP_RND customer-view grant (K012, KD-10). Same harness as
// migrations_kyp_roles_test.go.
package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	kypCustUpFile   = "20261220102517_grant_customer_view_to_kyp_rnd.up.sql"
	kypCustDownFile = "20261220102517_grant_customer_view_to_kyp_rnd.down.sql"
	kypCustPerm     = "finance.master.customer.view"
)

func TestKypCustomerViewGrantMigration(t *testing.T) {
	db := tqmScratchDB(t, kypCustUpFile)
	grants := `SELECT COUNT(*) FROM role_permissions rp
		JOIN mst_role r ON r.role_id = rp.role_id JOIN mst_permission p ON p.permission_id = rp.permission_id
		WHERE p.permission_code = $1`

	// before: KYP_RND has no customer access; other roles' grants are the baseline
	assert.False(t, tqmRoleHas(t, db, "KYP_RND", kypCustPerm))
	baseline := tqmCount(t, db, grants, kypCustPerm)
	kypBefore := tqmCount(t, db, `SELECT COUNT(*) FROM role_permissions rp
		JOIN mst_role r ON r.role_id = rp.role_id WHERE r.role_code = 'KYP_RND'`)

	tqmExec(t, db, kypCustUpFile)
	assert.True(t, tqmRoleHas(t, db, "KYP_RND", kypCustPerm))
	assert.Equal(t, baseline+1, tqmCount(t, db, grants, kypCustPerm))

	// idempotent re-run
	tqmExec(t, db, kypCustUpFile)
	assert.Equal(t, baseline+1, tqmCount(t, db, grants, kypCustPerm))

	// down revokes only that grant: KYP_RND keeps its other grants, the permission and other roles stay
	tqmExec(t, db, kypCustDownFile)
	assert.False(t, tqmRoleHas(t, db, "KYP_RND", kypCustPerm))
	assert.Equal(t, baseline, tqmCount(t, db, grants, kypCustPerm))
	assert.Equal(t, kypBefore, tqmCount(t, db, `SELECT COUNT(*) FROM role_permissions rp
		JOIN mst_role r ON r.role_id = rp.role_id WHERE r.role_code = 'KYP_RND'`))
	assert.Equal(t, 1, tqmCount(t, db, `SELECT COUNT(*) FROM mst_permission WHERE permission_code = $1`, kypCustPerm))
	assert.Equal(t, 1, tqmCount(t, db, `SELECT COUNT(*) FROM mst_role WHERE role_code = 'KYP_RND'`))
	tqmExec(t, db, kypCustUpFile)
	assert.True(t, tqmRoleHas(t, db, "KYP_RND", kypCustPerm))
}
