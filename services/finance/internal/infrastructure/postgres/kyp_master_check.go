package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/lib/pq"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

// Queries that find which of the given values ($1, text[]) are usable references: FKs alone
// accept a soft-deleted machine and an inactive master code, so SaveDraft checks them in its own
// transaction (KD-08). Each query returns the input values that pass, so one round trip covers
// every reference to the same table.
const (
	kypActiveClassificationSQL = `SELECT v FROM unnest($1::text[]) AS v WHERE EXISTS (SELECT 1 FROM kyp_classification WHERE code = v AND is_active = TRUE)`
	kypActiveMaterialTypeSQL   = `SELECT v FROM unnest($1::text[]) AS v WHERE EXISTS (SELECT 1 FROM kyp_material_type WHERE code = v AND is_active = TRUE)`
	kypActiveProcessTypeSQL    = `SELECT v FROM unnest($1::text[]) AS v WHERE EXISTS (SELECT 1 FROM kyp_process_type WHERE code = v AND is_active = TRUE)`
	kypLiveMachineSQL          = `SELECT v FROM unnest($1::text[]) AS v WHERE EXISTS (SELECT 1 FROM mst_machine WHERE mc_id = v::uuid AND deleted_at IS NULL)`
)

// masterRef is one master reference of a document: the field name for the error, the check
// query and the value.
type masterRef struct {
	field string
	query string
	value string
}

// kypMasterRefs lists the distinct master references of c, in a stable order. An empty
// classification is allowed (the column is nullable).
func kypMasterRefs(c kyp.Content) []masterRef {
	var refs []masterRef
	seen := make(map[masterRef]struct{})
	add := func(field, query, value string) {
		ref := masterRef{field: field, query: query, value: value}
		if _, dup := seen[ref]; dup {
			return
		}
		seen[ref] = struct{}{}
		refs = append(refs, ref)
	}
	if c.Header.ClassificationCode != "" {
		add("classification_code", kypActiveClassificationSQL, c.Header.ClassificationCode)
	}
	for _, m := range c.Materials {
		add("material_type_code", kypActiveMaterialTypeSQL, m.MaterialTypeCode)
	}
	for _, s := range c.Steps {
		add("process_type_code", kypActiveProcessTypeSQL, s.ProcessTypeCode)
		for _, m := range s.Machines {
			add("machine_id", kypLiveMachineSQL, m.MachineID)
		}
	}
	return refs
}

// checkMasterRefs returns ErrUnknownMasterCode naming the first field (in kypMasterRefs order)
// whose master is missing, inactive or (for machines) soft-deleted. It runs one query per
// master table, not one per reference.
func checkMasterRefs(ctx context.Context, tx *sql.Tx, c kyp.Content) error {
	refs := kypMasterRefs(c)
	valuesByQuery := make(map[string][]string)
	for _, ref := range refs {
		valuesByQuery[ref.query] = append(valuesByQuery[ref.query], ref.value)
	}
	available := make(map[string]map[string]struct{}, len(valuesByQuery))
	for query, values := range valuesByQuery {
		found, err := queryAvailableRefs(ctx, tx, query, values)
		if err != nil {
			return err
		}
		available[query] = found
	}
	for _, ref := range refs {
		if _, ok := available[ref.query][ref.value]; !ok {
			return fmt.Errorf("%w: %s %q is not available", kyp.ErrUnknownMasterCode, ref.field, ref.value)
		}
	}
	return nil
}

// queryAvailableRefs runs one availability query and returns the values it accepted.
func queryAvailableRefs(ctx context.Context, tx *sql.Tx, query string, values []string) (map[string]struct{}, error) {
	rows, err := tx.QueryContext(ctx, query, pq.Array(values))
	if err != nil {
		return nil, fmt.Errorf("check kyp master refs: %w", err)
	}
	defer closeRows(rows)
	found := make(map[string]struct{}, len(values))
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("scan kyp master ref: %w", err)
		}
		found[v] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate kyp master refs: %w", err)
	}
	return found, nil
}
