// Package grpc provides gRPC server implementation for finance service.
package grpc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	apprmcost "github.com/mutugading/goapps-backend/services/finance/internal/application/rmcost"
	appgroup "github.com/mutugading/goapps-backend/services/finance/internal/application/rmgroup"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/job"
	rmgroupdomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/rmgroup"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/syncdata"
)

// Metric operation constants (shared across rm_group_handler + rm_cost_handler).
const (
	opCreate           = "create"
	opGet              = "get"
	opUpdate           = "update"
	opDelete           = "delete"
	opList             = "list"
	opAddItems         = "add_items"
	opRemoveItems      = "remove_items"
	opListUngrouped    = "list_ungrouped"
	opGetItemRates     = "get_item_rates"
	opTrigger          = "trigger"
	opCalculate        = "calculate"
	opListHistory      = "list_history"
	opExport           = "export"
	opImport           = "import"
	opTemplate         = "template"
	msgRMGroupSuccess  = "RM Group retrieved successfully"
	msgRMCostRetrieved = "RM Cost retrieved successfully"
)

// ItemMetadataLookup provides item metadata from sync data for enriching
// newly created group details. Without this, detail rows would have empty
// name/grade/UOM columns. GetItemByCodeGrade is preferred — it can pick the
// exact (item_code, grade_code) variant the user selected instead of an
// arbitrary one; GetItemByCode retained for callers that don't have a grade.
type ItemMetadataLookup interface {
	GetItemByCode(ctx context.Context, itemCode string) (*syncdata.ItemConsStockPO, error)
	GetItemByCodeGrade(ctx context.Context, itemCode, gradeCode string) (*syncdata.ItemConsStockPO, error)
}

// buildAddItemInputs translates an AddItemsRequest into the application-layer
// AddItemInput slice, preferring the structured `selections` field over the
// legacy `item_codes`. For each item it tries to enrich with sync-feed
// metadata keyed on (item_code, grade_code) so multi-variant items pick the
// exact row the operator saw in the picker.
func (h *RMGroupHandler) buildAddItemInputs(ctx context.Context, req *financev1.AddItemsRequest) []appgroup.AddItemInput {
	if len(req.Selections) > 0 {
		out := make([]appgroup.AddItemInput, len(req.Selections))
		for i, sel := range req.Selections {
			in := h.enrichItemInput(ctx, sel.ItemCode, sel.GradeCode)
			// V2 valuation inputs from selection.
			in.ValuationFreightRate = sel.ValuationFreightRate
			in.ValuationAntiDumpingPct = sel.ValuationAntiDumpingPct
			in.ValuationDutyPct = sel.ValuationDutyPct
			in.ValuationTransportRate = sel.ValuationTransportRate
			in.ValuationDefaultValue = sel.ValuationDefaultValue
			out[i] = in
		}
		return out
	}
	out := make([]appgroup.AddItemInput, len(req.ItemCodes))
	for i, code := range req.ItemCodes {
		out[i] = h.enrichItemInput(ctx, code, "")
	}
	return out
}

func (h *RMGroupHandler) enrichItemInput(ctx context.Context, itemCode, gradeCode string) appgroup.AddItemInput {
	in := appgroup.AddItemInput{ItemCode: itemCode, GradeCode: gradeCode}
	if h.itemLookup == nil {
		return in
	}
	syncItem, err := h.itemLookup.GetItemByCodeGrade(ctx, itemCode, gradeCode)
	if err != nil || syncItem == nil {
		return in
	}
	in.ItemName = syncItem.ItemName
	if in.GradeCode == "" {
		in.GradeCode = syncItem.GradeCode
	}
	in.ItemGrade = syncItem.GradeName
	in.UOMCode = syncItem.UOM
	return in
}

// RMGroupHandler implements the RMGroupServiceServer interface.
type RMGroupHandler struct {
	financev1.UnimplementedRMGroupServiceServer
	repo               rmgroupdomain.Repository
	createHandler      *appgroup.CreateHandler
	getHandler         *appgroup.GetHandler
	updateHandler      *appgroup.UpdateHandler
	deleteHandler      *appgroup.DeleteHandler
	listHandler        *appgroup.ListHandler
	addItemsHandler    *appgroup.AddItemsHandler
	removeItemsHandler *appgroup.RemoveItemsHandler
	ungroupedHandler   *appgroup.UngroupedHandler
	ungroupedExport    *appgroup.UngroupedExportHandler
	itemRatesHandler   *appgroup.GroupItemRatesHandler
	exportHandler      *appgroup.ExportHandler
	importHandler      *appgroup.ImportHandler
	importItemsHandler *appgroup.ImportGroupItemsHandler
	templateHandler    *appgroup.TemplateHandler
	itemsTemplate      *appgroup.GroupItemsTemplateHandler
	updateItemHandler  *appgroup.UpdateItemHandler
	itemLookup         ItemMetadataLookup
	recalc             *RecalcChain
	validationHelper   *ValidationHelper
}

// PeriodLister returns the set of known periods, newest first. Used by
// RecalcChain to pick the period to recalculate when the caller did not
// specify one.
type PeriodLister func(ctx context.Context) ([]string, error)

// RecalcChain encapsulates the fire-and-forget enqueue of an RM cost job
// triggered from group CRUD operations (create/update head, add/remove items).
// Failures are logged and swallowed so the CRUD response never fails on them.
type RecalcChain struct {
	jobRepo     job.Repository
	publisher   apprmcost.JobPublisher
	costPeriods PeriodLister
	syncPeriods PeriodLister
}

// NewRecalcChain builds a RecalcChain. Any of the deps may be nil (all-nil
// makes Publish a no-op — useful when RabbitMQ is unavailable).
func NewRecalcChain(jobRepo job.Repository, publisher apprmcost.JobPublisher, costPeriods, syncPeriods PeriodLister) *RecalcChain {
	return &RecalcChain{jobRepo: jobRepo, publisher: publisher, costPeriods: costPeriods, syncPeriods: syncPeriods}
}

