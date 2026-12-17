package mbsourceautofill_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbsourceautofill"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductparameter"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbsource"
)

type fakeShadeStore struct {
	targets   []mbsourceautofill.Target
	gotShades []string
	result    map[int64]error // nil entry = changed; errUnchanged = unchanged
	tags      []string
}

var errUnchanged = errors.New("unchanged")

func (f *fakeShadeStore) ListTargetsByShades(_ context.Context, shades []string) ([]mbsourceautofill.Target, error) {
	f.gotShades = shades
	return f.targets, nil
}
func (f *fakeShadeStore) LockShades(context.Context, []string) (func(), error) {
	return func() {}, nil
}
func (f *fakeShadeStore) HeadSpinShades(context.Context, uuid.UUID) ([]string, error) {
	return nil, nil
}
func (f *fakeShadeStore) ApplyForceTagged(_ context.Context, _ mbsourceautofill.ParamSet, p mbsourceautofill.Plan, tag, _ string) (bool, error) {
	f.tags = append(f.tags, tag)
	err := f.result[p.ProductSysID]
	if errors.Is(err, errUnchanged) {
		return false, nil
	}
	return err == nil, err
}

type spySync struct{ ids []uuid.UUID }

func (s *spySync) TriggerSpinSync(_ context.Context, id uuid.UUID, _ string) error {
	s.ids = append(s.ids, id)
	return nil
}

func TestRelinkShades_CountsAndSync(t *testing.T) {
	spin := uuid.New()
	old := uuid.New()
	dead := func(id int64) mbsourceautofill.Target {
		return mbsourceautofill.Target{ProductSysID: id, Shade: "a", CurrentSpinID: &old} // not live
	}
	ts := []mbsourceautofill.Target{dead(1), dead(2), dead(3), dead(4), dead(5)}
	res := mbsource.Resolution{SPCode: "X", Source: mbsource.SourceMBSpinFg, SpinID: &spin}
	r := &targetResolver{byProduct: map[int64]mbsource.Resolution{1: res, 2: res, 3: res, 4: res}} // 5 = NONE
	st := &fakeShadeStore{targets: ts, result: map[int64]error{
		2: errUnchanged, 3: costproductparameter.ErrProductLocked, 4: assert.AnError,
	}}
	sync := &spySync{}
	ls := mbsourceautofill.NewLinkService(nil, r, nil, nil, mbsourceautofill.New(&fakeStore{}, fakeResolver{}, okParams{})).
		WithShadeRelink(st, sync)

	out, err := ls.RelinkShades(context.Background(), []string{" a ", "A", ""}, "u")
	require.NoError(t, err)
	assert.Equal(t, []string{"A"}, st.gotShades)
	assert.Equal(t, mbsourceautofill.RelinkOutcome{Considered: 5, Relinked: 1, Unchanged: 1, None: 1, Skipped: 1, Failed: 1}, out)
	assert.Equal(t, []uuid.UUID{spin}, sync.ids)
	for _, tag := range st.tags {
		assert.Equal(t, mbsource.FilledByAutoRelink, tag)
	}
}

func TestRelinkShades_NotConfiguredAndEmpty(t *testing.T) {
	ls := mbsourceautofill.NewLinkService(nil, &targetResolver{}, nil, nil, nil)
	_, err := ls.RelinkShades(context.Background(), []string{"A"}, "u")
	require.ErrorIs(t, err, mbsourceautofill.ErrLinkNotConfigured)

	ls = ls.WithShadeRelink(&fakeShadeStore{}, nil)
	_, err = ls.RelinkShades(context.Background(), []string{"A"}, "u")
	require.ErrorIs(t, err, mbsourceautofill.ErrLinkNotConfigured) // svc nil

	var nilSvc *mbsourceautofill.LinkService
	nilSvc.RelinkShadesAsync(context.Background(), []string{"A"}, "u") // nil-safe
}

