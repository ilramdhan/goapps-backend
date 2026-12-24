// Package costroute holds use cases for the persisted routing DAG
// (cost_route_head + cost_route_seq + cost_route_rm).
package costroute

import (
	"context"
	"fmt"

	"github.com/rs/zerolog/log"

	costroute "github.com/mutugading/goapps-backend/services/finance/internal/domain/costroute"
)

// ParamCompletenessChecker counts unfilled required INPUT params for a route head.
type ParamCompletenessChecker interface {
	CountUnfilledParams(ctx context.Context, headID int64) (int, error)
}

// FillApprovalChecker counts fill tasks for all requests linked to a route head
// that have not yet reached APPROVED status.
type FillApprovalChecker interface {
	CountUnapprovedFillTasksForHead(ctx context.Context, headID int64) (int, error)
}

// RouteNotifier emits lock/unlock notifications for linked CPRs.
type RouteNotifier interface {
	NotifyRouteLocked(ctx context.Context, headID int64, actorID, actorName string) error
	NotifyRouteUnlocked(ctx context.Context, headID int64, actorID, actorName string) error
}

// GetByProductHandler returns the active head for a product.
type GetByProductHandler struct {
	repo costroute.Repository
}

// NewGetByProductHandler constructs a GetByProductHandler.
func NewGetByProductHandler(repo costroute.Repository) *GetByProductHandler {
	return &GetByProductHandler{repo: repo}
}

// Handle executes the lookup.
func (h *GetByProductHandler) Handle(ctx context.Context, productSysID int64) (*costroute.Head, error) {
	return h.repo.GetActiveByProduct(ctx, productSysID)
}

// RatioSourceLoader loads the master data that annotates a route graph with
// the RM ratios the calc engine uses (costroute.Graph.AnnotateRMRatios):
// product ratio modes of the graph's seq products, and -- only for
// DENIER-mode seqs -- upstream DENIER, RM group head denier and SPANDEX_DRAFT.
// Implementations must batch (a bounded number of queries per graph).
type RatioSourceLoader interface {
	LoadRMRatioSources(ctx context.Context, g *costroute.Graph) (costroute.RatioSources, error)
}

// GetGraphHandler returns the full graph for a head.
type GetGraphHandler struct {
	repo        costroute.Repository
	flattener   *NestedMBFlattener
	ratioLoader RatioSourceLoader
}

// NewGetGraphHandler constructs a GetGraphHandler.
func NewGetGraphHandler(repo costroute.Repository) *GetGraphHandler {
	return &GetGraphHandler{repo: repo}
}

// WithNestedMBFlattener attaches an optional nested-MB flattener, enabling
// includeNestedMB=true on Handle. Never wire this onto anything but the
// read-only route viewer's handler instance -- SaveGraphHandler must never
// see flattened output.
func (h *GetGraphHandler) WithNestedMBFlattener(f *NestedMBFlattener) *GetGraphHandler {
	h.flattener = f
	return h
}

// WithRatioLoader attaches an optional RM ratio source loader. When wired,
// Handle annotates the requested head's native seqs with the computed RM
// ratio (ratio mode, computed ratio, source, denier, note) before any nested-MB
// flattening, so DENIER-derived ratios also drive nested compounding. Read-only:
// SaveGraphHandler never sees these annotations.
func (h *GetGraphHandler) WithRatioLoader(l RatioSourceLoader) *GetGraphHandler {
	h.ratioLoader = l
	return h
}

// Handle loads the graph, annotates it with computed RM ratios when a ratio
// loader is wired, and optionally flattens nested-MB composition into it for
// display when includeNestedMB is true and a flattener is wired. With neither
// wired, this returns exactly what it always has.
func (h *GetGraphHandler) Handle(ctx context.Context, headID int64, includeNestedMB bool) (*costroute.Graph, error) {
	graph, err := h.repo.GetGraph(ctx, headID)
	if err != nil {
		return nil, err
	}
	if h.ratioLoader != nil && graph != nil {
		src, err := h.ratioLoader.LoadRMRatioSources(ctx, graph)
		if err != nil {
			return nil, fmt.Errorf("load RM ratio sources: %w", err)
		}
		graph.AnnotateRMRatios(src)
	}
	if !includeNestedMB || h.flattener == nil {
		return graph, nil
	}
	return h.flattener.Flatten(ctx, graph)
}

// SaveGraphHandler validates + persists the entire graph in one tx.
type SaveGraphHandler struct {
	repo costroute.Repository
}

// NewSaveGraphHandler constructs a SaveGraphHandler.
func NewSaveGraphHandler(repo costroute.Repository) *SaveGraphHandler {
	return &SaveGraphHandler{repo: repo}
}

// Handle runs level-discipline validation then bulk-saves.
func (h *SaveGraphHandler) Handle(ctx context.Context, headID int64, g *costroute.Graph, actor string) (*costroute.Graph, error) {
	if g == nil {
		return nil, fmt.Errorf("save graph: nil payload")
	}
	// Status and product come from the database, never from the payload: a stale
	// tab still says COMPLETE after someone else locked the route.
	head, err := h.repo.GetHead(ctx, headID)
	if err != nil {
		return nil, err
	}
	if g.Head != nil {
		head.Notes = g.Head.Notes // the only head field this screen edits
	}
	g.Head = head
	if g.Head.IsLocked() {
		return nil, costroute.ErrLocked
	}
	if err := g.ValidateLevels(); err != nil {
		return nil, err
	}
	return h.repo.SaveGraph(ctx, headID, g, actor)
}

// MarkCompleteHandler transitions the head DRAFT -> COMPLETE.
type MarkCompleteHandler struct {
	repo costroute.Repository
}