// Publish enqueues a single-group recalculation for groupHeadID with the given
// reason. Returns nil on success or if chain is disabled; logs and returns nil
// on any step failure to keep CRUD responses unaffected.
func (c *RecalcChain) Publish(ctx context.Context, groupHeadID uuid.UUID, reason, createdBy string) {
	if c == nil || c.publisher == nil || c.jobRepo == nil {
		return
	}
	period, err := c.resolvePeriod(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("recalc chain: resolve period failed")
		return
	}
	if period == "" {
		// Nothing to recalculate against yet — no cost rows and no synced data.
		return
	}

	// Skip if another active job for (type, period) already exists.
	active, err := c.jobRepo.HasActiveJob(ctx, job.TypeRMCostCalculation, period)
	if err != nil {
		log.Warn().Err(err).Msg("recalc chain: check active job failed")
		return
	}
	if active {
		log.Debug().Str("period", period).Msg("recalc chain: active job already queued, skipping")
		return
	}

	exec, err := job.NewExecution(job.TypeRMCostCalculation, groupHeadID.String(), period, createdBy, 5, nil)
	if err != nil {
		log.Warn().Err(err).Msg("recalc chain: new execution failed")
		return
	}
	if err := c.jobRepo.Create(ctx, exec); err != nil {
		log.Warn().Err(err).Msg("recalc chain: persist execution failed")
		return
	}
	gid := groupHeadID
	if err := c.publisher.PublishRMCostCalculation(ctx, exec.ID().String(), period, &gid, reason, createdBy); err != nil {
		if failErr := exec.Fail("publish failed: " + err.Error()); failErr == nil {
			if updErr := c.jobRepo.UpdateStatus(ctx, exec); updErr != nil {
				log.Warn().Err(updErr).Msg("recalc chain: mark failed status failed")
			}
		}
		log.Warn().Err(err).Msg("recalc chain: publish failed (operator can recalc manually)")
		return
	}
	log.Info().Str("job_id", exec.ID().String()).Str("period", period).
		Str("group_head_id", groupHeadID.String()).Str("reason", reason).
		Msg("recalc chain: job enqueued")
}

func (c *RecalcChain) resolvePeriod(ctx context.Context) (string, error) {
	if c.costPeriods != nil {
		periods, err := c.costPeriods(ctx)
		if err != nil {
			return "", err
		}
		if len(periods) > 0 {
			return periods[0], nil
		}
	}
	if c.syncPeriods != nil {
		periods, err := c.syncPeriods(ctx)
		if err != nil {
			return "", err
		}
		if len(periods) > 0 {
			return periods[0], nil
		}
	}
	return "", nil
}

// NewRMGroupHandler builds an RMGroupHandler.
func NewRMGroupHandler(
	repo rmgroupdomain.Repository,
	ungroupedReader appgroup.UngroupedItemsReader,
	itemRatesReader appgroup.GroupItemRatesReader,
	itemLookup ItemMetadataLookup,
	costChecker appgroup.CostChecker,
	importLookup appgroup.ImportItemLookup,
	exportReader appgroup.ExportReader,
	recalc *RecalcChain,
) (*RMGroupHandler, error) {
	v, err := NewValidationHelper()
	if err != nil {
		return nil, err
	}
	return &RMGroupHandler{
		repo:               repo,
		createHandler:      appgroup.NewCreateHandler(repo),
		getHandler:         appgroup.NewGetHandler(repo),
		updateHandler:      appgroup.NewUpdateHandler(repo),
		deleteHandler:      appgroup.NewDeleteHandler(repo, costChecker),
		listHandler:        appgroup.NewListHandler(repo),
		addItemsHandler:    appgroup.NewAddItemsHandler(repo),
		removeItemsHandler: appgroup.NewRemoveItemsHandler(repo),
		ungroupedHandler:   appgroup.NewUngroupedHandler(ungroupedReader),
		ungroupedExport:    appgroup.NewUngroupedExportHandler(ungroupedReader),
		itemRatesHandler:   appgroup.NewGroupItemRatesHandler(itemRatesReader),
		exportHandler:      appgroup.NewExportHandler(exportReader),
		importHandler:      appgroup.NewImportHandler(repo, importLookup),
		importItemsHandler: appgroup.NewImportGroupItemsHandler(appgroup.NewAddItemsHandler(repo), importLookup),
		templateHandler:    appgroup.NewTemplateHandler(),
		itemsTemplate:      appgroup.NewGroupItemsTemplateHandler(),
		updateItemHandler:  appgroup.NewUpdateItemHandler(repo),
		itemLookup:         itemLookup,
		recalc:             recalc,
		validationHelper:   v,
	}, nil
}

// CreateRMGroup creates a new RM group head.
func (h *RMGroupHandler) CreateRMGroup(ctx context.Context, req *financev1.CreateRMGroupRequest) (*financev1.CreateRMGroupResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opCreate, false)
		return &financev1.CreateRMGroupResponse{Base: baseResp}, nil
	}

	head, err := h.createHandler.Handle(ctx, appgroup.CreateCommand{
		Code:                    req.GroupCode,
		Name:                    req.GroupName,
		Description:             req.Description,
		Colorant:                req.Colourant,
		CIName:                  req.CiName,
		CostPercentage:          req.CostPercentage,
		CostPerKg:               req.CostPerKg,
		CreatedBy:               getUserFromContext(ctx),
		MarketingFreightRate:    req.MarketingFreightRate,
		MarketingAntiDumpingPct: req.MarketingAntiDumpingPct,
		MarketingDefaultValue:   req.MarketingDefaultValue,
		ValuationFlag:           protoValuationFlagToString(req.ValuationFlag),
		MarketingFlag:           protoMarketingFlagToString(req.MarketingFlag),
		IsOilGroup:              req.GetIsOilGroup(),
		Denier:                  req.Denier,
		DenierUseDraft:          req.GetDenierUseDraft(),
	})
	if err != nil {
		RecordRMGroupOperation(opCreate, false)
		return &financev1.CreateRMGroupResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	RecordRMGroupOperation(opCreate, true)
	h.recalc.Publish(ctx, head.ID(), string(apprmcost.TriggerGroupUpdate), getUserFromContext(ctx))
	return &financev1.CreateRMGroupResponse{
		Base: successResponse("RM Group created successfully"),
		Data: rmGroupHeadToProto(head),
	}, nil
}

// GetRMGroup retrieves a group head with its details.
func (h *RMGroupHandler) GetRMGroup(ctx context.Context, req *financev1.GetRMGroupRequest) (*financev1.GetRMGroupResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opGet, false)
		return &financev1.GetRMGroupResponse{Base: baseResp}, nil
	}

	result, err := h.getHandler.Handle(ctx, appgroup.GetQuery{
		HeadID:      req.GroupHeadId,
		WithDetails: true,
		ActiveOnly:  false,
		Period:      req.GetPeriod(),
	})
	if err != nil {
		RecordRMGroupOperation(opGet, false)
		return &financev1.GetRMGroupResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	details := make([]*financev1.RMGroupDetail, len(result.Details))
	for i, d := range result.Details {
		details[i] = rmGroupDetailToProto(d)
		details[i].InheritedFromPeriod = result.DetailInheritedFrom[d.ID()]
	}
	head := rmGroupHeadToProto(result.Head)
	head.InheritedFromPeriod = result.HeadInheritedFrom

	RecordRMGroupOperation(opGet, true)
	return &financev1.GetRMGroupResponse{
		Base: successResponse(msgRMGroupSuccess),
		Data: &financev1.RMGroupHeadWithDetails{
			Head:    head,
			Details: details,
		},
	}, nil
}

