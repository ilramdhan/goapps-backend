package postgres_test

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"

	cppapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costproductparameter"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costimportjob"
	cpp "github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductparameter"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

const (
	lfItem    = "ORION_ITEM"
	lfCosting = "COSTING_LINK"
	lfOrion   = "ORION_LINK"
	lfFail    = "lf-force-fail"
)

type lfEnv struct {
	t      *testing.T
	ctx    context.Context
	db     *postgres.DB
	repo   *postgres.CostProductParameterRepository
	ids    map[string]uuid.UUID
	prefix string
	n      int
}

func newLFEnv(t *testing.T) *lfEnv {
	t.Helper()
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	raw, err := sql.Open("pgx", fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		getEnvOrDefault("TEST_DB_HOST", "localhost"), getEnvOrDefault("TEST_DB_PORT", "5434"),
		getEnvOrDefault("TEST_DB_USER", "finance"), getEnvOrDefault("TEST_DB_PASSWORD", "finance123"),
		getEnvOrDefault("TEST_DB_NAME", "finance_db")))
	require.NoError(t, err)
	require.NoError(t, waitForDB(raw, 10*time.Second))
	e := &lfEnv{
		t: t, ctx: context.Background(), db: postgres.NewDBFromSQL(raw),
		ids: map[string]uuid.UUID{}, prefix: fmt.Sprintf("LF%09d", time.Now().UnixNano()/1000%1_000_000_000),
	}
	e.repo = postgres.NewCostProductParameterRepository(e.db)
	for _, c := range []string{lfItem, lfCosting, lfOrion} {
		var id uuid.UUID
		require.NoError(t, raw.QueryRow(`SELECT id FROM mst_parameter WHERE param_code = $1 AND deleted_at IS NULL`, c).Scan(&id))
		e.ids[c] = id
	}
	t.Cleanup(func() {
		_, derr := raw.Exec(`DELETE FROM cost_product_master WHERE cpm_flex_02 LIKE $1`, e.prefix+"%")
		require.NoError(t, derr)
		require.NoError(t, raw.Close())
	})
	return e
}

// product creates a product with the given values; "" means applicable but empty.
func (e *lfEnv) product(item, costing, orion string) (int64, string) {
	e.t.Helper()
	e.n++
	legacy := fmt.Sprintf("%s-%d", e.prefix, e.n)
	var id int64
	require.NoError(e.t, e.db.QueryRowContext(e.ctx, `
		INSERT INTO cost_product_master (cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_grade_code,
			cpm_flex_02, cpm_is_active, cpm_created_by, cpm_updated_by)
		SELECT $1, MIN(cpt_type_id), 'link follow itest', 'AX', $1, TRUE, 'itest', 'itest' FROM cost_product_type
		RETURNING cpm_product_sys_id`, legacy).Scan(&id))
	for code, v := range map[string]string{lfItem: item, lfCosting: costing, lfOrion: orion} {
		_, err := e.db.ExecContext(e.ctx, `INSERT INTO cost_product_applicable_param
			(capp_product_sys_id, capp_param_id, capp_created_by) VALUES ($1, $2, 'itest')`, id, e.ids[code])
		require.NoError(e.t, err)
		if v == "" {
			continue
		}
		_, err = e.db.ExecContext(e.ctx, `INSERT INTO cost_product_parameter
			(cpp_product_sys_id, cpp_param_id, cpp_value_text, cpp_filled_by, cpp_created_by)
			VALUES ($1, $2, $3, 'itest', 'itest')`, id, e.ids[code], v)
		require.NoError(e.t, err)
	}
	return id, legacy
}

func (e *lfEnv) values(id int64) [3]string {
	e.t.Helper()
	var out [3]string
	for i, c := range []string{lfItem, lfCosting, lfOrion} {
		v, err := e.repo.GetCurrentValueAsText(e.ctx, id, e.ids[c])
		require.NoError(e.t, err)
		out[i] = v
	}
	return out
}

