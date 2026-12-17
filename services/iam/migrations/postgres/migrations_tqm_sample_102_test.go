// Integration guard for IAM 000102 (TQM Sample roles/menus/permissions).
// Needs INTEGRATION_TEST=true and the standard TEST_DB_HOST/PORT/USER/PASSWORD
// (defaults localhost:5435 iam/iam123; the user must be able to CREATE DATABASE).
// It creates and drops its own database; it never touches an existing iam_db.
package postgres_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib" // pgx driver
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/iam/internal/domain/menu"
	"github.com/mutugading/goapps-backend/services/iam/internal/infrastructure/postgres"
)

const (
	tqmUpFile   = "20261214020738_seed_tqm_sample_roles_menus_permissions.up.sql"
	tqmDownFile = "20261214020738_seed_tqm_sample_roles_menus_permissions.down.sql"
	tqmApprove  = "finance.tqmsample.request.approve"
)

var tqmRoles = []string{"TQM_SAMPLE_REQUESTER", "TQM_SAMPLE_OFFICER", "TQM_SAMPLE_LAB", "TQM_SAMPLE_APPROVER", "TQM_SAMPLE_DESPATCH", "TQM_SAMPLE_ADMIN"}

func tqmEnv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func tqmExec(t *testing.T, db *sql.DB, file string) {
	t.Helper()
	b, err := os.ReadFile(file)
	require.NoError(t, err)
	_, err = db.ExecContext(context.Background(), string(b))
	require.NoError(t, err, file)
}

func tqmCount(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(context.Background(), q, args...).Scan(&n))
	return n
}