// UpdateRMGroup applies a partial update to a head.
func (h *RMGroupHandler) UpdateRMGroup(ctx context.Context, req *financev1.UpdateRMGroupRequest) (*financev1.UpdateRMGroupResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opUpdate, false)
		return &financev1.UpdateRMGroupResponse{Base: baseResp}, nil
	}

	period := req.GetPeriod()
	if period == "" {
		// Backward-compatible fallback: callers that don't yet send a period
		// (design §7/§8) resolve to the current latest sync period so the
		// write-through rule (design §2.2) always fires — reproducing
		// today's pre-versioning behavior of always updating the single
		// anchor row.
		var err error
		period, err = h.resolveWritePeriod(ctx)
		if err != nil {
			RecordRMGroupOperation(opUpdate, false)
			return &financev1.UpdateRMGroupResponse{Base: domainErrorToBaseResponse(err)}, nil
		}
	}

	cmd := appgroup.UpdateCommand{
		HeadID:                 req.GroupHeadId,
		Period:                 period,
		Name:                   req.GroupName,
		Description:            req.Description,
		Colorant:               req.Colourant,
		CIName:                 req.CiName,
		CostPercentage:         req.CostPercentage,
		CostPerKg:              req.CostPerKg,
		InitValValuation:       req.InitValValuation,
		InitValMarketing:       req.InitValMarketing,
		InitValSimulation:      req.InitValSimulation,
		ClearInitValValuation:  req.ClearInitValValuation,
		ClearInitValMarketing:  req.ClearInitValMarketing,
		ClearInitValSimulation: req.ClearInitValSimulation,
		IsActive:               req.IsActive,
		IsOilGroup:             req.IsOilGroup,
		Denier:                 req.Denier,
		DenierUseDraft:         req.DenierUseDraft,
		UpdatedBy:              getUserFromContext(ctx),
	}
	if req.FlagValuation != nil {
		s := protoFlagToString(*req.FlagValuation)
		cmd.FlagValuation = &s
	}
	if req.FlagMarketing != nil {
		s := protoFlagToString(*req.FlagMarketing)
		cmd.FlagMarketing = &s
	}
	if req.FlagSimulation != nil {
		s := protoFlagToString(*req.FlagSimulation)
		cmd.FlagSimulation = &s
	}
	// V2 fields.
	cmd.MarketingFreightRate = req.MarketingFreightRate
	cmd.MarketingAntiDumpingPct = req.MarketingAntiDumpingPct
	cmd.MarketingDefaultValue = req.MarketingDefaultValue
	cmd.ClearMarketingFreightRate = req.ClearMarketingFreightRate
	cmd.ClearMarketingAntiDumpingPct = req.ClearMarketingAntiDumpingPct
	cmd.ClearMarketingDefaultValue = req.ClearMarketingDefaultValue
	if req.ValuationFlag != nil {
		s := protoValuationFlagToString(*req.ValuationFlag)
		cmd.ValuationFlag = &s
	}
	if req.MarketingFlag != nil {
		s := protoMarketingFlagToString(*req.MarketingFlag)
		cmd.MarketingFlag = &s
	}

	if _, err := h.updateHandler.Handle(ctx, cmd); err != nil {
		RecordRMGroupOperation(opUpdate, false)
		return &financev1.UpdateRMGroupResponse{Base: rmGroupWriteErrToBase(err)}, nil
	}

	// UpdateHandler.Handle now returns the period-scoped *rmgroup.HeadPeriodSnapshot
	// rather than the anchor *rmgroup.Head (design §5.1 step 6), so the response's
	// full Head view (identity + audit fields, per design §2.3) is rebuilt via the
	// same period-aware read path GetRMGroup uses.
	result, err := h.getHandler.Handle(ctx, appgroup.GetQuery{
		HeadID:      req.GroupHeadId,
		WithDetails: false,
		Period:      period,
	})
	if err != nil {
		RecordRMGroupOperation(opUpdate, false)
		return &financev1.UpdateRMGroupResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	RecordRMGroupOperation(opUpdate, true)
	h.recalc.Publish(ctx, result.Head.ID(), string(apprmcost.TriggerGroupUpdate), getUserFromContext(ctx))
	headOut := rmGroupHeadToProto(result.Head)
	headOut.InheritedFromPeriod = result.HeadInheritedFrom
	return &financev1.UpdateRMGroupResponse{
		Base: successResponse("RM Group updated successfully"),
		Data: headOut,
	}, nil
}

// resolveWritePeriod is the backward-compatible fallback used when a
// caller's UpdateRMGroupRequest/UpdateGroupItemRequest omits `period`
// (empty string). It resolves to the current latest sync period via the
// same repository method the application-layer write-through rule uses
// (design §2.2/§6's LatestSyncPeriod), so an update without an explicit
// period targets "now" exactly as it did before period-versioning existed.
func (h *RMGroupHandler) resolveWritePeriod(ctx context.Context) (string, error) {
	period, err := h.repo.LatestSyncPeriod(ctx)
	if err != nil {
		return "", fmt.Errorf("resolve latest sync period: %w", err)
	}
	return period, nil
}

// DeleteRMGroup soft-deletes a group head (cascade to details).
func (h *RMGroupHandler) DeleteRMGroup(ctx context.Context, req *financev1.DeleteRMGroupRequest) (*financev1.DeleteRMGroupResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opDelete, false)
		return &financev1.DeleteRMGroupResponse{Base: baseResp}, nil
	}

	if err := h.deleteHandler.Handle(ctx, appgroup.DeleteCommand{
		HeadID:    req.GroupHeadId,
		DeletedBy: getUserFromContext(ctx),
	}); err != nil {
		RecordRMGroupOperation(opDelete, false)
		return &financev1.DeleteRMGroupResponse{Base: rmGroupWriteErrToBase(err)}, nil
	}

	RecordRMGroupOperation(opDelete, true)
	return &financev1.DeleteRMGroupResponse{
		Base: successResponse("RM Group deleted successfully"),
	}, nil
}

