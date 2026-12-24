package costroute_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/mutugading/goapps-backend/services/finance/internal/application/costroute"
	costroute "github.com/mutugading/goapps-backend/services/finance/internal/domain/costroute"
)

type saveGraphRepo struct {
	fakeRepo
	saved *costroute.Graph
}

func (r *saveGraphRepo) SaveGraph(_ context.Context, _ int64, g *costroute.Graph, _ string) (*costroute.Graph, error) {
	r.saved = g
	return g, nil
}

func payload(status string) *costroute.Graph {
	return &costroute.Graph{
		Head: &costroute.Head{HeadID: 7, ProductSysID: 1, RoutingStatus: status, Notes: "new note"},
		Seqs: []*costroute.Seq{{ProductSysID: 1, RouteLevel: 1, RouteSeq: 1}},
	}
}

func TestSaveGraph_LockedInDatabaseRejectsStalePayload(t *testing.T) {
	repo := &saveGraphRepo{fakeRepo: fakeRepo{head: headWithStatus(7, costroute.StatusLocked)}}
	_, err := app.NewSaveGraphHandler(repo).Handle(context.Background(), 7, payload(costroute.StatusComplete), "tester")
	require.ErrorIs(t, err, costroute.ErrLocked)
	assert.Nil(t, repo.saved)
}

func TestSaveGraph_KeepsPayloadNotes(t *testing.T) {
	repo := &saveGraphRepo{fakeRepo: fakeRepo{head: headWithStatus(7, costroute.StatusComplete)}}
	_, err := app.NewSaveGraphHandler(repo).Handle(context.Background(), 7, payload(costroute.StatusComplete), "tester")
	require.NoError(t, err)
	assert.Equal(t, "new note", repo.saved.Head.Notes)
}
