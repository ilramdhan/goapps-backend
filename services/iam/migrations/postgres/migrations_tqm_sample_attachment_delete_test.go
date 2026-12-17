// Integration guard for the attachment.delete grant to uploader roles. Same harness as
// migrations_tqm_sample_102_test.go (INTEGRATION_TEST=true plus TEST_DB_*).
package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	tqmAttDelUpFile   = "20261216071057_grant_tqm_sample_attachment_delete_to_uploaders.up.sql"
	tqmAttDelDownFile = "20261216071057_grant_tqm_sample_attachment_delete_to_uploaders.down.sql"
	tqmAttDelPerm     = "finance.tqmsample.attachment.delete"
)

func TestTqmSampleAttachmentDeleteGrant(t *testing.T) {
	db := tqmScratchDB(t, tqmAttDelUpFile)
	uploaders := []string{"TQM_SAMPLE_LAB", "TQM_SAMPLE_REQUESTER", "TQM_SAMPLE_APPROVER"}
	for _, r := range uploaders {
		assert.False(t, tqmRoleHas(t, db, r, tqmAttDelPerm), r+" before")
	}

	tqmExec(t, db, tqmAttDelUpFile)
	tqmExec(t, db, tqmAttDelUpFile) // idempotent
	for _, r := range uploaders {
		assert.True(t, tqmRoleHas(t, db, r, tqmAttDelPerm), r)
	}
	assert.True(t, tqmRoleHas(t, db, "TQM_SAMPLE_OFFICER", tqmAttDelPerm))
	assert.False(t, tqmRoleHas(t, db, "TQM_SAMPLE_DESPATCH", tqmAttDelPerm), "despatch cannot upload")

	tqmExec(t, db, tqmAttDelDownFile)
	for _, r := range uploaders {
		assert.False(t, tqmRoleHas(t, db, r, tqmAttDelPerm), r+" after down")
	}
	assert.True(t, tqmRoleHas(t, db, "TQM_SAMPLE_OFFICER", tqmAttDelPerm), "down keeps officer")
}
