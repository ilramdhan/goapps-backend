package postgres

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/shade"
)

// TestDecideUpsertAction_ManualRowNeverOverwritten is the R8 requirement: a row
// a finance user created or edited by hand (source MANUAL) must never be
// overwritten by the Oracle sync.
func TestDecideUpsertAction_ManualRowNeverOverwritten(t *testing.T) {
	got := decideUpsertAction(nil, shade.SourceManual)
	if got != upsertActionSkipManual {
		t.Errorf("expected upsertActionSkipManual for a MANUAL row, got %v", got)
	}
}

func TestDecideUpsertAction_OracleRowIsUpdated(t *testing.T) {
	got := decideUpsertAction(nil, shade.SourceOracle)
	if got != upsertActionUpdate {
		t.Errorf("expected upsertActionUpdate for an ORACLE row, got %v", got)
	}
}

func TestDecideUpsertAction_NoExistingRow_IsInserted(t *testing.T) {
	got := decideUpsertAction(sql.ErrNoRows, "")
	if got != upsertActionInsert {
		t.Errorf("expected upsertActionInsert when no row exists, got %v", got)
	}
}

func TestDecideUpsertAction_LookupError_Propagates(t *testing.T) {
	got := decideUpsertAction(errors.New("connection reset"), "")
	if got != upsertActionLookupFailed {
		t.Errorf("expected upsertActionLookupFailed on a lookup error, got %v", got)
	}
}

// fakeShadeRow mimics database/sql scanning: sql.Scanner dests accept NULL,
// a plain *string dest rejects it (the original "converting NULL to string" bug).
type fakeShadeRow []any

func (f fakeShadeRow) Scan(dest ...any) error {
	for i, d := range dest {
		v := f[i]
		if s, ok := d.(sql.Scanner); ok {
			if err := s.Scan(v); err != nil {
				return err
			}
			continue
		}
		if v == nil {
			return errors.New("converting NULL to string is unsupported")
		}
		switch p := d.(type) {
		case *string:
			*p = v.(string)
		case *bool:
			*p = v.(bool)
		case *int64:
			*p = v.(int64)
		case *time.Time:
			*p = v.(time.Time)
		}
	}
	return nil
}

func shadeRowWithName(name any) fakeShadeRow {
	now := time.Now()
	return fakeShadeRow{
		int64(2408), "1054-01", name, nil,
		true, shade.SourceManual, nil, nil,
		nil, nil, nil,
		now, "system", nil, nil,
		int64(0),
	}
}

func TestScanShadeRow_NullName_ScansAsEmpty(t *testing.T) {
	p, err := scanShadeRow(shadeRowWithName(nil))
	if err != nil {
		t.Fatalf("NULL ces_shade_name must not fail the scan: %v", err)
	}
	if p.Name != "" || p.Code != "1054-01" {
		t.Errorf("got code=%q name=%q, want code=1054-01 name=\"\"", p.Code, p.Name)
	}
}

func TestScanShadeRow_NonNullName_Preserved(t *testing.T) {
	p, err := scanShadeRow(shadeRowWithName("ANNUAL WT"))
	if err != nil {
		t.Fatalf("unexpected scan error: %v", err)
	}
	if p.Name != "ANNUAL WT" {
		t.Errorf("got name=%q, want ANNUAL WT", p.Name)
	}
}