// ListRMGroups returns a paginated list of group heads.
func (h *RMGroupHandler) ListRMGroups(ctx context.Context, req *financev1.ListRMGroupsRequest) (*financev1.ListRMGroupsResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opList, false)
		return &financev1.ListRMGroupsResponse{Base: baseResp}, nil
	}

	query := appgroup.ListQuery{
		Page:      int(req.Page),
		PageSize:  int(req.PageSize),
		Search:    req.Search,
		SortBy:    req.SortBy,
		SortOrder: req.SortOrder,
		// oil-cost-rm-group: optional oil-group list filter.
		IsOilGroup: req.IsOilGroup,
	}
	switch req.ActiveFilter {
	case financev1.ActiveFilter_ACTIVE_FILTER_ACTIVE:
		v := true
		query.IsActive = &v
	case financev1.ActiveFilter_ACTIVE_FILTER_INACTIVE:
		v := false
		query.IsActive = &v
	case financev1.ActiveFilter_ACTIVE_FILTER_UNSPECIFIED:
	}

	result, err := h.listHandler.Handle(ctx, query)
	if err != nil {
		RecordRMGroupOperation(opList, false)
		return &financev1.ListRMGroupsResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	items := make([]*financev1.RMGroupHead, len(result.Heads))
	for i, head := range result.Heads {
		items[i] = rmGroupHeadToProto(head)
	}

	RecordRMGroupOperation(opList, true)
	return &financev1.ListRMGroupsResponse{
		Base: successResponse("RM Groups retrieved successfully"),
		Data: items,
		Pagination: &commonv1.PaginationResponse{
			CurrentPage: result.CurrentPage,
			PageSize:    result.PageSize,
			TotalItems:  result.TotalItems,
			TotalPages:  result.TotalPages,
		},
	}, nil
}

// AddItems assigns items to a group head.
// It enriches each item with metadata (name, grade, UOM) from sync data
// so the detail rows are human-readable without a separate JOIN.
func (h *RMGroupHandler) AddItems(ctx context.Context, req *financev1.AddItemsRequest) (*financev1.AddItemsResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opAddItems, false)
		return &financev1.AddItemsResponse{Base: baseResp}, nil
	}

	// Prefer the structured `selections` field (carries grade_code) over the
	// legacy `item_codes`. When both are supplied, selections wins so new
	// frontends can migrate without breaking older callers.
	items := h.buildAddItemInputs(ctx, req)

	result, err := h.addItemsHandler.Handle(ctx, appgroup.AddItemsCommand{
		HeadID:    req.GroupHeadId,
		CreatedBy: getUserFromContext(ctx),
		Items:     items,
	})
	if err != nil {
		RecordRMGroupOperation(opAddItems, false)
		return &financev1.AddItemsResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	added := make([]*financev1.RMGroupDetail, len(result.Added))
	for i, d := range result.Added {
		added[i] = rmGroupDetailToProto(d)
	}
	skipped := make([]*financev1.SkippedItem, len(result.Skipped))
	for i, s := range result.Skipped {
		skipped[i] = skippedItemToProto(s)
	}

	RecordRMGroupOperation(opAddItems, true)
	if len(result.Added) > 0 {
		if headID, parseErr := uuid.Parse(req.GroupHeadId); parseErr == nil {
			h.recalc.Publish(ctx, headID, string(apprmcost.TriggerDetailChange), getUserFromContext(ctx))
		}
	}
	return &financev1.AddItemsResponse{
		Base:    successResponse("Items processed"),
		Added:   added,
		Skipped: skipped,
	}, nil
}

// RemoveItems removes details from a group head.
func (h *RMGroupHandler) RemoveItems(ctx context.Context, req *financev1.RemoveItemsRequest) (*financev1.RemoveItemsResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opRemoveItems, false)
		return &financev1.RemoveItemsResponse{Base: baseResp}, nil
	}

	result, err := h.removeItemsHandler.Handle(ctx, appgroup.RemoveItemsCommand{
		HeadID:    req.GroupHeadId,
		DetailIDs: req.GroupDetailIds,
		Mode:      removeModeFromProto(req.Mode),
		RemovedBy: getUserFromContext(ctx),
	})
	if err != nil {
		RecordRMGroupOperation(opRemoveItems, false)
		return &financev1.RemoveItemsResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	RecordRMGroupOperation(opRemoveItems, true)
	if len(result.Removed) > 0 {
		if headID, parseErr := uuid.Parse(req.GroupHeadId); parseErr == nil {
			h.recalc.Publish(ctx, headID, string(apprmcost.TriggerDetailChange), getUserFromContext(ctx))
		}
	}
	return &financev1.RemoveItemsResponse{
		Base:         successResponse("Items removed"),
		RemovedCount: int32(len(result.Removed)), //nolint:gosec // slice length capped by request validation
	}, nil
}

