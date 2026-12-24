package costroute_test

import (
	"errors"
	"testing"

	costroute "github.com/mutugading/goapps-backend/services/finance/internal/domain/costroute"
)

func TestValidateLevels_OK_SingleLevel(t *testing.T) {
	g := &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: 100},
		Seqs: []*costroute.Seq{
			{SeqID: 10, HeadID: 1, ProductSysID: 100, RouteLevel: 1, RouteSeq: 1,
				Rms: []*costroute.Rm{
					{RmType: costroute.RmTypeItem, RmItemCode: "CHIPS_SD", RouteRmRatio: 1.0},
				},
			},
		},
	}
	if err := g.ValidateLevels(); err != nil {
		t.Fatalf("expected ok, got %v", err)
	}
}

func TestValidateLevels_OK_TwoLevels(t *testing.T) {
	// FG=100, Level-1 consumes intermediate 200 produced at level 2.
	g := &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: 100},
		Seqs: []*costroute.Seq{
			{SeqID: 10, HeadID: 1, ProductSysID: 100, RouteLevel: 1, RouteSeq: 1,
				Rms: []*costroute.Rm{
					{RmType: costroute.RmTypeProduct, RmProductSysID: 200, RouteRmRatio: 1.0},
				},
			},
			{SeqID: 20, HeadID: 1, ProductSysID: 200, RouteLevel: 2, RouteSeq: 1,
				Rms: []*costroute.Rm{
					{RmType: costroute.RmTypeItem, RmItemCode: "CHIPS_SD", RouteRmRatio: 1.0},
				},
			},
		},
	}
	if err := g.ValidateLevels(); err != nil {
		t.Fatalf("expected ok, got %v", err)
	}
}

func TestValidateLevels_LevelOneMismatch(t *testing.T) {
	g := &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: 100},
		Seqs: []*costroute.Seq{
			{SeqID: 10, HeadID: 1, ProductSysID: 999, RouteLevel: 1, RouteSeq: 1,
				Rms: []*costroute.Rm{
					{RmType: costroute.RmTypeItem, RmItemCode: "X", RouteRmRatio: 1.0},
				},
			},
		},
	}
	if err := g.ValidateLevels(); !errors.Is(err, costroute.ErrLevelOneMismatch) {
		t.Fatalf("expected ErrLevelOneMismatch, got %v", err)
	}
}

func TestValidateLevels_UpstreamMissing(t *testing.T) {
	g := &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: 100},
		Seqs: []*costroute.Seq{
			{SeqID: 10, HeadID: 1, ProductSysID: 100, RouteLevel: 1, RouteSeq: 1,
				Rms: []*costroute.Rm{
					{RmType: costroute.RmTypeProduct, RmProductSysID: 999, RouteRmRatio: 1.0},
				},
			},
		},
	}
	if err := g.ValidateLevels(); !errors.Is(err, costroute.ErrUpstreamMissing) {
		t.Fatalf("expected ErrUpstreamMissing, got %v", err)
	}
}

func TestValidateLevels_UpstreamNotHigherLevel(t *testing.T) {
	// Level-2 seq references its own product (which is produced at level 2,
	// not strictly higher than 2) — invalid.
	g := &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: 100},
		Seqs: []*costroute.Seq{
			{SeqID: 10, HeadID: 1, ProductSysID: 100, RouteLevel: 1, RouteSeq: 1,
				Rms: []*costroute.Rm{
					{RmType: costroute.RmTypeProduct, RmProductSysID: 200, RouteRmRatio: 1.0},
				},
			},
			{SeqID: 20, HeadID: 1, ProductSysID: 200, RouteLevel: 2, RouteSeq: 1,
				Rms: []*costroute.Rm{
					// Level-2 consuming a product also produced at level 2 (self / same level).
					{RmType: costroute.RmTypeProduct, RmProductSysID: 200, RouteRmRatio: 1.0},
				},
			},
		},
	}
	if err := g.ValidateLevels(); !errors.Is(err, costroute.ErrUpstreamNotHigherLevel) {
		t.Fatalf("expected ErrUpstreamNotHigherLevel, got %v", err)
	}
}

func TestValidateLevels_NonPositiveRatio(t *testing.T) {
	g := &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: 100},
		Seqs: []*costroute.Seq{
			{SeqID: 10, HeadID: 1, ProductSysID: 100, RouteLevel: 1, RouteSeq: 1,
				Rms: []*costroute.Rm{
					{RmType: costroute.RmTypeItem, RmItemCode: "X", RouteRmRatio: 0},
				},
			},
		},
	}
	if err := g.ValidateLevels(); !errors.Is(err, costroute.ErrNonPositiveRatio) {
		t.Fatalf("expected ErrNonPositiveRatio, got %v", err)
	}
}