// TestRelinkShades_Eligibility covers each D1 (2026-12-16 revision) case.
func TestRelinkShades_Eligibility(t *testing.T) {
	cur, other := uuid.New(), uuid.New()
	fg := mbsource.Resolution{SPCode: "FG", Source: mbsource.SourceMBSpinFg, SpinID: &other}
	fgSame := mbsource.Resolution{SPCode: "FG", Source: mbsource.SourceMBSpinFg, SpinID: &cur}
	shade := mbsource.Resolution{SPCode: "SH", Source: mbsource.SourceMBSpin, SpinID: &other}
	sup := mbsource.Resolution{SPCode: "SB", Source: mbsource.SourceSuperbaCostSP}
	tg := func(id int64, p *uuid.UUID, live bool) mbsourceautofill.Target {
		return mbsourceautofill.Target{ProductSysID: id, Shade: "a", CurrentSpinID: p, CurrentLive: live}
	}
	own, shadeFg := int64(1), int64(99)
	fgOwn := mbsource.Resolution{SPCode: "FG", Source: mbsource.SourceMBSpinFg, SpinID: &other, FgProductID: &own}
	fgOther := mbsource.Resolution{SPCode: "FG", Source: mbsource.SourceMBSpinFg, SpinID: &other, FgProductID: &shadeFg}
	fgSameTxt := mbsource.Resolution{SPCode: "CANON", Source: mbsource.SourceMBSpinFg, SpinID: &cur, FgProductID: &own}
	withText := func(tt mbsourceautofill.Target, txt string, fgp *int64) mbsourceautofill.Target {
		tt.CurrentText, tt.CurrentFgProductID = txt, fgp
		return tt
	}
	cases := []struct {
		name   string
		target mbsourceautofill.Target
		res    map[int64]mbsource.Resolution
		want   mbsourceautofill.RelinkOutcome
	}{
		{"dead pointer -> FG", tg(1, &cur, false), map[int64]mbsource.Resolution{1: fg}, mbsourceautofill.RelinkOutcome{Considered: 1, Relinked: 1}},
		{"dead pointer -> shade-only", tg(1, &cur, false), map[int64]mbsource.Resolution{1: shade}, mbsourceautofill.RelinkOutcome{Considered: 1, Relinked: 1}},
		{"dead pointer -> superba", tg(1, &cur, false), map[int64]mbsource.Resolution{1: sup}, mbsourceautofill.RelinkOutcome{Considered: 1, Relinked: 1}},
		{"dead pointer, NONE -> kept", tg(1, &cur, false), nil, mbsourceautofill.RelinkOutcome{Considered: 1, None: 1}},
		{"live shade-only, FG now exists", tg(1, &cur, true), map[int64]mbsource.Resolution{1: fg}, mbsourceautofill.RelinkOutcome{Considered: 1, Relinked: 1}},
		{"live, resolution is same FG", withText(tg(1, &cur, true), "FG", nil), map[int64]mbsource.Resolution{1: fgSame}, mbsourceautofill.RelinkOutcome{Considered: 1, NotNeeded: 1}},
		{"live manual pick, shade-only resolution", tg(1, &cur, true), map[int64]mbsource.Resolution{1: shade}, mbsourceautofill.RelinkOutcome{Considered: 1, NotNeeded: 1}},
		{"live, superba resolution", tg(1, &cur, true), map[int64]mbsource.Resolution{1: sup}, mbsourceautofill.RelinkOutcome{Considered: 1, NotNeeded: 1}},
		{"no pointer, FG via route (PTY)", tg(1, nil, false), map[int64]mbsource.Resolution{1: fgOther}, mbsourceautofill.RelinkOutcome{Considered: 1, NotNeeded: 1}},
		{"no pointer, FG without product", tg(1, nil, false), map[int64]mbsource.Resolution{1: fg}, mbsourceautofill.RelinkOutcome{Considered: 1, NotNeeded: 1}},
		{"no pointer, shade-only", tg(1, nil, false), map[int64]mbsource.Resolution{1: shade}, mbsourceautofill.RelinkOutcome{Considered: 1, NotNeeded: 1}},
		{"no pointer, own FG spin", tg(1, nil, false), map[int64]mbsource.Resolution{1: fgOwn}, mbsourceautofill.RelinkOutcome{Considered: 1, Relinked: 1}},
		{"same spin, text differs", withText(tg(1, &cur, true), "uuid", &own), map[int64]mbsource.Resolution{1: fgSameTxt}, mbsourceautofill.RelinkOutcome{Considered: 1, Relinked: 1}},
		{"same spin, text equal", withText(tg(1, &cur, true), "CANON", &own), map[int64]mbsource.Resolution{1: fgSameTxt}, mbsourceautofill.RelinkOutcome{Considered: 1, NotNeeded: 1}},
		{"own-FG current never moved", withText(tg(1, &cur, true), "X", &own), map[int64]mbsource.Resolution{1: fgOther}, mbsourceautofill.RelinkOutcome{Considered: 1, NotNeeded: 1}},
		{"current FG of another product still moves", withText(tg(1, &cur, true), "X", &shadeFg), map[int64]mbsource.Resolution{1: fgOwn}, mbsourceautofill.RelinkOutcome{Considered: 1, Relinked: 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := &fakeShadeStore{targets: []mbsourceautofill.Target{c.target}, result: map[int64]error{}}
			ls := mbsourceautofill.NewLinkService(nil, &targetResolver{byProduct: c.res}, nil, nil, mbsourceautofill.New(&fakeStore{}, fakeResolver{}, okParams{})).
				WithShadeRelink(st, nil)
			out, err := ls.RelinkShades(context.Background(), []string{"A"}, "u")
			require.NoError(t, err)
			assert.Equal(t, c.want, out)
		})
	}
}