// UpdateGroupItem patches one detail row's V2 valuation fields + sort/active.
func (h *RMGroupHandler) UpdateGroupItem(ctx context.Context, req *financev1.UpdateGroupItemRequest) (*financev1.UpdateGroupItemResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opUpdate, false)
		return &financev1.UpdateGroupItemResponse{Base: baseResp}, nil
	}
	period := req.GetPeriod()
	if period == "" {
		// Backward-compatible fallback: callers that don't yet send a period
		// (design §7/§8) resolve to the current latest sync period so the
		// write-through rule (design §2.2) always fires — reproducing
		// today's pre-versioning behavior of always updating the single
		// anchor row.
		var err error
		period, err = h.resolveWritePeriod(ctx)
		if err != nil {
			RecordRMGroupOperation(opUpdate, false)
			return &financev1.UpdateGroupItemResponse{Base: domainErrorToBaseResponse(err)}, nil
		}
	}

	cmd := appgroup.UpdateItemCommand{
		HeadID:                       req.GroupHeadId,
		GroupDetailID:                req.GroupDetailId,
		Period:                       period,
		ValuationFreightRate:         req.ValuationFreightRate,
		ValuationAntiDumpingPct:      req.ValuationAntiDumpingPct,
		ValuationDutyPct:             req.ValuationDutyPct,
		ValuationTransportRate:       req.ValuationTransportRate,
		ValuationDefaultValue:        req.ValuationDefaultValue,
		SortOrder:                    req.SortOrder,
		IsActive:                     req.IsActive,
		ClearValuationFreightRate:    req.ClearValuationFreightRate,
		ClearValuationAntiDumpingPct: req.ClearValuationAntiDumpingPct,
		ClearValuationDutyPct:        req.ClearValuationDutyPct,
		ClearValuationTransportRate:  req.ClearValuationTransportRate,
		ClearValuationDefaultValue:   req.ClearValuationDefaultValue,
		UpdatedBy:                    getUserFromContext(ctx),
	}
	if _, err := h.updateItemHandler.Handle(ctx, cmd); err != nil {
		RecordRMGroupOperation(opUpdate, false)
		return &financev1.UpdateGroupItemResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	// UpdateItemHandler.Handle now returns the period-scoped
	// *rmgroup.DetailPeriodSnapshot rather than the anchor *rmgroup.Detail
	// (design §5.2 step 6), so the response's full Detail view (identity +
	// audit fields, per design §2.3) is rebuilt via the same period-aware
	// read path GetRMGroup uses.
	detail, inheritedFrom, err := h.findUpdatedDetail(ctx, req.GroupHeadId, req.GroupDetailId, period)
	if err != nil {
		RecordRMGroupOperation(opUpdate, false)
		return &financev1.UpdateGroupItemResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	RecordRMGroupOperation(opUpdate, true)
	if headID, parseErr := uuid.Parse(req.GroupHeadId); parseErr == nil {
		h.recalc.Publish(ctx, headID, string(apprmcost.TriggerDetailChange), getUserFromContext(ctx))
	}
	detailOut := rmGroupDetailToProto(detail)
	detailOut.InheritedFromPeriod = inheritedFrom
	return &financev1.UpdateGroupItemResponse{
		Base: successResponse("Group item updated"),
		Data: detailOut,
	}, nil
}

// findUpdatedDetail re-reads the head's details overlaid with period and
// returns the one matching groupDetailID plus its inherited_from_period
// marker, for building the UpdateGroupItem response after the write path
// stopped returning the anchor *rmgroup.Detail directly (see the comment at
// its call site).
func (h *RMGroupHandler) findUpdatedDetail(
	ctx context.Context, groupHeadID, groupDetailID, period string,
) (*rmgroupdomain.Detail, string, error) {
	result, err := h.getHandler.Handle(ctx, appgroup.GetQuery{
		HeadID:      groupHeadID,
		WithDetails: true,
		Period:      period,
	})
	if err != nil {
		return nil, "", err
	}
	for _, d := range result.Details {
		if d.ID().String() == groupDetailID {
			return d, result.DetailInheritedFrom[d.ID()], nil
		}
	}
	return nil, "", rmgroupdomain.ErrDetailNotFound
}

// ListUngroupedItems returns items from the sync feed with no active group.
func (h *RMGroupHandler) ListUngroupedItems(ctx context.Context, req *financev1.ListUngroupedItemsRequest) (*financev1.ListUngroupedItemsResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opListUngrouped, false)
		return &financev1.ListUngroupedItemsResponse{Base: baseResp}, nil
	}

	result, err := h.ungroupedHandler.Handle(ctx, appgroup.UngroupedQuery{
		Page:      int(req.Page),
		PageSize:  int(req.PageSize),
		Search:    req.Search,
		Scope:     groupingScopeFromProto(req.Scope),
		SortBy:    req.SortBy,
		SortOrder: req.SortOrder,
	})
	if err != nil {
		RecordRMGroupOperation(opListUngrouped, false)
		return &financev1.ListUngroupedItemsResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	items := make([]*financev1.UngroupedItem, len(result.Items))
	for i, it := range result.Items {
		items[i] = ungroupedItemToProto(it)
	}

	RecordRMGroupOperation(opListUngrouped, true)
	return &financev1.ListUngroupedItemsResponse{
		Base: successResponse("Ungrouped items retrieved successfully"),
		Data: items,
		Pagination: &commonv1.PaginationResponse{
			CurrentPage: result.CurrentPage,
			PageSize:    result.PageSize,
			TotalItems:  result.TotalItems,
			TotalPages:  result.TotalPages,
		},
	}, nil
}

// GetRMGroupItemRates returns per-item per-stage rates for a group + period.
func (h *RMGroupHandler) GetRMGroupItemRates(ctx context.Context, req *financev1.GetRMGroupItemRatesRequest) (*financev1.GetRMGroupItemRatesResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opGetItemRates, false)
		return &financev1.GetRMGroupItemRatesResponse{Base: baseResp}, nil
	}

	rows, err := h.itemRatesHandler.Handle(ctx, appgroup.GroupItemRatesQuery{
		HeadID: req.GroupHeadId,
		Period: req.Period,
	})
	if err != nil {
		RecordRMGroupOperation(opGetItemRates, false)
		return &financev1.GetRMGroupItemRatesResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	out := make([]*financev1.RMGroupItemRates, len(rows))
	for i, r := range rows {
		out[i] = groupItemRatesToProto(r)
	}

	RecordRMGroupOperation(opGetItemRates, true)
	return &financev1.GetRMGroupItemRatesResponse{
		Base: successResponse("Group item rates retrieved successfully"),
		Data: out,
	}, nil
}

func groupItemRatesToProto(r *appgroup.GroupItemRates) *financev1.RMGroupItemRates {
	return &financev1.RMGroupItemRates{
		ItemCode:    r.ItemCode,
		ItemName:    r.ItemName,
		GradeCode:   r.GradeCode,
		ItemGrade:   r.ItemGrade,
		UomCode:     r.UOMCode,
		IsActive:    r.IsActive,
		IsDummy:     r.IsDummy,
		Period:      r.Period,
		ConsQty:     r.ConsQty,
		ConsVal:     r.ConsVal,
		ConsRate:    r.ConsRate,
		StoresQty:   r.StoresQty,
		StoresVal:   r.StoresVal,
		StoresRate:  r.StoresRate,
		DeptQty:     r.DeptQty,
		DeptVal:     r.DeptVal,
		DeptRate:    r.DeptRate,
		LastPoQty1:  r.LastPOQty1,
		LastPoVal1:  r.LastPOVal1,
		LastPoRate1: r.LastPORate1,
		LastPoQty2:  r.LastPOQty2,
		LastPoVal2:  r.LastPOVal2,
		LastPoRate2: r.LastPORate2,
		LastPoQty3:  r.LastPOQty3,
		LastPoVal3:  r.LastPOVal3,
		LastPoRate3: r.LastPORate3,
	}
}

// rmGroupWriteErrToBase maps update/delete errors, giving ErrOilGroupInUse a 400
// with an is_oil_group validation error; everything else falls back to the
// generic message-based mapping.
func rmGroupWriteErrToBase(err error) *commonv1.BaseResponse {
	if errors.Is(err, rmgroupdomain.ErrOilGroupInUse) {
		return &commonv1.BaseResponse{
			IsSuccess:  false,
			StatusCode: "400",
			Message:    err.Error(),
			ValidationErrors: []*commonv1.ValidationError{
				{Field: "is_oil_group", Message: err.Error()},
			},
		}
	}
	return domainErrorToBaseResponse(err)
}