func (e *lfEnv) auditCount(id int64) int {
	e.t.Helper()
	var n int
	require.NoError(e.t, e.db.QueryRowContext(e.ctx, `SELECT COUNT(*) FROM cost_audit_log
		WHERE cal_entity_type = 'cost_product_master' AND cal_entity_id = $1`, id).Scan(&n))
	return n
}

type lfKV struct{ code, text string }

type lfJobRepo struct {
	costimportjob.Repository
	job *costimportjob.CostImportJob
}

func (r lfJobRepo) GetByID(context.Context, int64) (*costimportjob.CostImportJob, error) {
	return r.job, nil
}
func (r lfJobRepo) Update(context.Context, *costimportjob.CostImportJob) error { return nil }

// writers are the paths that can change ORION_ITEM on an existing product.
func (e *lfEnv) writers() map[string]func(id int64, legacy string, kvs []lfKV) {
	return map[string]func(int64, string, []lfKV){
		"bulk edit": func(id int64, _ string, kvs []lfKV) {
			ops := make([]cpp.BulkOp, 0, len(kvs))
			for _, kv := range kvs {
				ops = append(ops, cpp.BulkOp{Kind: cpp.BulkOpUpsertValue, ParamID: e.ids[kv.code], ValueText: &kv.text})
			}
			_, err := e.repo.ApplyBulkOperations(e.ctx, id, ops, "user1", false)
			require.NoError(e.t, err)
		},
		"form save": func(id int64, _ string, kvs []lfKV) {
			cmds := make([]cppapp.UpsertCommand, 0, len(kvs))
			for _, kv := range kvs {
				cmds = append(cmds, cppapp.UpsertCommand{ParamID: e.ids[kv.code], ValueText: &kv.text, FilledBy: "user1"})
			}
			res, err := cppapp.New(e.repo, nil).UpsertBatch(e.ctx, id, cmds)
			require.NoError(e.t, err)
			require.Zero(e.t, res.FailedCount)
		},
		"param import": func(_ int64, legacy string, kvs []lfKV) {
			f := excelize.NewFile()
			require.NoError(e.t, f.SetSheetRow("Sheet1", "A1", &[]any{"product_code", "param_code", "n", "t", "f"}))
			for i, kv := range kvs {
				require.NoError(e.t, f.SetSheetRow("Sheet1", fmt.Sprintf("A%d", i+2), &[]any{legacy, kv.code, "", kv.text, ""}))
			}
			var buf bytes.Buffer
			require.NoError(e.t, f.Write(&buf))
			job := costimportjob.NewJob(costimportjob.EntityCPP, "t.xlsx", "user1", "")
			require.NoError(e.t, cppapp.NewAsyncImportHandler(e.repo, lfJobRepo{job: job}, nil).Handle(e.ctx, 1, buf.Bytes(), "t.xlsx"))
			require.Zero(e.t, job.Failed())
		},
		"mass import": func(_ int64, legacy string, kvs []lfKV) {
			staging := postgres.NewCostImportStagingRepository(e.db)
			jobID := time.Now().UnixNano()
			defer func() { require.NoError(e.t, staging.CleanupStaging(e.ctx, jobID)) }()
			rows := make([][]string, 0, len(kvs))
			for _, kv := range kvs {
				rows = append(rows, []string{legacy, kv.code, "TEXT", "", kv.text, ""})
			}
			_, err := staging.CopyStagingProductParameter(e.ctx, jobID, staticProducer(rows))
			require.NoError(e.t, err)
			n, err := staging.ResolveLayer2Params(e.ctx, jobID, "user1")
			require.NoError(e.t, err)
			require.Equal(e.t, len(kvs), n)
		},
	}
}

