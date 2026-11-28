package mbhead_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbhead"
	mbheaddomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/mbhead"
)

func importFile(t *testing.T, costing string, shade ...string) []byte {
	t.Helper()
	f := excelize.NewFile()
	sh := f.GetSheetName(0)
	for c, v := range []string{"MB Costing", "Mgt Name", "Dev Code", "Shade Code", "Shade Name", "Cross Section", "Lusture Code", "Denier", "Filament", "Dozing", "Is Bought Out"} {
		cell, _ := excelize.CoordinatesToCellName(c+1, 1)
		require.NoError(t, f.SetCellValue(sh, cell, v))
	}
	require.NoError(t, f.SetCellValue(sh, "A2", costing))
	if len(shade) == 2 {
		require.NoError(t, f.SetCellValue(sh, "D2", shade[0]))
		require.NoError(t, f.SetCellValue(sh, "E2", shade[1]))
	}
	buf, err := f.WriteToBuffer()
	require.NoError(t, err)
	return buf.Bytes()
}

func newHead(t *testing.T, name string, active bool) *mbheaddomain.Entity {
	t.Helper()
	e, err := mbheaddomain.New(mbheaddomain.NewParams{MBCosting: name, CreatedBy: "u"})
	require.NoError(t, err)
	if !active {
		require.NoError(t, e.Update(mbheaddomain.UpdateInput{IsActive: new(bool)}, "u"))
	}
	return e
}

func runImport(t *testing.T, repo *MockRepository, name string, shade ...string) *mbhead.ImportResult {
	t.Helper()
	res, err := mbhead.NewImportHandler(repo).Handle(context.Background(), mbhead.ImportCommand{
		FileContent: importFile(t, name, shade...), FileName: "x.xlsx", DuplicateAction: "update", CreatedBy: "u",
	})
	require.NoError(t, err)
	return res
}

func TestImport_TwoActiveSameName_RowFailsAndNothingWritten(t *testing.T) {
	repo := new(MockRepository)
	repo.On("ListLiveByMBCosting", mock.Anything, "DUP").Return([]*mbheaddomain.Entity{newHead(t, "DUP", true), newHead(t, "DUP", true)}, nil)

	res := runImport(t, repo, "DUP")
	require.EqualValues(t, 1, res.FailedCount)
	require.Len(t, res.Errors, 1)
	require.Contains(t, res.Errors[0].Message, "matches 2 heads")
	repo.AssertNotCalled(t, "Update", mock.Anything, mock.Anything)
	repo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
}

func TestImport_OneActiveOneInactive_UpdatesActive(t *testing.T) {
	repo := new(MockRepository)
	active, inactive := newHead(t, "PAIR", true), newHead(t, "PAIR", false)
	repo.On("ListLiveByMBCosting", mock.Anything, "PAIR").Return([]*mbheaddomain.Entity{inactive, active}, nil)
	repo.On("Update", mock.Anything, active).Return(nil)

	res := runImport(t, repo, "PAIR")
	require.EqualValues(t, 1, res.SuccessCount, "%+v", res.Errors)
}

func TestImport_UniqueName_StillUpdates(t *testing.T) {
	repo := new(MockRepository)
	e := newHead(t, "ONE", true)
	repo.On("ListLiveByMBCosting", mock.Anything, "ONE").Return([]*mbheaddomain.Entity{e}, nil)
	repo.On("Update", mock.Anything, mock.Anything).Return(nil)

	res := runImport(t, repo, "ONE")
	require.EqualValues(t, 1, res.SuccessCount, "%+v", res.Errors)
}

func withShade(t *testing.T, e *mbheaddomain.Entity, code, name string) *mbheaddomain.Entity {
	t.Helper()
	require.NoError(t, e.Update(mbheaddomain.UpdateInput{ShadeCode: &code, ShadeName: &name}, "u"))
	return e
}

func TestImport_PairShadeMatchesNeither_RowFailsNoOverwrite(t *testing.T) {
	repo := new(MockRepository)
	active := withShade(t, newHead(t, "PAIR", true), "5629-01", "LORIENT BL")
	inactive := newHead(t, "PAIR", false)
	repo.On("ListLiveByMBCosting", mock.Anything, "PAIR").Return([]*mbheaddomain.Entity{inactive, active}, nil)

	res := runImport(t, repo, "PAIR", "5629-02", "LORIENT BL2")
	require.EqualValues(t, 1, res.FailedCount)
	require.Len(t, res.Errors, 1)
	require.Contains(t, res.Errors[0].Message, "shade")
	require.Equal(t, "5629-01", active.ShadeCode())
	repo.AssertNotCalled(t, "Update", mock.Anything, mock.Anything)
}

func TestImport_PairShadeMatchesOne_UpdatesThatHead(t *testing.T) {
	repo := new(MockRepository)
	active := withShade(t, newHead(t, "PAIR", true), "5629-01", "LORIENT BL")
	other := withShade(t, newHead(t, "PAIR", false), "5629-02", "X")
	repo.On("ListLiveByMBCosting", mock.Anything, "PAIR").Return([]*mbheaddomain.Entity{active, other}, nil)
	repo.On("Update", mock.Anything, other).Return(nil)

	res := runImport(t, repo, "PAIR", "5629-02", "X")
	require.EqualValues(t, 1, res.SuccessCount, "%+v", res.Errors)
}

func TestImport_SingleHead_ShadeDiffers_StillUpdates(t *testing.T) {
	repo := new(MockRepository)
	e := withShade(t, newHead(t, "ONE", true), "A", "B")
	repo.On("ListLiveByMBCosting", mock.Anything, "ONE").Return([]*mbheaddomain.Entity{e}, nil)
	repo.On("Update", mock.Anything, mock.Anything).Return(nil)

	res := runImport(t, repo, "ONE", "Z", "Z")
	require.EqualValues(t, 1, res.SuccessCount, "%+v", res.Errors)
}
