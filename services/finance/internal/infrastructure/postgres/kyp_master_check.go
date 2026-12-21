package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

// Queries that check one master reference is usable: FKs alone accept a soft-deleted machine
// and an inactive master code, so SaveDraft checks them in its own transaction (KD-08).
const (
	kypActiveClassificationSQL = `SELECT EXISTS (SELECT 1 FROM kyp_classification WHERE code = $1 AND is_active = TRUE)`
	kypActiveMaterialTypeSQL   = `SELECT EXISTS (SELECT 1 FROM kyp_material_type WHERE code = $1 AND is_active = TRUE)`
	kypActiveProcessTypeSQL    = `SELECT EXISTS (SELECT 1 FROM kyp_process_type WHERE code = $1 AND is_active = TRUE)`
	kypLiveMachineSQL          = `SELECT EXISTS (SELECT 1 FROM mst_machine WHERE mc_id = $1::uuid AND deleted_at IS NULL)`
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

// checkMasterRefs returns ErrUnknownMasterCode naming the first field whose master is missing,
// inactive or (for machines) soft-deleted.
func checkMasterRefs(ctx context.Context, tx *sql.Tx, c kyp.Content) error {
	for _, ref := range kypMasterRefs(c) {
		var ok bool
		if err := tx.QueryRowContext(ctx, ref.query, ref.value).Scan(&ok); err != nil {
			return fmt.Errorf("check kyp master %s: %w", ref.field, err)
		}
		if !ok {
			return fmt.Errorf("%w: %s %q is not available", kyp.ErrUnknownMasterCode, ref.field, ref.value)
		}
	}
	return nil
}