func TestLinksFollowItemCode(t *testing.T) {
	e := newLFEnv(t)
	const trial, final = "TRIAL-28092601", "PTY0002498"
	start := [3]string{trial, trial + "-7A16-01-BT-D", trial + "-7A16-01"}
	followed := [3]string{final, final + "-7A16-01-BT-D", final + "-7A16-01"}

	cases := []struct {
		name  string
		start [3]string
		write []lfKV
		want  [3]string
		audit int
	}{
		{"code with dash", start, []lfKV{{lfItem, final}}, followed, 1},
		{"code with brackets", [3]string{"(BO POY)PTY1", "(BO POY)PTY1-NL-BT-S", "(BO POY)PTY1-NL"}, []lfKV{{lfItem, "PTY2"}}, [3]string{"PTY2", "PTY2-NL-BT-S", "PTY2-NL"}, 1},
		{"new code extends old", [3]string{"PTY1", "PTY1-NL-S", "PTY1-NL"}, []lfKV{{lfItem, "PTY1-A"}}, [3]string{"PTY1-A", "PTY1-A-NL-S", "PTY1-A-NL"}, 1},
		{"other prefix kept", [3]string{"PTY1", "PTY10-NL", "MANUAL"}, []lfKV{{lfItem, "PTY2"}}, [3]string{"PTY2", "PTY10-NL", "MANUAL"}, 0},
		{"code unchanged", start, []lfKV{{lfItem, trial}}, start, 0},
		{"no old code", [3]string{"", "PTY1-NL", ""}, []lfKV{{lfItem, "PTY2"}}, [3]string{"PTY2", "PTY1-NL", ""}, 0},
		{"new link before code wins", start, []lfKV{{lfCosting, "MINE-1"}, {lfItem, final}}, [3]string{final, "MINE-1", followed[2]}, 1},
		{"new link after code wins", start, []lfKV{{lfItem, final}, {lfCosting, "MINE-1"}}, [3]string{final, "MINE-1", followed[2]}, 1},
		{"new link with old prefix wins", start, []lfKV{{lfCosting, trial + "-NEW"}, {lfItem, final}}, [3]string{final, trial + "-NEW", followed[2]}, 1},
		{"same link before code follows", start, []lfKV{{lfCosting, start[1]}, {lfOrion, start[2]}, {lfItem, final}}, followed, 1},
		{"same link after code follows", start, []lfKV{{lfItem, final}, {lfCosting, start[1]}, {lfOrion, start[2]}}, followed, 1},
	}
	for path, write := range e.writers() {
		for _, tc := range cases {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				id, legacy := e.product(tc.start[0], tc.start[1], tc.start[2])
				write(id, legacy, tc.write)
				require.Equal(t, tc.want, e.values(id))
				require.Equal(t, tc.audit, e.auditCount(id))
			})
		}
	}
}

func TestLinksFollowItemCode_AuditContent(t *testing.T) {
	e := newLFEnv(t)
	id, legacy := e.product("OLD-1", "OLD-1-A-B", "OLD-1-A")
	e.writers()["bulk edit"](id, legacy, []lfKV{{lfItem, "NEW1"}})
	var before, after, user string
	require.NoError(t, e.db.QueryRowContext(e.ctx, `SELECT CAST(cal_before_data AS text), CAST(cal_after_data AS text), cal_user_id
		FROM cost_audit_log WHERE cal_entity_type = 'cost_product_master' AND cal_entity_id = $1`, id).Scan(&before, &after, &user))
	require.JSONEq(t, `{"COSTING_LINK":"OLD-1-A-B","ORION_LINK":"OLD-1-A"}`, before)
	require.JSONEq(t, `{"COSTING_LINK":"NEW1-A-B","ORION_LINK":"NEW1-A"}`, after)
	require.Equal(t, "user1", user)
}

func TestLinksFollowItemCode_ClearedOrRemoved(t *testing.T) {
	e := newLFEnv(t)
	links := func(v [3]string) [2]string { return [2]string{v[1], v[2]} }
	want := [2]string{"OLD-A-B", "OLD-A"}
	item := e.ids[lfItem]
	blank := " "

	for name, clearCode := range map[string]func(id int64) error{
		"blank form save": func(id int64) error {
			return e.repo.Upsert(e.ctx, &cpp.Value{ProductSysID: id, ParamID: item, ValueText: &blank, FilledBy: "u"})
		},
		"delete": func(id int64) error { return e.repo.Delete(e.ctx, id, item) },
		"bulk remove": func(id int64) error {
			_, err := e.repo.ApplyBulkOperations(e.ctx, id, []cpp.BulkOp{{Kind: cpp.BulkOpRemoveApplicable, ParamID: item}}, "u", false)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			id, _ := e.product("OLD", want[0], want[1])
			require.NoError(t, clearCode(id))
			require.Equal(t, want, links(e.values(id)))
			require.Zero(t, e.auditCount(id))
		})
	}
}

