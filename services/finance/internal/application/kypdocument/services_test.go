package kypdocument_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/kypdocument"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/customer"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp/kypfixture"
)

var errDB = errors.New("db down")

// repoStub records the calls of kyp.DocumentRepository.
type repoStub struct {
	createErr, getRevErr, saveErr, listErr error
	releaseErr, newRevErr, dupErr, delErr  error
	delHeadGone                            bool
	lifecycle                              string // last lifecycle call with its arguments
	dupSrcRev                              *int32
	createdName                            string
	createdHeader                          kyp.Header
	saved                                  *kyp.Content
	filter                                 kyp.DocumentFilter
}

func (r *repoStub) Create(_ context.Context, name string, h kyp.Header, _ string) (*kyp.Document, error) {
	if r.createErr != nil {
		return nil, r.createErr
	}
	r.createdName, r.createdHeader = name, h
	return &kyp.Document{ID: 7, Name: name}, nil
}

func (r *repoStub) List(_ context.Context, f kyp.DocumentFilter) ([]*kyp.Document, int64, error) {
	if r.listErr != nil {
		return nil, 0, r.listErr
	}
	r.filter = f
	return []*kyp.Document{{ID: 1}}, 1, nil
}

func (r *repoStub) Get(context.Context, int64) (*kyp.Document, []kyp.RevisionSummary, error) {
	return &kyp.Document{ID: 7}, []kyp.RevisionSummary{{RevNo: 0}}, nil
}

func (r *repoStub) GetRevision(_ context.Context, kypID int64, revNo int32) (*kyp.Revision, error) {
	if r.getRevErr != nil {
		return nil, r.getRevErr
	}
	return &kyp.Revision{KypID: kypID, RevNo: revNo, Status: kyp.StatusDraft}, nil
}

func (r *repoStub) SaveDraft(_ context.Context, kypID int64, revNo int32, c kyp.Content, _ string) (*kyp.Revision, error) {
	if r.saveErr != nil {
		return nil, r.saveErr
	}
	r.saved = &c
	return &kyp.Revision{KypID: kypID, RevNo: revNo, Header: c.Header, Steps: c.Steps}, nil
}

type customerStub struct {
	c   *customer.Customer
	err error
}

func (s customerStub) GetByCode(context.Context, string) (*customer.Customer, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.c == nil {
		return nil, customer.ErrNotFound
	}
	return s.c, nil
}

func activeCustomer(active bool) *customer.Customer {
	return customer.Reconstruct(customer.ReconstructParams{ID: 1, Code: "C001", Name: "BROTHER INDUSTRIES", IsActive: active})
}

func TestService_List_NormalizesFilter(t *testing.T) {
	repo := &repoStub{}
	r, err := kypdocument.NewService(repo, nil).List(context.Background(), kyp.DocumentFilter{PageSize: 1000, ClassificationCode: " dopedyed "})
	require.NoError(t, err)
	assert.Equal(t, int64(1), r.Total)
	assert.Equal(t, 1, repo.filter.Page)
	assert.Equal(t, 100, repo.filter.PageSize)
	assert.Equal(t, "DOPEDYED", repo.filter.ClassificationCode)

	_, err = kypdocument.NewService(&repoStub{listErr: errDB}, nil).List(context.Background(), kyp.DocumentFilter{})
	assert.ErrorIs(t, err, errDB)
}

func TestService_GetAndGetRevision(t *testing.T) {
	svc := kypdocument.NewService(&repoStub{}, nil)
	d, revs, err := svc.Get(context.Background(), 7)
	require.NoError(t, err)
	assert.Equal(t, int64(7), d.ID)
	assert.Len(t, revs, 1)
	rev, err := svc.GetRevision(context.Background(), 7, 2)
	require.NoError(t, err)
	assert.Equal(t, int32(2), rev.RevNo)
}

