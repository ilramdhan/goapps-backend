package tqmsamplemaster_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	apptqm "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsamplemaster"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
	"github.com/mutugading/goapps-backend/services/shared/excel"
)

type lookupImportStub struct {
	tqm.LookupRepository
	existing *tqm.Lookup
	got      tqm.Lookup
}

func (s *lookupImportStub) GetByCode(context.Context, tqm.Category, string) (*tqm.Lookup, error) {
	return s.existing, nil
}

func (s *lookupImportStub) UpsertByCode(_ context.Context, l tqm.Lookup) (tqm.UpsertOutcome, error) {
	s.got = l
	return tqm.OutcomeSkipped, nil
}

type supplierImportStub struct {
	tqm.SupplierRepository
	existing *tqm.Supplier
	got      tqm.Supplier
}

func (s *supplierImportStub) GetByCode(context.Context, string) (*tqm.Supplier, error) {
	return s.existing, nil
}

func (s *supplierImportStub) UpsertByCode(_ context.Context, v tqm.Supplier) (tqm.UpsertOutcome, error) {
	s.got = v
	return tqm.OutcomeSkipped, nil
}

func importFile(t *testing.T, headers []string, row excel.ExportRow) []byte {
	t.Helper()
	cols := make([]excel.Column, len(headers))
	for i, h := range headers {
		cols[i] = excel.Column{Header: h}
	}
	data, err := excel.Export("Sheet", cols, []excel.ExportRow{row})
	require.NoError(t, err)
	return data
}

// Re-import with duplicate_action=update must not reactivate a disabled lookup or reset a blank sort order.
func TestLookupImport_UpdateKeepsActiveAndBlankSort(t *testing.T) {
	repo := &lookupImportStub{existing: &tqm.Lookup{ID: 1, Category: tqm.CategorySendReason, Code: "A", Name: "Old", SortOrder: 7, IsActive: false}}
	file := importFile(t, []string{"Category", "Code", "Name", "Sort Order"}, excel.ExportRow{"SEND_REASON", "A", "New", ""})
	res, err := apptqm.NewLookupService(repo).Import(context.Background(),
		apptqm.ImportCommand{FileContent: file, FileName: "x.xlsx", DuplicateAction: apptqm.DupUpdate, Actor: "u"})
	require.NoError(t, err)
	require.Empty(t, res.Errors)
	require.Equal(t, "New", repo.got.Name)
	require.False(t, repo.got.IsActive)
	require.Equal(t, int32(7), repo.got.SortOrder)
}

// Blank Internal/Active cells keep the existing supplier's flags; explicit cells still win.
func TestSupplierImport_BlankFlagsKeepExisting(t *testing.T) {
	repo := &supplierImportStub{existing: &tqm.Supplier{ID: 1, Code: "MGT", Name: "Old", IsInternal: true, IsActive: false}}
	headers := []string{"Code", "Name", "Internal", "Active"}
	cmd := apptqm.ImportCommand{FileName: "x.xlsx", DuplicateAction: apptqm.DupUpdate, Actor: "u"}

	cmd.FileContent = importFile(t, headers, excel.ExportRow{"MGT", "New", "", ""})
	_, err := apptqm.NewSupplierService(repo).Import(context.Background(), cmd)
	require.NoError(t, err)
	require.True(t, repo.got.IsInternal)
	require.False(t, repo.got.IsActive)

	cmd.FileContent = importFile(t, headers, excel.ExportRow{"MGT", "New", "No", "Yes"})
	_, err = apptqm.NewSupplierService(repo).Import(context.Background(), cmd)
	require.NoError(t, err)
	require.False(t, repo.got.IsInternal)
	require.True(t, repo.got.IsActive)
}