func TestValidateLevels_SelfReferencingRoute(t *testing.T) {
	// FG=100. Level-1 seq (product 100) consumes intermediate 200 at level 2.
	// Level-2 seq itself is (incorrectly) recorded as producing product 100 --
	// the head's own product -- which would create a self-consuming cycle.
	g := &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: 100},
		Seqs: []*costroute.Seq{
			{SeqID: 10, HeadID: 1, ProductSysID: 100, RouteLevel: 1, RouteSeq: 1,
				Rms: []*costroute.Rm{
					{RmType: costroute.RmTypeProduct, RmProductSysID: 200, RouteRmRatio: 1.0},
				},
			},
			{SeqID: 20, HeadID: 1, ProductSysID: 100, RouteLevel: 2, RouteSeq: 1,
				Rms: []*costroute.Rm{
					{RmType: costroute.RmTypeItem, RmItemCode: "X", RouteRmRatio: 1.0},
				},
			},
		},
	}
	if err := g.ValidateLevels(); !errors.Is(err, costroute.ErrSelfReferencingRoute) {
		t.Fatalf("expected ErrSelfReferencingRoute, got %v", err)
	}
}

func TestValidateLevels_RmRefMismatch(t *testing.T) {
	// rm_type=PRODUCT but only item_code set.
	g := &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: 100},
		Seqs: []*costroute.Seq{
			{SeqID: 10, HeadID: 1, ProductSysID: 100, RouteLevel: 1, RouteSeq: 1,
				Rms: []*costroute.Rm{
					{RmType: costroute.RmTypeProduct, RmItemCode: "X", RouteRmRatio: 1.0},
				},
			},
		},
	}
	if err := g.ValidateLevels(); !errors.Is(err, costroute.ErrRmRefTypeMismatch) {
		t.Fatalf("expected ErrRmRefTypeMismatch, got %v", err)
	}
}

func TestHead_StatusTransitions(t *testing.T) {
	h := &costroute.Head{RoutingStatus: costroute.StatusDraft}
	if err := h.MarkComplete(); err != nil {
		t.Fatalf("draft->complete should succeed, got %v", err)
	}
	if h.RoutingStatus != costroute.StatusComplete {
		t.Fatalf("expected COMPLETE, got %s", h.RoutingStatus)
	}
	if err := h.Lock("test-actor"); err != nil {
		t.Fatalf("complete->lock should succeed, got %v", err)
	}
	if !h.IsLocked() {
		t.Fatalf("expected locked")
	}
	if h.LockedBy != "test-actor" {
		t.Fatalf("expected LockedBy=test-actor, got %s", h.LockedBy)
	}
	if err := h.MarkComplete(); !errors.Is(err, costroute.ErrInvalidStatusTransition) {
		t.Fatalf("locked->complete via MarkComplete should fail")
	}
	if err := h.Unlock("test-actor"); err != nil {
		t.Fatalf("locked->complete via Unlock should succeed, got %v", err)
	}
	if h.UnlockedBy != "test-actor" {
		t.Fatalf("expected UnlockedBy=test-actor, got %s", h.UnlockedBy)
	}
}

func TestValidateLevels_ErrorLabels(t *testing.T) {
	tests := []struct {
		name string
		seq  costroute.Seq
		rm   costroute.Rm
		want string
		is   error
	}{
		{
			name: "product names",
			seq:  costroute.Seq{ProductCode: "CSTPTY1", ProductName: "PTY 75/36"},
			rm:   costroute.Rm{RmType: costroute.RmTypeProduct, RmProductSysID: 200, RmProductCode: "CSTPOY1", RmProductName: "POY 130/36"},
			want: `stage "CSTPTY1 PTY 75/36" (level 1), input "CSTPOY1 POY 130/36": ` + costroute.ErrUpstreamMissing.Error(),
			is:   costroute.ErrUpstreamMissing,
		},
		{
			name: "route names",
			seq:  costroute.Seq{RouteName: "Texturing"},
			rm:   costroute.Rm{RmType: costroute.RmTypeProduct, RouteRmName: "POY"},
			want: `stage "Texturing" (level 1), input "POY": ` + costroute.ErrRmRefTypeMismatch.Error(),
			is:   costroute.ErrRmRefTypeMismatch,
		},
		{
			name: "ids",
			rm:   costroute.Rm{RmType: costroute.RmTypeProduct, RmProductSysID: 200},
			want: `stage "product #100" (level 1), input "product #200": ` + costroute.ErrUpstreamMissing.Error(),
			is:   costroute.ErrUpstreamMissing,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seq, rm := tt.seq, tt.rm
			seq.ProductSysID, seq.RouteLevel, rm.RouteRmRatio = 100, 1, 1
			seq.Rms = []*costroute.Rm{&rm}
			g := &costroute.Graph{Head: &costroute.Head{ProductSysID: 100}, Seqs: []*costroute.Seq{&seq}}

			err := g.ValidateLevels()
			if !errors.Is(err, tt.is) {
				t.Fatalf("expected %v, got %v", tt.is, err)
			}
			if err.Error() != tt.want {
				t.Fatalf("message = %q, want %q", err.Error(), tt.want)
			}
		})
	}
}
