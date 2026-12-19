// Integration guard for the APPROVER master view grant. Same harness as
// migrations_tqm_sample_102_test.go (INTEGRATION_TEST=true plus TEST_DB_*).
package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	tqmApprMasterUpFile   = "20261219011043_grant_tqm_sample_master_view_to_approver.up.sql"
	tqmApprMasterDownFile = "20261219011043_grant_tqm_sample_master_view_to_approver.down.sql"
	tqmApprRole           = "TQM_SAMPLE_APPROVER"
)

func TestTqmSampleApproverMasterViewGrant(t *testing.T) {
	db := tqmScratchDB(t, tqmApprMasterUpFile)
	views := []string{
		"finance.tqmsample.lookup.view", "finance.tqmsample.color.view",
		"finance.tqmsample.basecolor.view", "finance.tqmsample.supplier.view",
	}
	for _, p := range views {
		assert.False(t, tqmRoleHas(t, db, tqmApprRole, p), p+" before")
	}

	tqmExec(t, db, tqmApprMasterUpFile)
	tqmExec(t, db, tqmApprMasterUpFile) // idempotent
	for _, p := range views {
		assert.True(t, tqmRoleHas(t, db, tqmApprRole, p), p)
	}
	assert.False(t, tqmRoleHas(t, db, tqmApprRole, "finance.tqmsample.lookup.create"), "view only")

	tqmExec(t, db, tqmApprMasterDownFile)
	for _, p := range views {
		assert.False(t, tqmRoleHas(t, db, tqmApprRole, p), p+" after down")
	}
	assert.True(t, tqmRoleHas(t, db, "TQM_SAMPLE_REQUESTER", "finance.tqmsample.lookup.view"), "down keeps other roles")
}