func TestService_Create(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name      string
		repo      *repoStub
		cust      kypdocument.CustomerReader
		kypName   string
		header    kyp.Header
		actor     string
		wantErr   error
		wantCust  string
		wantClass string
	}{
		{"ok, free-text customer", &repoStub{}, nil, " HELIOS-2 ", kyp.Header{ClassificationCode: "dopedyed", CustomerName: " typed "},
			"rnd", nil, "typed", "DOPEDYED"},
		{"ok, master customer snapshot", &repoStub{}, customerStub{c: activeCustomer(true)}, "STAGE",
			kyp.Header{CustomerCode: "c001", CustomerName: "ignored"}, "rnd", nil, "BROTHER INDUSTRIES", ""},
		{"empty name", &repoStub{}, nil, " ", kyp.Header{}, "rnd", kyp.ErrInvalidKypName, "", ""},
		{"no actor", &repoStub{}, nil, "X", kyp.Header{}, "", kyp.ErrEmptyActor, "", ""},
		{"bad date", &repoStub{}, nil, "X", kyp.Header{DevelopmentDate: "02-11-2026"}, "rnd", kyp.ErrInvalidContent, "", ""},
		{"unknown customer", &repoStub{}, customerStub{}, "X", kyp.Header{CustomerCode: "NOPE"}, "rnd", kyp.ErrUnknownMasterCode, "", ""},
		{"inactive customer", &repoStub{}, customerStub{c: activeCustomer(false)}, "X", kyp.Header{CustomerCode: "C001"}, "rnd",
			kyp.ErrUnknownMasterCode, "", ""},
		{"customer master missing", &repoStub{}, nil, "X", kyp.Header{CustomerCode: "C001"}, "rnd", kyp.ErrUnknownMasterCode, "", ""},
		{"customer lookup fails", &repoStub{}, customerStub{err: errDB}, "X", kyp.Header{CustomerCode: "C001"}, "rnd", errDB, "", ""},
		{"duplicate name", &repoStub{createErr: kyp.ErrKypNameExists}, nil, "X", kyp.Header{}, "rnd", kyp.ErrKypNameExists, "", ""},
		{"read-back fails", &repoStub{getRevErr: errDB}, nil, "X", kyp.Header{}, "rnd", errDB, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, rev, err := kypdocument.NewService(tt.repo, tt.cust).Create(ctx, tt.kypName, tt.header, tt.actor)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, int64(7), d.ID)
			assert.Equal(t, kyp.StatusDraft, rev.Status)
			assert.Equal(t, tt.wantCust, tt.repo.createdHeader.CustomerName)
			assert.Equal(t, tt.wantClass, tt.repo.createdHeader.ClassificationCode)
		})
	}
}

func TestService_SaveRevision(t *testing.T) {
	ctx := context.Background()

	repo := &repoStub{}
	rev, err := kypdocument.NewService(repo, nil).SaveRevision(ctx, 7, 0, kypfixture.Stage(), "rnd")
	require.NoError(t, err)
	require.NotNil(t, repo.saved, "valid content reaches the repository")
	assert.Len(t, rev.Steps, 5)
	assert.Equal(t, "BROTHER", rev.Header.CustomerName)

	repo = &repoStub{}
	c := kypfixture.Helios2()
	c.Header.CustomerCode = "C001"
	rev, err = kypdocument.NewService(repo, customerStub{c: activeCustomer(true)}).SaveRevision(ctx, 7, 0, c, "rnd")
	require.NoError(t, err)
	assert.Equal(t, "BROTHER INDUSTRIES", rev.Header.CustomerName)

	cyclic := kypfixture.Helios2()
	cyclic.Steps[0].Inputs = append(cyclic.Steps[0].Inputs, kyp.StepInput{SourceType: kyp.SourceStep, SourceRef: "C", Ends: 1})
	repo = &repoStub{}
	_, err = kypdocument.NewService(repo, nil).SaveRevision(ctx, 7, 0, cyclic, "rnd")
	assert.ErrorIs(t, err, kyp.ErrCycle)
	assert.Nil(t, repo.saved, "invalid content never reaches the repository")

	_, err = kypdocument.NewService(&repoStub{}, nil).SaveRevision(ctx, 7, 0, kypfixture.Liza(), "")
	assert.ErrorIs(t, err, kyp.ErrEmptyActor)

	c = kypfixture.Liza()
	c.Header.CustomerCode = "NOPE"
	_, err = kypdocument.NewService(&repoStub{}, customerStub{}).SaveRevision(ctx, 7, 0, c, "rnd")
	assert.ErrorIs(t, err, kyp.ErrUnknownMasterCode)

	_, err = kypdocument.NewService(&repoStub{saveErr: kyp.ErrRevisionNotDraft}, nil).SaveRevision(ctx, 7, 0, kypfixture.Liza(), "rnd")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotDraft)
}

func (r *repoStub) Release(_ context.Context, kypID int64, revNo int32, actor string) (*kyp.Revision, error) {
	r.lifecycle = fmt.Sprintf("release %d/%d by %s", kypID, revNo, actor)
	if r.releaseErr != nil {
		return nil, r.releaseErr
	}
	return &kyp.Revision{KypID: kypID, RevNo: revNo, Status: kyp.StatusReleased, ReleasedBy: actor}, nil
}

func (r *repoStub) CreateRevision(_ context.Context, kypID int64, actor string) (*kyp.Revision, error) {
	r.lifecycle = fmt.Sprintf("create-revision %d by %s", kypID, actor)
	if r.newRevErr != nil {
		return nil, r.newRevErr
	}
	return &kyp.Revision{KypID: kypID, RevNo: 1, Status: kyp.StatusDraft}, nil
}

func (r *repoStub) Duplicate(_ context.Context, srcKypID int64, srcRevNo *int32, newName, note, actor string) (*kyp.Document, error) {
	r.lifecycle = fmt.Sprintf("duplicate %d as %q note %q by %s", srcKypID, newName, note, actor)
	r.dupSrcRev = srcRevNo
	if r.dupErr != nil {
		return nil, r.dupErr
	}
	return &kyp.Document{ID: 9, Name: newName}, nil
}

