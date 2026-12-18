package etl

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/oracle"
	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/postgres"
)

type stubMlrSource struct {
	rows      []oracle.MlrEntryRow
	gotMark   time.Time
	err       error
	callCount int
}

func (s *stubMlrSource) ListMlrEntries(_ context.Context, watermark time.Time) ([]oracle.MlrEntryRow, error) {
	s.callCount++
	s.gotMark = watermark
	return s.rows, s.err
}

type stubMlrRepo struct {
	mark      time.Time
	advanced  *time.Time
	got       []postgres.MlrStagingRow
	upsertErr error
}

func (r *stubMlrRepo) GetWatermark(_ context.Context, _ string) (time.Time, error) {
	return r.mark, nil
}

func (r *stubMlrRepo) AdvanceWatermark(_ context.Context, table string, ts time.Time) error {
	if table != mlrEntryTable {
		return errors.New("wrong watermark key " + table)
	}
	r.advanced = &ts
	return nil
}

func (r *stubMlrRepo) UpsertMlrEntries(_ context.Context, rows []postgres.MlrStagingRow) error {
	if r.upsertErr != nil {
		return r.upsertErr
	}
	r.got = rows
	return nil
}

func TestMlrETLNilSourceNoOp(t *testing.T) {
	repo := &stubMlrRepo{}
	res, err := NewMlrEntryETL(nil, repo, 5).Run(context.Background())
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if res.OracleUp || res.Pulled != 0 || repo.got != nil || repo.advanced != nil {
		t.Errorf("nil source should no-op, got res=%+v", res)
	}
}

func TestMlrETLMapsUpsertsAndAdvancesWithBuffer(t *testing.T) {
	mark := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	t1 := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)
	qty := 2800.0
	soi := int64(991)
	submit := t2
	src := &stubMlrSource{rows: []oracle.MlrEntryRow{
		{SysID: "A", TransNo: "MLR-2026120269", Area: "TXT", Date: t1, MachineNo: "22A", LotNo: "EN5933181",
			SoNo: "LSC-2026005549", SoiSysID: &soi, ItemCode: "PTY0000090", Qty: &qty, Status: "5",
			SubmitMlrAt: &submit, SourceUpdated: t2},
		{SysID: "B", TransNo: "SPG-2026110039", Area: "SPG", Date: t1, MachineNo: "E2", LotNo: "A1F3O41",
			Status: "2", SourceUpdated: t1},
	}}
	repo := &stubMlrRepo{mark: mark}

	res, err := NewMlrEntryETL(src, repo, 15).Run(context.Background())
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if !src.gotMark.Equal(mark) {
		t.Errorf("source got watermark %v, want %v", src.gotMark, mark)
	}
	if !res.OracleUp || res.Pulled != 2 || res.Upserted != 2 {
		t.Fatalf("res = %+v, want OracleUp/2 pulled/2 upserted", res)
	}
	a := repo.got[0]
	if a.SysID != "A" || a.Area != "TXT" || a.LotNo != "EN5933181" || a.SoNo != "LSC-2026005549" ||
		a.ItemCode != "PTY0000090" || a.Status != "5" || *a.Qty != 2800 || *a.SoiSysID != 991 ||
		!a.SubmitMlrAt.Equal(t2) {
		t.Errorf("mapping wrong: %+v", a)
	}
	if b := repo.got[1]; b.Qty != nil || b.SoNo != "" || b.Status != "2" {
		t.Errorf("SPG row without SO should keep nil qty / empty SO: %+v", b)
	}
	want := t2.Add(-15 * time.Minute)
	if repo.advanced == nil || !repo.advanced.Equal(want) {
		t.Errorf("watermark advanced to %v, want max-seen minus buffer %v", repo.advanced, want)
	}
}

func TestMlrETLUpsertFailureKeepsWatermark(t *testing.T) {
	src := &stubMlrSource{rows: []oracle.MlrEntryRow{{SysID: "A", Status: "5", SourceUpdated: time.Now()}}}
	repo := &stubMlrRepo{upsertErr: errors.New("boom")}
	if _, err := NewMlrEntryETL(src, repo, 0).Run(context.Background()); err == nil {
		t.Fatal("expected upsert error")
	}
	if repo.advanced != nil {
		t.Errorf("watermark must not advance after a failed upsert")
	}
}

func TestMlrETLNeverMovesWatermarkBackwards(t *testing.T) {
	// A row barely past the watermark minus a large buffer would rewind the mark;
	// the ETL must keep it where it is instead.
	mark := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	src := &stubMlrSource{rows: []oracle.MlrEntryRow{{SysID: "A", Status: "6", SourceUpdated: mark.Add(time.Minute)}}}
	repo := &stubMlrRepo{mark: mark}
	if _, err := NewMlrEntryETL(src, repo, 15).Run(context.Background()); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if repo.advanced != nil {
		t.Errorf("watermark moved to %v, want unchanged %v", repo.advanced, mark)
	}
}