// NewMarkCompleteHandler constructs a MarkCompleteHandler.
func NewMarkCompleteHandler(repo costroute.Repository) *MarkCompleteHandler {
	return &MarkCompleteHandler{repo: repo}
}

// Handle marks the head COMPLETE.
func (h *MarkCompleteHandler) Handle(ctx context.Context, headID int64, actor string) (*costroute.Head, error) {
	head, err := h.repo.GetHead(ctx, headID)
	if err != nil {
		return nil, err
	}
	if err := head.MarkComplete(); err != nil {
		return nil, err
	}
	if err := h.repo.SaveHead(ctx, head, actor); err != nil {
		return nil, err
	}
	return head, nil
}

// LockHandler transitions COMPLETE -> LOCKED, optionally checking param completeness
// and fill-task approval status.
type LockHandler struct {
	repo        costroute.Repository
	checker     ParamCompletenessChecker
	fillChecker FillApprovalChecker
	notifier    RouteNotifier
}

// NewLockHandler constructs a LockHandler.
func NewLockHandler(repo costroute.Repository) *LockHandler {
	return &LockHandler{repo: repo}
}

// WithParamChecker attaches an optional param completeness checker.
func (h *LockHandler) WithParamChecker(c ParamCompletenessChecker) *LockHandler {
	h.checker = c
	return h
}

// WithFillApprovalChecker attaches an optional fill-task approval checker.
func (h *LockHandler) WithFillApprovalChecker(c FillApprovalChecker) *LockHandler {
	h.fillChecker = c
	return h
}

// WithNotifier attaches an optional route notifier.
func (h *LockHandler) WithNotifier(n RouteNotifier) *LockHandler {
	h.notifier = n
	return h
}

// Handle locks the head, checking param completeness and fill-task approvals first.
func (h *LockHandler) Handle(ctx context.Context, headID int64, actorID, actorName string) (*costroute.Head, error) {
	if h.checker != nil {
		unfilled, err := h.checker.CountUnfilledParams(ctx, headID)
		if err != nil {
			return nil, fmt.Errorf("check params: %w", err)
		}
		if unfilled > 0 {
			return nil, fmt.Errorf("%w: %d required INPUT params are empty", costroute.ErrParamIncomplete, unfilled)
		}
	}
	if h.fillChecker != nil {
		unapproved, err := h.fillChecker.CountUnapprovedFillTasksForHead(ctx, headID)
		if err != nil {
			return nil, fmt.Errorf("check fill approvals: %w", err)
		}
		if unapproved > 0 {
			return nil, fmt.Errorf("%w: %d fill task(s) are not yet approved", costroute.ErrParamIncomplete, unapproved)
		}
	}
	head, err := h.repo.GetHead(ctx, headID)
	if err != nil {
		return nil, err
	}
	if err := head.Lock(actorID); err != nil {
		return nil, err
	}
	if err := h.repo.SaveHead(ctx, head, actorID); err != nil {
		return nil, err
	}
	if h.notifier != nil {
		if notifyErr := h.notifier.NotifyRouteLocked(ctx, headID, actorID, actorName); notifyErr != nil {
			log.Warn().Err(notifyErr).Int64("head_id", headID).Msg("LockHandler: notify locked failed (non-blocking)")
		}
	}
	return head, nil
}

// UnlockHandler transitions LOCKED -> COMPLETE and records the actor.
type UnlockHandler struct {
	repo     costroute.Repository
	notifier RouteNotifier
}

// NewUnlockHandler constructs an UnlockHandler.
func NewUnlockHandler(repo costroute.Repository) *UnlockHandler {
	return &UnlockHandler{repo: repo}
}

// WithNotifier attaches an optional route notifier.
func (h *UnlockHandler) WithNotifier(n RouteNotifier) *UnlockHandler {
	h.notifier = n
	return h
}

// Handle unlocks the head.
func (h *UnlockHandler) Handle(ctx context.Context, headID int64, actorID, actorName string) (*costroute.Head, error) {
	head, err := h.repo.GetHead(ctx, headID)
	if err != nil {
		return nil, err
	}
	if err := head.Unlock(actorID); err != nil {
		return nil, err
	}
	if err := h.repo.SaveHead(ctx, head, actorID); err != nil {
		return nil, err
	}
	if h.notifier != nil {
		if notifyErr := h.notifier.NotifyRouteUnlocked(ctx, headID, actorID, actorName); notifyErr != nil {
			log.Warn().Err(notifyErr).Int64("head_id", headID).Msg("UnlockHandler: notify unlocked failed (non-blocking)")
		}
	}
	return head, nil
}

// DeleteHandler soft-deletes the head.
type DeleteHandler struct {
	repo costroute.Repository
}

// NewDeleteHandler constructs a DeleteHandler.
func NewDeleteHandler(repo costroute.Repository) *DeleteHandler {
	return &DeleteHandler{repo: repo}
}

// Handle deletes the head (refuses if LOCKED).
func (h *DeleteHandler) Handle(ctx context.Context, headID int64, actor string) error {
	head, err := h.repo.GetHead(ctx, headID)
	if err != nil {
		return err
	}
	if head.IsLocked() {
		return costroute.ErrLocked
	}
	return h.repo.DeleteHead(ctx, headID, actor)
}

// ListHandler returns paginated heads with optional filters.
type ListHandler struct {
	repo costroute.Repository
}

// NewListHandler constructs a ListHandler.
func NewListHandler(repo costroute.Repository) *ListHandler {
	return &ListHandler{repo: repo}
}

// Handle executes the list.
func (h *ListHandler) Handle(ctx context.Context, f costroute.Filter) ([]*costroute.Head, int64, error) {
	return h.repo.ListHeads(ctx, f)
}