// tqmScratchDB creates a fresh database and applies every up migration sorted before cutoff.
func tqmScratchDB(t *testing.T, cutoff string) *sql.DB {
	t.Helper()
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("set INTEGRATION_TEST=true")
	}
	ctx := context.Background()
	dsnFor := func(db string) string {
		return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable",
			url.QueryEscape(tqmEnv("TEST_DB_USER", "iam")), url.QueryEscape(tqmEnv("TEST_DB_PASSWORD", "iam123")),
			tqmEnv("TEST_DB_HOST", "localhost"), tqmEnv("TEST_DB_PORT", "5435"), db)
	}
	admin, err := sql.Open("pgx", dsnFor("postgres"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })

	name := "tqm102_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	_, err = admin.ExecContext(ctx, "CREATE DATABASE "+name)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = admin.ExecContext(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)") })

	db, err := sql.Open("pgx", dsnFor(name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(2)

	files, err := filepath.Glob("*.up.sql")
	require.NoError(t, err)
	sort.Strings(files)
	for _, f := range files {
		if f >= cutoff {
			break
		}
		tqmExec(t, db, f)
	}
	return db
}

func tqmRoleHas(t *testing.T, db *sql.DB, role, perm string) bool {
	t.Helper()
	return tqmCount(t, db, `SELECT COUNT(*) FROM role_permissions rp
		JOIN mst_role r ON r.role_id = rp.role_id JOIN mst_permission p ON p.permission_id = rp.permission_id
		WHERE r.role_code = $1 AND p.permission_code = $2`, role, perm) == 1
}

func TestTqmSample102(t *testing.T) {
	db := tqmScratchDB(t, tqmUpFile)
	ctx := context.Background()

	// SUPER_ADMIN is created by seeds/main.go in real deployments, not by a migration.
	_, err := db.ExecContext(ctx, `INSERT INTO mst_role (role_id, role_code, role_name, is_system, is_active, created_by)
		VALUES (gen_random_uuid(), 'SUPER_ADMIN', 'Super Administrator', TRUE, TRUE, 'test')`)
	require.NoError(t, err)

	tqmExec(t, db, tqmUpFile)
	for _, r := range tqmRoles {
		assert.Equal(t, 1, tqmCount(t, db, "SELECT COUNT(*) FROM mst_role WHERE role_code = $1", r), r)
	}
	// 4 masters x 6 + 10 request
	assert.Equal(t, 34, tqmCount(t, db, "SELECT COUNT(*) FROM mst_permission WHERE permission_code LIKE 'finance.tqmsample.%'"))
	assert.Equal(t, 1, tqmCount(t, db, "SELECT COUNT(*) FROM mst_permission WHERE permission_code = 'finance.tqmsample.request.revise' AND action_type = 'revise'"))

	// approve: only APPROVER + SUPER_ADMIN
	assert.Equal(t, 2, tqmCount(t, db, `SELECT COUNT(*) FROM role_permissions rp JOIN mst_permission p ON p.permission_id = rp.permission_id
		WHERE p.permission_code = $1`, tqmApprove))
	assert.True(t, tqmRoleHas(t, db, "TQM_SAMPLE_APPROVER", tqmApprove))
	assert.True(t, tqmRoleHas(t, db, "SUPER_ADMIN", tqmApprove))
	assert.False(t, tqmRoleHas(t, db, "TQM_SAMPLE_ADMIN", tqmApprove))
	assert.False(t, tqmRoleHas(t, db, "TQM_SAMPLE_OFFICER", tqmApprove))

	// grant table spot checks
	assert.True(t, tqmRoleHas(t, db, "TQM_SAMPLE_OFFICER", "finance.tqmsample.request.export"))
	assert.False(t, tqmRoleHas(t, db, "TQM_SAMPLE_REQUESTER", "finance.tqmsample.request.export"))
	assert.True(t, tqmRoleHas(t, db, "TQM_SAMPLE_REQUESTER", "finance.tqmsample.request.revise"))
	assert.True(t, tqmRoleHas(t, db, "TQM_SAMPLE_ADMIN", "finance.tqmsample.color.import"))
	assert.False(t, tqmRoleHas(t, db, "TQM_SAMPLE_LAB", "finance.tqmsample.color.create"))
	assert.True(t, tqmRoleHas(t, db, "TQM_SAMPLE_LAB", "finance.tqmsample.request.view"))
	assert.False(t, tqmRoleHas(t, db, "TQM_SAMPLE_REQUESTER", "finance.tqmsample.request.approve"))

	// menu visibility via IAM's own GetTreeForUser
	userWith := func(role string) uuid.UUID {
		id := uuid.New()
		_, err := db.ExecContext(ctx, `INSERT INTO mst_user (user_id, username, email, password_hash, created_by)
			VALUES ($1, $2, $3, 'x', 'test')`, id, "u"+strings.ReplaceAll(id.String(), "-", "")[:10], id.String()[:8]+"@example.com")
		require.NoError(t, err)
		if role != "" {
			_, err = db.ExecContext(ctx, `INSERT INTO user_roles (user_id, role_id, assigned_by)
				SELECT $1, role_id, 'test' FROM mst_role WHERE role_code = $2`, id, role)
			require.NoError(t, err)
		}
		return id
	}
	repo := postgres.NewMenuRepository(&postgres.DB{DB: db})
	tqmTree := func(uid uuid.UUID) []*menu.WithChildren {
		tree, err := repo.GetTreeForUser(ctx, uid, "finance")
		require.NoError(t, err)
		var out []*menu.WithChildren
		for _, root := range tree {
			if root.Menu.Code() == "TQM" {
				out = append(out, root)
			}
		}
		return out
	}
	got := tqmTree(userWith("TQM_SAMPLE_REQUESTER"))
	require.Len(t, got, 1, "requester sees TQM root")
	require.Len(t, got[0].Children, 1)
	sample := got[0].Children[0]
	assert.Equal(t, "TQM_SAMPLE", sample.Menu.Code())
	var codes []string
	for _, c := range sample.Children {
		codes = append(codes, c.Menu.Code())
	}
	// inactive leaves (lab trial, despatch, feedback, report) are not served yet
	assert.ElementsMatch(t, []string{"TQM_SAMPLE_MASTER", "TQM_SAMPLE_REQUEST"}, codes)
	assert.Empty(t, tqmTree(userWith("")), "user without role sees no TQM menu")

	// idempotent re-run
	tqmExec(t, db, tqmUpFile)
	assert.Equal(t, 34, tqmCount(t, db, "SELECT COUNT(*) FROM mst_permission WHERE permission_code LIKE 'finance.tqmsample.%'"))

	// down: nothing left, 'revise' rejected, users keep existing
	tqmExec(t, db, tqmDownFile)
	assert.Zero(t, tqmCount(t, db, "SELECT COUNT(*) FROM mst_role WHERE role_code LIKE 'TQM\\_SAMPLE\\_%'"))
	assert.Zero(t, tqmCount(t, db, "SELECT COUNT(*) FROM mst_permission WHERE permission_code LIKE 'finance.tqmsample.%'"))
	assert.Zero(t, tqmCount(t, db, "SELECT COUNT(*) FROM mst_menu WHERE menu_code = 'TQM' OR menu_code LIKE 'TQM\\_SAMPLE%'"))
	_, err = db.ExecContext(ctx, `INSERT INTO mst_permission (permission_id, permission_code, permission_name, service_name, module_name, action_type, created_by)
		VALUES (gen_random_uuid(), 'finance.zz.zz.revise', 'x', 'finance', 'zz', 'revise', 'test')`)
	require.Error(t, err, "revise must violate chk_permission_action after down")
	assert.Contains(t, fmt.Sprint(err), "chk_permission_action")

	// up again
	tqmExec(t, db, tqmUpFile)
	assert.Equal(t, 34, tqmCount(t, db, "SELECT COUNT(*) FROM mst_permission WHERE permission_code LIKE 'finance.tqmsample.%'"))
}