// =============================================================================
// Entity → proto mappers
// =============================================================================

func rmGroupHeadToProto(h *rmgroupdomain.Head) *financev1.RMGroupHead {
	out := &financev1.RMGroupHead{
		GroupHeadId:       h.ID().String(),
		GroupCode:         h.Code().String(),
		GroupName:         h.Name(),
		Description:       h.Description(),
		Colourant:         h.Colorant(),
		CiName:            h.CIName(),
		CostPercentage:    h.CostPercentage(),
		CostPerKg:         h.CostPerKg(),
		FlagValuation:     flagToProto(h.FlagValuation()),
		FlagMarketing:     flagToProto(h.FlagMarketing()),
		FlagSimulation:    flagToProto(h.FlagSimulation()),
		InitValValuation:  h.InitValValuation(),
		InitValMarketing:  h.InitValMarketing(),
		InitValSimulation: h.InitValSimulation(),
		IsActive:          h.IsActive(),
		IsOilGroup:        h.IsOilGroup(),
		Denier:            denierToProto(h.Denier()),
		DenierUseDraft:    h.DenierUseDraft(),
		Audit: &commonv1.AuditInfo{
			CreatedAt: h.CreatedAt().Format(time.RFC3339),
			CreatedBy: h.CreatedBy(),
		},
	}
	if h.UpdatedAt() != nil {
		out.Audit.UpdatedAt = h.UpdatedAt().Format(time.RFC3339)
	}
	if h.UpdatedBy() != nil {
		out.Audit.UpdatedBy = *h.UpdatedBy()
	}
	// V2 fields.
	mi := h.MarketingInputs()
	out.MarketingFreightRate = mi.FreightRate
	out.MarketingAntiDumpingPct = mi.AntiDumpingPct
	out.MarketingDefaultValue = mi.DefaultValue
	out.ValuationFlag = valuationFlagToProto(mi.ValuationFlag)
	out.MarketingFlag = marketingFlagToProto(mi.MarketingFlag)
	return out
}

func rmGroupDetailToProto(d *rmgroupdomain.Detail) *financev1.RMGroupDetail {
	out := &financev1.RMGroupDetail{
		GroupDetailId:    d.ID().String(),
		GroupHeadId:      d.HeadID().String(),
		ItemCode:         d.ItemCode().String(),
		ItemName:         d.ItemName(),
		ItemTypeCode:     d.ItemTypeCode(),
		GradeCode:        d.GradeCode(),
		ItemGrade:        d.ItemGrade(),
		UomCode:          d.UOMCode(),
		MarketPercentage: d.MarketPercentage(),
		MarketValueRp:    d.MarketValueRp(),
		SortOrder:        d.SortOrder(),
		IsActive:         d.IsActive(),
		IsDummy:          d.IsDummy(),
		Audit: &commonv1.AuditInfo{
			CreatedAt: d.CreatedAt().Format(time.RFC3339),
			CreatedBy: d.CreatedBy(),
		},
	}
	if d.UpdatedAt() != nil {
		out.Audit.UpdatedAt = d.UpdatedAt().Format(time.RFC3339)
	}
	if d.UpdatedBy() != nil {
		out.Audit.UpdatedBy = *d.UpdatedBy()
	}
	// V2 fields.
	vi := d.ValuationInputs()
	out.ValuationFreightRate = vi.FreightRate
	out.ValuationAntiDumpingPct = vi.AntiDumpingPct
	out.ValuationDutyPct = vi.DutyPct
	out.ValuationTransportRate = vi.TransportRate
	out.ValuationDefaultValue = vi.DefaultValue
	return out
}

// valuationFlagToProto maps a domain ValuationFlag to its proto enum.
func valuationFlagToProto(f rmgroupdomain.ValuationFlag) financev1.RMValuationFlag {
	switch f {
	case rmgroupdomain.ValuationFlagCR:
		return financev1.RMValuationFlag_RM_VALUATION_FLAG_CR
	case rmgroupdomain.ValuationFlagSR:
		return financev1.RMValuationFlag_RM_VALUATION_FLAG_SR
	case rmgroupdomain.ValuationFlagPR:
		return financev1.RMValuationFlag_RM_VALUATION_FLAG_PR
	case rmgroupdomain.ValuationFlagCL:
		return financev1.RMValuationFlag_RM_VALUATION_FLAG_CL
	case rmgroupdomain.ValuationFlagSL:
		return financev1.RMValuationFlag_RM_VALUATION_FLAG_SL
	case rmgroupdomain.ValuationFlagFL:
		return financev1.RMValuationFlag_RM_VALUATION_FLAG_FL
	default:
		return financev1.RMValuationFlag_RM_VALUATION_FLAG_UNSPECIFIED
	}
}

// marketingFlagToProto maps a domain MarketingFlag to its proto enum.
func marketingFlagToProto(f rmgroupdomain.MarketingFlag) financev1.RMMarketingFlag {
	switch f {
	case rmgroupdomain.MarketingFlagSP:
		return financev1.RMMarketingFlag_RM_MARKETING_FLAG_SP
	case rmgroupdomain.MarketingFlagPP:
		return financev1.RMMarketingFlag_RM_MARKETING_FLAG_PP
	case rmgroupdomain.MarketingFlagFP:
		return financev1.RMMarketingFlag_RM_MARKETING_FLAG_FP
	default:
		return financev1.RMMarketingFlag_RM_MARKETING_FLAG_UNSPECIFIED
	}
}

// protoValuationFlagToString converts proto enum to the domain string form
// (returns "" for UNSPECIFIED so AUTO is the default).
func protoValuationFlagToString(f financev1.RMValuationFlag) string {
	switch f {
	case financev1.RMValuationFlag_RM_VALUATION_FLAG_CR:
		return "CR"
	case financev1.RMValuationFlag_RM_VALUATION_FLAG_SR:
		return "SR"
	case financev1.RMValuationFlag_RM_VALUATION_FLAG_PR:
		return "PR"
	case financev1.RMValuationFlag_RM_VALUATION_FLAG_CL:
		return "CL"
	case financev1.RMValuationFlag_RM_VALUATION_FLAG_SL:
		return "SL"
	case financev1.RMValuationFlag_RM_VALUATION_FLAG_FL:
		return "FL"
	default:
		return ""
	}
}

// protoMarketingFlagToString converts proto enum to the domain string form.
func protoMarketingFlagToString(f financev1.RMMarketingFlag) string {
	switch f {
	case financev1.RMMarketingFlag_RM_MARKETING_FLAG_SP:
		return "SP"
	case financev1.RMMarketingFlag_RM_MARKETING_FLAG_PP:
		return "PP"
	case financev1.RMMarketingFlag_RM_MARKETING_FLAG_FP:
		return "FP"
	default:
		return ""
	}
}

