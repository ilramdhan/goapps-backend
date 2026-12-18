package isolation

import (
	"testing"
)

// T165 (review PR #283 1.3, PAY-018, D-105): payroll_etl still loads the legacy rule set (id 1) into pyr_rule_set and
// pyr_static_value, so it keeps INSERT there (plus UPDATE on pyr_static_value for the upsert), but RLS confines the
// writes to rule set 1. A newer rule set (v2, e.g. TER/PTKP tables) can no longer be changed by the ETL login.
// T178 (D-105 (4)): the ETL only does INSERT ... ON CONFLICT DO NOTHING on pyr_rule_set, so UPDATE there is revoked
// (it could otherwise retire v1). Readers still see every rule set.
func TestT165_EtlCannotWriteRuleSetV2(t *testing.T) {
	t.Cleanup(func() {
		for _, q := range []string{
			`DELETE FROM payroll.pyr_static_value WHERE psv_vs_code = 'T165'`,
			`DELETE FROM payroll.pyr_rule_set WHERE prs_id IN (1652, 1653)`,
		} {
			if _, err := ownDB.Exec(q); err != nil {
				t.Errorf("cleanup %s: %v", q, err)
			}
		}
	})
	for _, q := range []string{
		`INSERT INTO payroll.pyr_rule_set (prs_id, prs_name, prs_effective_from) VALUES (1652, 't165 v2', 209901)`,
	} {
		if _, err := ownDB.Exec(q); err != nil {
			t.Fatalf("fixture %s: %v", q[:min(40, len(q))], err)
		}
	}
	rows := func(what, q string, want int64) {
		t.Helper()
		res, err := etlDB.Exec(q)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if n, _ := res.RowsAffected(); n != want { //nolint:errcheck // pgx always reports RowsAffected
			t.Fatalf("%s: %d rows, want %d", what, n, want)
		}
	}
	// Rule set 1 is loaded by the ETL itself: INSERT ... ON CONFLICT DO NOTHING (etl/input.go) still works, whether or not
	// the row already exists (owner-made or ETL-made, so the test does not depend on which fixture ran first).
	if _, err := etlDB.Exec(`INSERT INTO payroll.pyr_rule_set (prs_id, prs_name, prs_effective_from) VALUES (1, 'v1', 202601) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatalf("etl insert rule set 1: %v", err)
	}
	if _, err := ownDB.Exec(`INSERT INTO payroll.pyr_static_value (psv_rule_set_id, psv_vs_code, psv_code, psv_field_01) VALUES
	   (1652, 'T165', 'TK', '0.05'), (1, 'T165', 'TK', '0.05')`); err != nil {
		t.Fatalf("fixture static values: %v", err)
	}
	// v2: UPDATE matches nothing (USING), INSERT is rejected (WITH CHECK), DELETE has no grant.
	rows("upd v2 static value", `UPDATE payroll.pyr_static_value SET psv_field_01 = '0.99' WHERE psv_rule_set_id = 1652 AND psv_vs_code = 'T165'`, 0)
	for what, q := range map[string]string{
		"ins v2 static value": `INSERT INTO payroll.pyr_static_value (psv_rule_set_id, psv_vs_code, psv_code) VALUES (1652, 'T165', 'K1')`,
		"ins v3 rule set":     `INSERT INTO payroll.pyr_rule_set (prs_id, prs_name, prs_effective_from) VALUES (1653, 't165 v3', 209901)`,
		"move v1 row to v2":   `UPDATE payroll.pyr_static_value SET psv_rule_set_id = 1652, psv_code = 'K2' WHERE psv_rule_set_id = 1 AND psv_vs_code = 'T165'`,
		"renumber v1":         `UPDATE payroll.pyr_rule_set SET prs_id = 1653 WHERE prs_id = 1`,
		"upd v1 rule set":     `UPDATE payroll.pyr_rule_set SET prs_status = 'RETIRED' WHERE prs_id = 1`,
		"upd v2 rule set":     `UPDATE payroll.pyr_rule_set SET prs_status = 'ACTIVE' WHERE prs_id = 1652`,
		"del static value":    `DELETE FROM payroll.pyr_static_value WHERE psv_vs_code = 'T165'`,
		"del rule set":        `DELETE FROM payroll.pyr_rule_set WHERE prs_id = 1652`,
	} {
		_, err := etlDB.Exec(q)
		expectDenied(t, what, err)
	}
	var v2 string
	if err := ownDB.QueryRow(`SELECT psv_field_01 FROM payroll.pyr_static_value WHERE psv_rule_set_id = 1652 AND psv_vs_code = 'T165'`).Scan(&v2); err != nil || v2 != "0.05" {
		t.Fatalf("v2 static value = %q (%v), want unchanged 0.05", v2, err)
	}
	// The legacy rule set still loads (the full ETL path is covered by tests/etl).
	rows("upd v1 static value", `UPDATE payroll.pyr_static_value SET psv_field_01 = '0.06' WHERE psv_rule_set_id = 1 AND psv_vs_code = 'T165'`, 1)
	rows("ins v1 static value", `INSERT INTO payroll.pyr_static_value (psv_rule_set_id, psv_vs_code, psv_code) VALUES (1, 'T165', 'K1')`, 1)
	// Readers see every rule set: ETL (ON CONFLICT), app (loader, TaxStatusKnown) and the recon role.
	var n int
	if err := etlDB.QueryRow(`SELECT count(*) FROM payroll.pyr_static_value WHERE psv_vs_code = 'T165'`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("etl sees %d T165 static values (%v), want 3", n, err)
	}
	ro := openAs(t, "payroll_recon", "payroll_recon123", "payroll_db")
	if got := roCount(t, ro, "-", `SELECT count(*) FROM payroll.pyr_rule_set WHERE prs_id = 1652`); got != 1 {
		t.Fatalf("ro sees %d v2 rule sets, want 1", got)
	}
	got := queryStrings(t, ctxFor(t, userNone), `SELECT psv_code FROM payroll.pyr_static_value WHERE psv_rule_set_id = 1652 AND psv_vs_code = 'T165'`)
	if len(got) != 1 {
		t.Fatalf("app (no scope) sees %v v2 static values, want 1 (global reference table)", got)
	}
}