func TestLinksFollowItemCode_LockedProduct(t *testing.T) {
	e := newLFEnv(t)
	id, _ := e.product("OLD", "OLD-A-B", "OLD-A")
	_, err := e.db.ExecContext(e.ctx, `UPDATE cost_product_master SET cpm_is_locked = TRUE WHERE cpm_product_sys_id = $1`, id)
	require.NoError(t, err)
	code := "NEW"

	_, err = cppapp.New(e.repo, nil).Upsert(e.ctx, cppapp.UpsertCommand{ProductSysID: id, ParamID: e.ids[lfItem], ValueText: &code, FilledBy: "u"})
	require.ErrorIs(t, err, cpp.ErrProductLocked)
	_, err = e.repo.ApplyBulkOperations(e.ctx, id, []cpp.BulkOp{{Kind: cpp.BulkOpUpsertValue, ParamID: e.ids[lfItem], ValueText: &code}}, "u", false)
	require.ErrorIs(t, err, cpp.ErrProductLocked)
	require.Equal(t, [3]string{"OLD", "OLD-A-B", "OLD-A"}, e.values(id))
}

// The audit insert is the last statement, so failing it proves the item code
// and the links roll back together.
func TestLinksFollowItemCode_RollsBackTogether(t *testing.T) {
	e := newLFEnv(t)
	_, err := e.db.ExecContext(e.ctx, `
		CREATE OR REPLACE FUNCTION lf_test_fail() RETURNS trigger LANGUAGE plpgsql AS $f$ BEGIN RAISE EXCEPTION 'forced'; END $f$;
		CREATE OR REPLACE TRIGGER lf_test_fail BEFORE INSERT ON cost_audit_log
			FOR EACH ROW WHEN (NEW.cal_user_id = '`+lfFail+`') EXECUTE FUNCTION lf_test_fail()`)
	require.NoError(t, err)
	defer func() {
		_, derr := e.db.ExecContext(e.ctx, `DROP TRIGGER lf_test_fail ON cost_audit_log; DROP FUNCTION lf_test_fail()`)
		require.NoError(t, derr)
	}()
	code := "NEW"
	staging := postgres.NewCostImportStagingRepository(e.db)

	for name, write := range map[string]func(id int64, legacy string) error{
		"single": func(id int64, _ string) error {
			return e.repo.Upsert(e.ctx, &cpp.Value{ProductSysID: id, ParamID: e.ids[lfItem], ValueText: &code, FilledBy: lfFail})
		},
		"bulk": func(id int64, _ string) error {
			_, err := e.repo.ApplyBulkOperations(e.ctx, id, []cpp.BulkOp{{Kind: cpp.BulkOpUpsertValue, ParamID: e.ids[lfItem], ValueText: &code}}, lfFail, false)
			return err
		},
		"mass import": func(_ int64, legacy string) error {
			jobID := time.Now().UnixNano()
			defer func() { require.NoError(t, staging.CleanupStaging(e.ctx, jobID)) }()
			_, err := staging.CopyStagingProductParameter(e.ctx, jobID, staticProducer([][]string{{legacy, lfItem, "TEXT", "", code, ""}}))
			require.NoError(t, err)
			_, err = staging.ResolveLayer2Params(e.ctx, jobID, lfFail)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			id, legacy := e.product("OLD", "OLD-A-B", "OLD-A")
			require.ErrorContains(t, write(id, legacy), "forced")
			require.Equal(t, [3]string{"OLD", "OLD-A-B", "OLD-A"}, e.values(id))
		})
	}
}