func ungroupedItemToProto(it *appgroup.GroupingMonitorItem) *financev1.UngroupedItem {
	return &financev1.UngroupedItem{
		ItemCode:    it.ItemCode,
		ItemName:    it.ItemName,
		GradeCode:   it.GradeCode,
		ItemGrade:   it.GradeName,
		UomCode:     it.UOM,
		GroupHeadId: it.GroupHeadID,
		GroupCode:   it.GroupCode,
		GroupName:   it.GroupName,
		SortOrder:   it.SortOrder,
		AssignedAt:  it.AssignedAt,
	}
}

// groupingScopeFromProto maps the proto scope enum to the application
// layer's GroupingScope. UNSPECIFIED defaults to Ungrouped.
func groupingScopeFromProto(s financev1.RMGroupingScope) appgroup.GroupingScope {
	if s == financev1.RMGroupingScope_RM_GROUPING_SCOPE_GROUPED {
		return appgroup.GroupingScopeGrouped
	}
	return appgroup.GroupingScopeUngrouped
}

func skippedItemToProto(s appgroup.SkippedItem) *financev1.SkippedItem {
	out := &financev1.SkippedItem{
		ItemCode: s.ItemCode,
	}
	if s.OwningGroupID != nil {
		out.OwningGroupHeadId = s.OwningGroupID.String()
	}
	if s.OwningDetailID != nil {
		out.OwningGroupDetailId = s.OwningDetailID.String()
	}
	return out
}

// flagToProto maps a domain Flag to its proto counterpart.
func flagToProto(f rmgroupdomain.Flag) financev1.RMGroupFlag {
	switch f {
	case rmgroupdomain.FlagInit:
		return financev1.RMGroupFlag_RM_GROUP_FLAG_INIT
	case rmgroupdomain.FlagCons:
		return financev1.RMGroupFlag_RM_GROUP_FLAG_CONS
	case rmgroupdomain.FlagStores:
		return financev1.RMGroupFlag_RM_GROUP_FLAG_STORES
	case rmgroupdomain.FlagDept:
		return financev1.RMGroupFlag_RM_GROUP_FLAG_DEPT
	case rmgroupdomain.FlagPO1:
		return financev1.RMGroupFlag_RM_GROUP_FLAG_PO_1
	case rmgroupdomain.FlagPO2:
		return financev1.RMGroupFlag_RM_GROUP_FLAG_PO_2
	case rmgroupdomain.FlagPO3:
		return financev1.RMGroupFlag_RM_GROUP_FLAG_PO_3
	default:
		return financev1.RMGroupFlag_RM_GROUP_FLAG_UNSPECIFIED
	}
}

// protoFlagToString maps proto flag to its canonical string form (domain Flag underlying value).
func protoFlagToString(f financev1.RMGroupFlag) string {
	switch f {
	case financev1.RMGroupFlag_RM_GROUP_FLAG_INIT:
		return string(rmgroupdomain.FlagInit)
	case financev1.RMGroupFlag_RM_GROUP_FLAG_CONS:
		return string(rmgroupdomain.FlagCons)
	case financev1.RMGroupFlag_RM_GROUP_FLAG_STORES:
		return string(rmgroupdomain.FlagStores)
	case financev1.RMGroupFlag_RM_GROUP_FLAG_DEPT:
		return string(rmgroupdomain.FlagDept)
	case financev1.RMGroupFlag_RM_GROUP_FLAG_PO_1:
		return string(rmgroupdomain.FlagPO1)
	case financev1.RMGroupFlag_RM_GROUP_FLAG_PO_2:
		return string(rmgroupdomain.FlagPO2)
	case financev1.RMGroupFlag_RM_GROUP_FLAG_PO_3:
		return string(rmgroupdomain.FlagPO3)
	case financev1.RMGroupFlag_RM_GROUP_FLAG_UNSPECIFIED:
		return ""
	default:
		return ""
	}
}

func removeModeFromProto(m financev1.RemoveItemsMode) appgroup.RemoveMode {
	switch m {
	case financev1.RemoveItemsMode_REMOVE_ITEMS_MODE_DEACTIVATE:
		return appgroup.RemoveModeDeactivate
	case financev1.RemoveItemsMode_REMOVE_ITEMS_MODE_SOFT_DELETE:
		return appgroup.RemoveModeSoftDelete
	case financev1.RemoveItemsMode_REMOVE_ITEMS_MODE_UNSPECIFIED:
		return appgroup.RemoveModeSoftDelete
	default:
		return appgroup.RemoveModeSoftDelete
	}
}

// ExportRMGroups generates the single-sheet Finance-format Excel for a period.
func (h *RMGroupHandler) ExportRMGroups(ctx context.Context, req *financev1.ExportRMGroupsRequest) (*financev1.ExportRMGroupsResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opExport, false)
		return &financev1.ExportRMGroupsResponse{Base: baseResp}, nil
	}

	query := appgroup.ExportQuery{Search: req.Search, Period: req.Period}
	switch req.ActiveFilter {
	case financev1.ActiveFilter_ACTIVE_FILTER_ACTIVE:
		v := true
		query.IsActive = &v
	case financev1.ActiveFilter_ACTIVE_FILTER_INACTIVE:
		v := false
		query.IsActive = &v
	case financev1.ActiveFilter_ACTIVE_FILTER_UNSPECIFIED:
	}
	for _, idStr := range req.GroupHeadIds {
		id, perr := uuid.Parse(idStr)
		if perr != nil {
			RecordRMGroupOperation(opExport, false)
			resp := &financev1.ExportRMGroupsResponse{Base: &commonv1.BaseResponse{
				IsSuccess:  false,
				StatusCode: "400",
				Message:    "invalid group_head_id: " + idStr,
			}}
			return resp, nil //nolint:nilerr // validation error returned via BaseResponse
		}
		query.GroupHeadIDs = append(query.GroupHeadIDs, id)
	}

	result, err := h.exportHandler.Handle(ctx, query)
	if err != nil {
		RecordRMGroupOperation(opExport, false)
		return &financev1.ExportRMGroupsResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	RecordRMGroupOperation(opExport, true)
	return &financev1.ExportRMGroupsResponse{
		Base:        successResponse("RM Groups exported successfully"),
		FileContent: result.FileContent,
		FileName:    result.FileName,
	}, nil
}

