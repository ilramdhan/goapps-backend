package main

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbsourceautofill"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbsource"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

type fakeStore struct {
	targets []mbsourceautofill.Target
	info    map[int64]postgres.ProductInfo
	applied []int64
	reverts []postgres.ForceChange
	drift   bool
}

func (f *fakeStore) AllRelinkShades(context.Context) ([]string, error) { return []string{"A"}, nil }
func (f *fakeStore) ListTargetsByShades(context.Context, []string) ([]mbsourceautofill.Target, error) {
	return f.targets, nil
}
func (f *fakeStore) RelinkProductInfo(context.Context, []int64) (map[int64]postgres.ProductInfo, error) {
	return f.info, nil
}
func (f *fakeStore) LockShades(context.Context, []string) (func(), error) { return func() {}, nil }
func (f *fakeStore) ApplyForceTaggedDetailed(_ context.Context, _ mbsourceautofill.ParamSet, p mbsourceautofill.Plan, tag, _ string) ([]postgres.ForceChange, error) {
	f.applied = append(f.applied, p.ProductSysID)
	txt := "OLD"
	return []postgres.ForceChange{{CppValueID: 7, ProductSysID: p.ProductSysID, ParamCode: "MB_SP_CODE", OldExisted: true,
		OldText: &txt, OldFilledBy: "manual", NewText: &p.Resolution.SPCode, NewSpinID: p.Resolution.SpinID}}, nil
}
func (f *fakeStore) RevertForceChange(_ context.Context, c postgres.ForceChange, _ string) (bool, error) {
	f.reverts = append(f.reverts, c)
	return !f.drift, nil
}

type fakeResolver map[int64]mbsource.Resolution

func (r fakeResolver) ResolveTargets(context.Context, []mbsource.Target) (map[int64]mbsource.Resolution, error) {
	return r, nil
}

func TestPlanClassificationAndCSVRoundTrip(t *testing.T) {
	dead, live, fg := uuid.New(), uuid.New(), uuid.New()
	st := &fakeStore{
		targets: []mbsourceautofill.Target{
			{ProductSysID: 1, Shade: "A", CurrentSpinID: &dead},                    // dead + resolution -> RELINK
			{ProductSysID: 2, Shade: "A", CurrentSpinID: &live, CurrentLive: true}, // live, shade-only -> NOT_NEEDED
			{ProductSysID: 3, Shade: "A", CurrentSpinID: &live, CurrentLive: true}, // live, FG better -> RELINK
			{ProductSysID: 4, Shade: "A", CurrentSpinID: &dead},                    // no resolution -> NONE
		},
		info: map[int64]postgres.ProductInfo{1: {Code: "P1"}, 2: {Code: "P2"}, 3: {Code: "P3"}, 4: {Code: "P4"}},
	}
	rs := fakeResolver{
		1: {SPCode: "O1", Source: mbsource.SourceMBSpin, SpinID: &fg},
		2: {SPCode: "O2", Source: mbsource.SourceMBSpin, SpinID: &fg},
		3: {SPCode: "O3", Source: mbsource.SourceMBSpinFg, SpinID: &fg},
	}
	rows, err := buildPlan(context.Background(), st, rs, nil)
	require.NoError(t, err)
	var got []string
	for _, r := range rows {
		got = append(got, r.Action)
	}
	assert.Equal(t, []string{actionRelink, actionNotNeeded, actionRelink, actionNone}, got)

	var buf bytes.Buffer
	require.NoError(t, writePlanCSV(&buf, rows))
	back, err := readPlanCSV(&buf)
	require.NoError(t, err)
	assert.Equal(t, rows, back)
}

func TestApplyDryRunCommitDriftAndRevert(t *testing.T) {
	dead, fg := uuid.New(), uuid.New()
	st := &fakeStore{info: map[int64]postgres.ProductInfo{1: {Code: "P1", SpinID: &dead}, 2: {Code: "P2", SpinID: &fg}}}
	rs := fakeResolver{
		1: {SPCode: "O1", Source: mbsource.SourceMBSpinFg, SpinID: &fg},
		2: {SPCode: "O1", Source: mbsource.SourceMBSpinFg, SpinID: &fg},
	}
	plan := []planRow{
		{ProductSysID: 1, Shade: "A", CurrentSpin: dead.String(), NewSpin: fg.String(), Action: actionRelink},
		{ProductSysID: 2, Shade: "A", CurrentSpin: dead.String(), NewSpin: fg.String(), Action: actionRelink}, // drifted
		{ProductSysID: 3, Shade: "A", Action: actionNone},
		{ProductSysID: 4, Shade: "A", NewSpin: fg.String(), Action: actionRelink},                      // pointer-less, still pointer-less
		{ProductSysID: 5, Shade: "A", NewSpin: fg.String(), CurrentOrion: "OLD", Action: actionRelink}, // text changed -> drift
	}
	st.info[4] = postgres.ProductInfo{Code: "P4"}
	st.info[5] = postgres.ProductInfo{Code: "P5", OrionTxt: "NEW"}
	rs[4] = mbsource.Resolution{SPCode: "O1", Source: mbsource.SourceMBSpinFg, SpinID: &fg}
	rs[5] = rs[4]
	loadPS := func(context.Context) (mbsourceautofill.ParamSet, error) { return mbsourceautofill.ParamSet{}, nil }

	dry, err := applyPlan(context.Background(), st, rs, loadPS, plan, "t", 0, false)
	require.NoError(t, err)
	assert.Equal(t, []string{stDryRun, stDrifted, stDryRun, stDrifted}, []string{dry[0].Status, dry[1].Status, dry[2].Status, dry[3].Status})
	assert.Empty(t, st.applied)

	res, err := applyPlan(context.Background(), st, rs, loadPS, plan, "t", 0, true)
	require.NoError(t, err)
	assert.Equal(t, []int64{1, 4}, st.applied)
	require.Len(t, res, 4)

	var buf bytes.Buffer
	require.NoError(t, writeResultCSV(&buf, res))
	back, err := readResultCSV(io.Reader(&buf))
	require.NoError(t, err)
	assert.Equal(t, res, back)

	rev := revertResults(context.Background(), st, back, "t", true)
	require.Len(t, rev, 2)
	assert.Equal(t, stReverted, rev[0].Status)
	assert.Equal(t, "OLD", *st.reverts[0].OldText)
	assert.Equal(t, fg, *st.reverts[0].NewSpinID)

	st.drift = true
	rev = revertResults(context.Background(), st, back, "t", true)
	assert.Equal(t, stRevSkip, rev[0].Status)
}

func TestParseArgs(t *testing.T) {
	_, err := parseArgs([]string{"apply", "--actor", "x"}, io.Discard)
	assert.Error(t, err)
	o, err := parseArgs([]string{"plan", "--shades", "a, b", "--out-dir", "d"}, io.Discard)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, o.shades)
}