func (r *repoStub) DeleteDraft(_ context.Context, kypID int64, revNo int32, actor string) (bool, error) {
	r.lifecycle = fmt.Sprintf("delete %d/%d by %s", kypID, revNo, actor)
	return r.delHeadGone, r.delErr
}

func TestService_Release(t *testing.T) {
	ctx := context.Background()
	repo := &repoStub{}
	rev, err := kypdocument.NewService(repo, nil).Release(ctx, 7, 2, "rnd")
	require.NoError(t, err)
	assert.Equal(t, kyp.StatusReleased, rev.Status)
	assert.Equal(t, "release 7/2 by rnd", repo.lifecycle)

	repo = &repoStub{}
	_, err = kypdocument.NewService(repo, nil).Release(ctx, 7, 2, " ")
	assert.ErrorIs(t, err, kyp.ErrEmptyActor)
	assert.Empty(t, repo.lifecycle, "no actor: the repository is not reached")

	_, err = kypdocument.NewService(&repoStub{releaseErr: kyp.ErrEmptyRevision}, nil).Release(ctx, 7, 0, "rnd")
	assert.ErrorIs(t, err, kyp.ErrEmptyRevision)
}

func TestService_CreateRevision(t *testing.T) {
	ctx := context.Background()
	repo := &repoStub{}
	rev, err := kypdocument.NewService(repo, nil).CreateRevision(ctx, 7, "rnd")
	require.NoError(t, err)
	assert.Equal(t, kyp.StatusDraft, rev.Status)
	assert.Equal(t, "create-revision 7 by rnd", repo.lifecycle)

	_, err = kypdocument.NewService(&repoStub{}, nil).CreateRevision(ctx, 7, "")
	assert.ErrorIs(t, err, kyp.ErrEmptyActor)
	_, err = kypdocument.NewService(&repoStub{newRevErr: kyp.ErrDraftExists}, nil).CreateRevision(ctx, 7, "rnd")
	assert.ErrorIs(t, err, kyp.ErrDraftExists)
}

func TestService_Duplicate(t *testing.T) {
	ctx := context.Background()
	rev3 := int32(3)
	long := strings.Repeat("x", kyp.MaxDuplicateNoteLen+1)
	tests := []struct {
		name     string
		repo     *repoStub
		newName  string
		note     string
		actor    string
		src      *int32
		wantErr  error
		wantCall string
	}{
		{"ok, defaults", &repoStub{}, " HELIOS-3 ", " from 2 ", "rnd", nil, nil, `duplicate 7 as "HELIOS-3" note "from 2" by rnd`},
		{"ok, explicit revision", &repoStub{}, "H4", "", "rnd", &rev3, nil, `duplicate 7 as "H4" note "" by rnd`},
		{"empty name", &repoStub{}, " ", "", "rnd", nil, kyp.ErrInvalidKypName, ""},
		{"note too long", &repoStub{}, "H5", long, "rnd", nil, kyp.ErrInvalidContent, ""},
		{"no actor", &repoStub{}, "H6", "", "", nil, kyp.ErrEmptyActor, ""},
		{"name taken", &repoStub{dupErr: kyp.ErrKypNameExists}, "H7", "", "rnd", nil, kyp.ErrKypNameExists, `duplicate 7 as "H7" note "" by rnd`},
		{"read-back fails", &repoStub{getRevErr: errDB}, "H8", "", "rnd", nil, errDB, `duplicate 7 as "H8" note "" by rnd`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, rev, err := kypdocument.NewService(tt.repo, nil).Duplicate(ctx, 7, tt.src, tt.newName, tt.note, tt.actor)
			assert.Equal(t, tt.wantCall, tt.repo.lifecycle)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, int64(9), d.ID)
			assert.Equal(t, int64(9), rev.KypID)
			assert.Equal(t, int32(0), rev.RevNo)
			assert.Equal(t, tt.src, tt.repo.dupSrcRev)
		})
	}
}

func TestService_DeleteDraft(t *testing.T) {
	ctx := context.Background()
	repo := &repoStub{delHeadGone: true}
	gone, err := kypdocument.NewService(repo, nil).DeleteDraft(ctx, 7, 0, "rnd")
	require.NoError(t, err)
	assert.True(t, gone)
	assert.Equal(t, "delete 7/0 by rnd", repo.lifecycle)

	_, err = kypdocument.NewService(&repoStub{}, nil).DeleteDraft(ctx, 7, 0, "")
	assert.ErrorIs(t, err, kyp.ErrEmptyActor)
	_, err = kypdocument.NewService(&repoStub{delErr: kyp.ErrRevisionNotDraft}, nil).DeleteDraft(ctx, 7, 0, "rnd")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotDraft)
}