// ImportRMGroups parses a 2-sheet Excel and upserts heads + details.
func (h *RMGroupHandler) ImportRMGroups(ctx context.Context, req *financev1.ImportRMGroupsRequest) (*financev1.ImportRMGroupsResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opImport, false)
		return &financev1.ImportRMGroupsResponse{Base: baseResp}, nil
	}

	result, err := h.importHandler.Handle(ctx, appgroup.ImportCommand{
		FileContent:     req.FileContent,
		FileName:        req.FileName,
		DuplicateAction: req.DuplicateAction,
		CreatedBy:       getUserFromContext(ctx),
	})
	if err != nil {
		RecordRMGroupOperation(opImport, false)
		return &financev1.ImportRMGroupsResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	errs := make([]*financev1.ImportError, len(result.Errors))
	for i, e := range result.Errors {
		errs[i] = &financev1.ImportError{
			RowNumber: e.RowNumber,
			Field:     e.Field,
			Message:   e.Message,
		}
	}

	RecordRMGroupOperation(opImport, true)
	return &financev1.ImportRMGroupsResponse{
		Base:          successResponse("RM Groups imported"),
		GroupsCreated: result.GroupsCreated,
		GroupsUpdated: result.GroupsUpdated,
		GroupsSkipped: result.GroupsSkipped,
		ItemsAdded:    result.ItemsAdded,
		ItemsSkipped:  result.ItemsSkipped,
		FailedCount:   result.FailedCount,
		Errors:        errs,
	}, nil
}

// DownloadRMGroupTemplate returns the blank 2-sheet import template.
func (h *RMGroupHandler) DownloadRMGroupTemplate(_ context.Context, req *financev1.DownloadRMGroupTemplateRequest) (*financev1.DownloadRMGroupTemplateResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opTemplate, false)
		return &financev1.DownloadRMGroupTemplateResponse{Base: baseResp}, nil
	}

	result, err := h.templateHandler.Handle()
	if err != nil {
		RecordRMGroupOperation(opTemplate, false)
		return &financev1.DownloadRMGroupTemplateResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	RecordRMGroupOperation(opTemplate, true)
	return &financev1.DownloadRMGroupTemplateResponse{
		Base:        successResponse("RM Group template generated"),
		FileContent: result.FileContent,
		FileName:    result.FileName,
	}, nil
}

// ExportUngroupedItems exports ungrouped items matching the filter to Excel.
func (h *RMGroupHandler) ExportUngroupedItems(ctx context.Context, req *financev1.ExportUngroupedItemsRequest) (*financev1.ExportUngroupedItemsResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opExport, false)
		return &financev1.ExportUngroupedItemsResponse{Base: baseResp}, nil
	}

	result, err := h.ungroupedExport.Handle(ctx, appgroup.UngroupedExportQuery{
		Search:    req.Search,
		Scope:     groupingScopeFromProto(req.Scope),
		SortBy:    req.SortBy,
		SortOrder: req.SortOrder,
	})
	if err != nil {
		RecordRMGroupOperation(opExport, false)
		return &financev1.ExportUngroupedItemsResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	RecordRMGroupOperation(opExport, true)
	return &financev1.ExportUngroupedItemsResponse{
		Base:        successResponse("Ungrouped items exported successfully"),
		FileContent: result.FileContent,
		FileName:    result.FileName,
	}, nil
}

// ImportGroupItems bulk-adds items to a specific existing group from Excel.
func (h *RMGroupHandler) ImportGroupItems(ctx context.Context, req *financev1.ImportGroupItemsRequest) (*financev1.ImportGroupItemsResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opImport, false)
		return &financev1.ImportGroupItemsResponse{Base: baseResp}, nil
	}

	result, err := h.importItemsHandler.Handle(ctx, appgroup.ImportGroupItemsCommand{
		HeadID:      req.GroupHeadId,
		FileContent: req.FileContent,
		FileName:    req.FileName,
		CreatedBy:   getUserFromContext(ctx),
	})
	if err != nil {
		RecordRMGroupOperation(opImport, false)
		return &financev1.ImportGroupItemsResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	errs := make([]*financev1.ImportError, len(result.Errors))
	for i, e := range result.Errors {
		errs[i] = &financev1.ImportError{
			RowNumber: e.RowNumber,
			Field:     e.Field,
			Message:   e.Message,
		}
	}
	skipped := make([]*financev1.SkippedItem, len(result.Skipped))
	for i, s := range result.Skipped {
		skipped[i] = skippedItemToProto(s)
	}

	RecordRMGroupOperation(opImport, true)

	// Trigger a recalc if any items were actually added.
	if result.ItemsAdded > 0 {
		if headID, parseErr := uuid.Parse(req.GroupHeadId); parseErr == nil {
			h.recalc.Publish(ctx, headID, string(apprmcost.TriggerDetailChange), getUserFromContext(ctx))
		}
	}

	return &financev1.ImportGroupItemsResponse{
		Base:         successResponse("Items imported"),
		ItemsAdded:   result.ItemsAdded,
		ItemsSkipped: result.ItemsSkipped,
		FailedCount:  result.FailedCount,
		Errors:       errs,
		Skipped:      skipped,
	}, nil
}

// DownloadGroupItemsTemplate returns a one-sheet Excel template matching
// the columns ImportGroupItems expects.
func (h *RMGroupHandler) DownloadGroupItemsTemplate(_ context.Context, req *financev1.DownloadGroupItemsTemplateRequest) (*financev1.DownloadGroupItemsTemplateResponse, error) {
	if baseResp := h.validationHelper.ValidateRequest(req); baseResp != nil {
		RecordRMGroupOperation(opTemplate, false)
		return &financev1.DownloadGroupItemsTemplateResponse{Base: baseResp}, nil
	}
	result, err := h.itemsTemplate.Handle()
	if err != nil {
		RecordRMGroupOperation(opTemplate, false)
		return &financev1.DownloadGroupItemsTemplateResponse{Base: domainErrorToBaseResponse(err)}, nil
	}
	RecordRMGroupOperation(opTemplate, true)
	return &financev1.DownloadGroupItemsTemplateResponse{
		Base:        successResponse("RM Group items template generated"),
		FileContent: result.FileContent,
		FileName:    result.FileName,
	}, nil
}

// RecordRMGroupOperation records an RM Group operation metric.
func RecordRMGroupOperation(operation string, success bool) {
	rmGroupOperationsTotal.WithLabelValues(operation, metricStatus(success)).Inc()
}

// denierToProto maps a nullable denier to the plain proto double (NULL -> 0).
func denierToProto(d *float64) float64 {
	if d == nil {
		return 0
	}
	return *d
}
