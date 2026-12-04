package grpc

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/costcalc"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/costsheet"
	costcalcdom "github.com/mutugading/goapps-backend/services/finance/internal/domain/costcalc"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/job"
)

// CostCalcHandler implements financev1.CostCalcServiceServer by delegating to
// the costcalc application handlers. S8b: single-product TriggerCalcJob is the
// only end-to-end path; other scopes return Unimplemented via ErrScopeNotYetSupported.
type CostCalcHandler struct {
	financev1.UnimplementedCostCalcServiceServer
	triggerH         *costcalc.TriggerJobHandler
	getJobH          *costcalc.GetJobHandler
	listJobsH        *costcalc.ListJobsHandler
	listChunksH      *costcalc.ListChunksHandler
	listJobProductsH *costcalc.ListJobProductsHandler
	cancelJobH       *costcalc.CancelJobHandler
	getResultH       *costcalc.GetCostResultHandler
	getBreakdownH    *costcalc.GetCostBreakdownHandler
	listHistoryH     *costcalc.ListCostHistoryHandler
	listResultsH     *costcalc.ListCostResultsHandler
	periodsH         *costcalc.PeriodsHandler
	verifyH          *costcalc.VerifyCostHandler
	approveH         *costcalc.ApproveCostHandler
	bulkVerifyH      *costcalc.BulkTransitionHandler
	bulkApproveH     *costcalc.BulkTransitionHandler
	routeSheetH      *costcalc.GetRouteCostSheetHandler
	sheetExportH     *costsheet.RequestExportHandler
	sheetURLH        *costsheet.GetExportURLHandler
	sheetBatchH      *costsheet.ListBatchChildrenHandler
	sheetChildURLH   *costsheet.GetBatchChildDownloadURLHandler
	sheetStatusH     *costsheet.GetJobStatusHandler
	sheetZipH        *costsheet.DownloadBatchZipHandler
	sheetListH       *costsheet.ListExportJobsHandler
	// svc gives ProcessChunkInternal direct access to Service.ProcessChunk;
	// the worker invokes this RPC with the chunk payload off the RMQ queue.
	svc *costcalc.Service
}

// NewCostCalcHandler wires the 11 application handlers + the Service behind the
// gRPC service. The Service is required so the worker-facing
// ProcessChunkInternal RPC can call Service.ProcessChunk directly.
func NewCostCalcHandler(
	svc *costcalc.Service,
	triggerH *costcalc.TriggerJobHandler,
	getJobH *costcalc.GetJobHandler,
	listJobsH *costcalc.ListJobsHandler,
	listChunksH *costcalc.ListChunksHandler,
	listJobProductsH *costcalc.ListJobProductsHandler,
	cancelJobH *costcalc.CancelJobHandler,
	getResultH *costcalc.GetCostResultHandler,
	getBreakdownH *costcalc.GetCostBreakdownHandler,
	listHistoryH *costcalc.ListCostHistoryHandler,
	listResultsH *costcalc.ListCostResultsHandler,
	periodsH *costcalc.PeriodsHandler,
	verifyH *costcalc.VerifyCostHandler,
	approveH *costcalc.ApproveCostHandler,
	routeSheetH *costcalc.GetRouteCostSheetHandler,
	sheetExportH *costsheet.RequestExportHandler,
	sheetURLH *costsheet.GetExportURLHandler,
	sheetBatchH *costsheet.ListBatchChildrenHandler,
	sheetChildURLH *costsheet.GetBatchChildDownloadURLHandler,
	sheetStatusH *costsheet.GetJobStatusHandler,
	sheetZipH *costsheet.DownloadBatchZipHandler,
	sheetListH *costsheet.ListExportJobsHandler,
) *CostCalcHandler {
	return &CostCalcHandler{
		svc:              svc,
		triggerH:         triggerH,
		getJobH:          getJobH,
		listJobsH:        listJobsH,
		listChunksH:      listChunksH,
		listJobProductsH: listJobProductsH,
		cancelJobH:       cancelJobH,
		getResultH:       getResultH,
		getBreakdownH:    getBreakdownH,
		listHistoryH:     listHistoryH,
		listResultsH:     listResultsH,
		periodsH:         periodsH,
		verifyH:          verifyH,
		approveH:         approveH,
		bulkVerifyH:      costcalc.NewBulkVerifyHandler(svc, verifyH),
		bulkApproveH:     costcalc.NewBulkApproveHandler(svc, approveH),
		routeSheetH:      routeSheetH,
		sheetExportH:     sheetExportH,
		sheetURLH:        sheetURLH,
		sheetBatchH:      sheetBatchH,
		sheetChildURLH:   sheetChildURLH,
		sheetStatusH:     sheetStatusH,
		sheetZipH:        sheetZipH,
		sheetListH:       sheetListH,
	}
}

// =============================================================================
// RPCs
// =============================================================================

// TriggerCalcJob creates a calc job and (for SINGLE_PRODUCT) runs it inline.
func (h *CostCalcHandler) TriggerCalcJob(ctx context.Context, req *financev1.TriggerCalcJobRequest) (*financev1.TriggerCalcJobResponse, error) {
	actor, _ := GetUserIDFromCtx(ctx)
	job, err := h.triggerH.Handle(ctx, costcalc.TriggerCommand{
		Period:              req.GetPeriod(),
		CalcType:            protoToCalcType(req.GetCalculationType()),
		Scope:               protoToScope(req.GetScope()),
		ProductSysID:        req.GetProductSysId(),
		RouteHeadID:         req.GetRouteHeadId(),
		ProductTypeIDFilter: req.GetProductTypeIdFilter(),
		TriggeredBy:         "MANUAL",
		Actor:               actor,
	})
	if err != nil {
		return &financev1.TriggerCalcJobResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.TriggerCalcJobResponse{
		Base: successResponse("calc job triggered"),
		Job:  jobToProto(job),
	}, nil
}

// GetCalcJob fetches one job by id.
func (h *CostCalcHandler) GetCalcJob(ctx context.Context, req *financev1.GetCalcJobRequest) (*financev1.GetCalcJobResponse, error) {
	job, err := h.getJobH.Handle(ctx, costcalc.GetJobQuery{JobID: req.GetJobId()})
	if err != nil {
		return &financev1.GetCalcJobResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.GetCalcJobResponse{
		Base: successResponse("OK"),
		Job:  jobToProto(job),
	}, nil
}

// ListCalcJobs returns a paginated, filtered list of jobs.
func (h *CostCalcHandler) ListCalcJobs(ctx context.Context, req *financev1.ListCalcJobsRequest) (*financev1.ListCalcJobsResponse, error) {
	page := int(req.GetPagination().GetPage())
	pageSize := int(req.GetPagination().GetPageSize())
	res, err := h.listJobsH.Handle(ctx, costcalc.ListJobsQuery{
		Period:      req.GetPeriod(),
		CalcType:    protoToCalcType(req.GetCalculationType()),
		Status:      protoToCalcJobStatus(req.GetStatus()),
		TriggeredBy: req.GetTriggeredBy(),
		Page:        page,
		PageSize:    pageSize,
	})
	if err != nil {
		return &financev1.ListCalcJobsResponse{Base: costCalcErrToBase(err)}, nil
	}
	items := make([]*financev1.CalJob, 0, len(res.Items))
	for _, j := range res.Items {
		items = append(items, jobToProto(j))
	}
	return &financev1.ListCalcJobsResponse{
		Base:       successResponse("OK"),
		Items:      items,
		Pagination: calcPaginationResponse(res.Page, res.PageSize, res.Total),
	}, nil
}

// ListCalcJobChunks returns chunks for one job.
func (h *CostCalcHandler) ListCalcJobChunks(ctx context.Context, req *financev1.ListCalcJobChunksRequest) (*financev1.ListCalcJobChunksResponse, error) {
	q := costcalc.ListChunksQuery{
		JobID:    req.GetJobId(),
		Page:     int(req.GetPagination().GetPage()),
		PageSize: int(req.GetPagination().GetPageSize()),
	}
	if w := req.GetWaveNo(); w > 0 {
		wave := int(w)
		q.WaveNo = &wave
	}
	if s := req.GetStatus(); s != financev1.ChunkStatus_CHUNK_STATUS_UNSPECIFIED {
		cs := protoToChunkStatus(s)
		q.Status = &cs
	}
	res, err := h.listChunksH.Handle(ctx, q)
	if err != nil {
		return &financev1.ListCalcJobChunksResponse{Base: costCalcErrToBase(err)}, nil
	}
	items := make([]*financev1.CalJobChunk, 0, len(res.Items))
	for _, c := range res.Items {
		items = append(items, chunkToProto(c))
	}
	return &financev1.ListCalcJobChunksResponse{
		Base:       successResponse("OK"),
		Items:      items,
		Pagination: calcPaginationResponse(res.Page, res.PageSize, res.Total),
	}, nil
}

// ListCalcJobProducts returns per-product execution rows for one job.
func (h *CostCalcHandler) ListCalcJobProducts(ctx context.Context, req *financev1.ListCalcJobProductsRequest) (*financev1.ListCalcJobProductsResponse, error) {
	res, err := h.listJobProductsH.Handle(ctx, costcalc.ListJobProductsQuery{
		JobID:    req.GetJobId(),
		Status:   protoToJobProductStatus(req.GetStatus()),
		Page:     int(req.GetPagination().GetPage()),
		PageSize: int(req.GetPagination().GetPageSize()),
	})
	if err != nil {
		return &financev1.ListCalcJobProductsResponse{Base: costCalcErrToBase(err)}, nil
	}
	items := make([]*financev1.CalJobProduct, 0, len(res.Items))
	for _, p := range res.Items {
		items = append(items, jobProductToProto(p))
	}
	return &financev1.ListCalcJobProductsResponse{
		Base:       successResponse("OK"),
		Items:      items,
		Pagination: calcPaginationResponse(res.Page, res.PageSize, res.Total),
	}, nil
}

// CancelCalcJob cancels a running job.
func (h *CostCalcHandler) CancelCalcJob(ctx context.Context, req *financev1.CancelCalcJobRequest) (*financev1.CancelCalcJobResponse, error) {
	actor, _ := GetUserIDFromCtx(ctx)
	job, err := h.cancelJobH.Handle(ctx, costcalc.CancelJobCommand{
		JobID:  req.GetJobId(),
		Actor:  actor,
		Reason: req.GetReason(),
	})
	if err != nil {
		return &financev1.CancelCalcJobResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.CancelCalcJobResponse{
		Base: successResponse("calc job cancelled"),
		Job:  jobToProto(job),
	}, nil
}

// GetCostResult returns the active cost result for a product/period/type.
func (h *CostCalcHandler) GetCostResult(ctx context.Context, req *financev1.GetCostResultRequest) (*financev1.GetCostResultResponse, error) {
	r, err := h.getResultH.Handle(ctx, costcalc.GetCostResultQuery{
		ProductSysID: req.GetProductSysId(),
		Period:       req.GetPeriod(),
		CalcType:     protoToCalcType(req.GetCalculationType()),
	})
	if err != nil {
		return &financev1.GetCostResultResponse{Base: costCalcErrToBase(err)}, nil
	}
	pb := resultToProto(r.Result)
	applyResultDisplay(pb, r.ResultDisplay)
	return &financev1.GetCostResultResponse{
		Base:   successResponse("OK"),
		Result: pb,
	}, nil
}

// GetCostBreakdown returns the full drill-down view.
func (h *CostCalcHandler) GetCostBreakdown(ctx context.Context, req *financev1.GetCostBreakdownRequest) (*financev1.GetCostBreakdownResponse, error) {
	view, err := h.getBreakdownH.Handle(ctx, costcalc.GetCostBreakdownQuery{
		ProductSysID: req.GetProductSysId(),
		Period:       req.GetPeriod(),
		CalcType:     protoToCalcType(req.GetCalculationType()),
	})
	if err != nil {
		return &financev1.GetCostBreakdownResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.GetCostBreakdownResponse{
		Base:      successResponse("OK"),
		Breakdown: breakdownToProto(view),
	}, nil
}

// GetRouteCostSheet returns every route stage of a product as one column set,
// the backing data for the product cost sheet export.
func (h *CostCalcHandler) GetRouteCostSheet(ctx context.Context, req *financev1.GetRouteCostSheetRequest) (*financev1.GetRouteCostSheetResponse, error) {
	stages, err := h.routeSheetH.Handle(ctx, costcalc.GetRouteCostSheetQuery{
		ProductSysID: req.GetProductSysId(),
		Period:       req.GetPeriod(),
		CalcType:     protoToCalcType(req.GetCalculationType()),
	})
	if err != nil {
		return &financev1.GetRouteCostSheetResponse{Base: costCalcErrToBase(err)}, nil
	}
	out := make([]*financev1.RouteCostSheetStage, 0, len(stages))
	for i := range stages {
		out = append(out, routeCostSheetStageToProto(stages[i]))
	}
	return &financev1.GetRouteCostSheetResponse{
		Base:   successResponse("OK"),
		Stages: out,
	}, nil
}

// routeCostSheetStageToProto maps one application stage to its proto form. The
// param snapshot is already stringified upstream, so it transfers as-is.
func routeCostSheetStageToProto(s costcalc.RouteCostSheetStage) *financev1.RouteCostSheetStage {
	return &financev1.RouteCostSheetStage{
		RouteLevel:    s.RouteLevel,
		RouteSeq:      s.RouteSeq,
		RouteName:     s.RouteName,
		ItemCode:      s.ItemCode,
		ProductName:   s.ProductName,
		ShadeCode:     s.ShadeCode,
		ShadeName:     s.ShadeName,
		ProductSysId:  s.ProductSysID,
		HasCost:       s.HasCost,
		ParamSnapshot: s.ParamSnapshot,
	}
}

// RequestProductCostSheetExport queues an asynchronous A4 xlsx export job. The
// worker renders one sheet per product and uploads the workbook to MinIO; the
// caller is notified via the IAM notification system when it is ready.
func (h *CostCalcHandler) RequestProductCostSheetExport(
	ctx context.Context, req *financev1.RequestProductCostSheetExportRequest,
) (*financev1.RequestProductCostSheetExportResponse, error) {
	if h.sheetExportH == nil {
		return &financev1.RequestProductCostSheetExportResponse{
			Base: ErrorResponse("503", "export queue unavailable"),
		}, nil
	}
	userID, ok := GetUserIDFromCtx(ctx)
	if !ok || userID == "" {
		return &financev1.RequestProductCostSheetExportResponse{
			Base: ErrorResponse("401", "not authenticated"),
		}, nil
	}

	res, err := h.sheetExportH.Handle(ctx, costsheet.RequestExportCommand{
		Period:           req.GetPeriod(),
		CalcType:         protoToCalcType(req.GetCalculationType()),
		ProductTypeIDs:   req.GetProductTypeIds(),
		Search:           req.GetSearch(),
		Status:           protoToResultStatusString(req.GetStatus()),
		ShadeCodes:       req.GetShadeCodes(),
		RMGroupCodes:     req.GetRmGroupCodes(),
		ProductSysIDs:    req.GetProductSysIds(),
		Layout:           protoToExportLayout(req.GetLayout()),
		RequestingUserID: userID,
		CreatedBy:        getUserFromContext(ctx),
	})
	if err != nil {
		return &financev1.RequestProductCostSheetExportResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.RequestProductCostSheetExportResponse{
		Base: successResponse("Export queued. You will be notified when the file is ready."),
		Data: productCostSheetExportJobInfoFromExecution(res.Execution),
	}, nil
}

// productCostSheetExportJobInfoFromExecution maps a job.Execution (either a
// standalone export job or a batch-tracking parent) to the wire message.
// Non-batch jobs report is_batch=false with all counters at zero.
func productCostSheetExportJobInfoFromExecution(exec *job.Execution) *financev1.ProductCostSheetExportJobInfo {
	return &financev1.ProductCostSheetExportJobInfo{
		JobId:             exec.ID().String(),
		JobCode:           exec.Code().String(),
		Status:            string(exec.Status()),
		IsBatch:           exec.IsParent(),
		TotalChildren:     safeIntToInt32(exec.TotalChildren()),
		CompletedChildren: safeIntToInt32(exec.CompletedChildren()),
		FailedChildren:    safeIntToInt32(exec.FailedChildren()),
		Layout:            exportLayoutToProto(costsheet.LayoutFromParams(exec.Params())),
	}
}

// protoToExportLayout maps the wire layout to the application layout.
// UNSPECIFIED (and any unknown value) is the original combined layout.
func protoToExportLayout(l financev1.CostSheetExportLayout) costsheet.ExportLayout {
	switch l {
	case financev1.CostSheetExportLayout_COST_SHEET_EXPORT_LAYOUT_HORIZONTAL:
		return costsheet.LayoutHorizontal
	case financev1.CostSheetExportLayout_COST_SHEET_EXPORT_LAYOUT_VERTICAL:
		return costsheet.LayoutVertical
	case financev1.CostSheetExportLayout_COST_SHEET_EXPORT_LAYOUT_UNSPECIFIED,
		financev1.CostSheetExportLayout_COST_SHEET_EXPORT_LAYOUT_COMBINED:
		return costsheet.LayoutCombined
	}
	return costsheet.LayoutCombined
}

// exportLayoutToProto maps a job's layout to the wire enum. Jobs queued before
// layouts existed resolve to combined and report COMBINED.
func exportLayoutToProto(l costsheet.ExportLayout) financev1.CostSheetExportLayout {
	switch l {
	case costsheet.LayoutHorizontal:
		return financev1.CostSheetExportLayout_COST_SHEET_EXPORT_LAYOUT_HORIZONTAL
	case costsheet.LayoutVertical:
		return financev1.CostSheetExportLayout_COST_SHEET_EXPORT_LAYOUT_VERTICAL
	case costsheet.LayoutCombined:
		return financev1.CostSheetExportLayout_COST_SHEET_EXPORT_LAYOUT_COMBINED
	}
	return financev1.CostSheetExportLayout_COST_SHEET_EXPORT_LAYOUT_COMBINED
}

// GetProductCostSheetDownloadURL presigns the finished export artifact for the
// job's owner.
func (h *CostCalcHandler) GetProductCostSheetDownloadURL(
	ctx context.Context, req *financev1.GetProductCostSheetDownloadURLRequest,
) (*financev1.GetProductCostSheetDownloadURLResponse, error) {
	if h.sheetURLH == nil {
		return &financev1.GetProductCostSheetDownloadURLResponse{
			Base: ErrorResponse("503", "storage unavailable"),
		}, nil
	}
	jobID, err := uuid.Parse(req.GetJobId())
	if err != nil {
		return &financev1.GetProductCostSheetDownloadURLResponse{ //nolint:nilerr // error travels in the response body
			Base: ErrorResponse("400", "invalid job_id"),
		}, nil
	}
	userID, ok := GetUserIDFromCtx(ctx)
	if !ok || userID == "" {
		return &financev1.GetProductCostSheetDownloadURLResponse{
			Base: ErrorResponse("401", "not authenticated"),
		}, nil
	}

	res, err := h.sheetURLH.Handle(ctx, costsheet.GetExportURLCommand{JobID: jobID, UserID: userID})
	if err != nil {
		return &financev1.GetProductCostSheetDownloadURLResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.GetProductCostSheetDownloadURLResponse{
		Base: successResponse("download URL generated"),
		Data: &financev1.ProductCostSheetDownloadInfo{
			Url:       res.URL,
			FileName:  res.FileName,
			ExpiresAt: res.ExpiresAt.Format(time.RFC3339),
		},
	}, nil
}

// ListCostSheetExportBatchChildren enumerates a batch-tracking parent job's
// child export jobs, each with its download URL once ready.
func (h *CostCalcHandler) ListCostSheetExportBatchChildren(
	ctx context.Context, req *financev1.ListCostSheetExportBatchChildrenRequest,
) (*financev1.ListCostSheetExportBatchChildrenResponse, error) {
	if h.sheetBatchH == nil {
		return &financev1.ListCostSheetExportBatchChildrenResponse{
			Base: ErrorResponse("503", "storage unavailable"),
		}, nil
	}
	parentJobID, err := uuid.Parse(req.GetParentJobId())
	if err != nil {
		return &financev1.ListCostSheetExportBatchChildrenResponse{ //nolint:nilerr // error travels in the response body
			Base: ErrorResponse("400", "invalid parent_job_id"),
		}, nil
	}

	res, err := h.sheetBatchH.Handle(ctx, costsheet.ListBatchChildrenQuery{ParentJobID: parentJobID})
	if err != nil {
		return &financev1.ListCostSheetExportBatchChildrenResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.ListCostSheetExportBatchChildrenResponse{
		Base:     successResponse("OK"),
		Children: costSheetExportBatchChildrenFromResult(res.Children),
	}, nil
}

// costSheetExportBatchChildrenFromResult maps the application layer's child
// results to the wire message.
func costSheetExportBatchChildrenFromResult(children []costsheet.BatchChildResult) []*financev1.CostSheetExportBatchChildInfo {
	out := make([]*financev1.CostSheetExportBatchChildInfo, 0, len(children))
	for _, c := range children {
		out = append(out, &financev1.CostSheetExportBatchChildInfo{
			JobId:       c.JobID.String(),
			JobCode:     c.JobCode,
			Status:      string(c.Status),
			DownloadUrl: c.DownloadURL,
			FileName:    c.FileName,
		})
	}
	return out
}

// GetBatchChildDownloadUrl freshly presigns one child job's artifact
// download URL, called at click-time instead of at list-time, so the link
// never expires between listing the batch and the user clicking download.
func (h *CostCalcHandler) GetBatchChildDownloadUrl( //nolint:revive // name must match the generated CostCalcServiceServer interface
	ctx context.Context, req *financev1.GetBatchChildDownloadUrlRequest,
) (*financev1.GetBatchChildDownloadUrlResponse, error) {
	if h.sheetChildURLH == nil {
		return &financev1.GetBatchChildDownloadUrlResponse{
			Base: ErrorResponse("503", "storage unavailable"),
		}, nil
	}
	parentJobID, err := uuid.Parse(req.GetParentJobId())
	if err != nil {
		return &financev1.GetBatchChildDownloadUrlResponse{ //nolint:nilerr // error travels in the response body
			Base: ErrorResponse("400", "invalid parent_job_id"),
		}, nil
	}
	childJobID, err := uuid.Parse(req.GetChildJobId())
	if err != nil {
		return &financev1.GetBatchChildDownloadUrlResponse{ //nolint:nilerr // error travels in the response body
			Base: ErrorResponse("400", "invalid child_job_id"),
		}, nil
	}

	res, err := h.sheetChildURLH.Handle(ctx, costsheet.GetBatchChildDownloadURLQuery{
		ParentJobID: parentJobID,
		ChildJobID:  childJobID,
	})
	if err != nil {
		return &financev1.GetBatchChildDownloadUrlResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.GetBatchChildDownloadUrlResponse{
		Base:        successResponse("download URL generated"),
		DownloadUrl: res.URL,
		FileName:    res.FileName,
	}, nil
}

// DownloadExportBatchZip bundles every completed child artifact of a batch
// export job into a single zip archive, returned as one unary response so
// the browser can trigger a native "download all" instead of downloading
// up to 200 child files one at a time.
//
// DownloadExportBatchZipResponse has no BaseResponse envelope (unlike the
// other RPCs in this file — see the proto comment: the response only carries
// zip_data/file_name), so errors are returned as real gRPC status errors
// instead of being embedded in a Base field.
func (h *CostCalcHandler) DownloadExportBatchZip(
	ctx context.Context, req *financev1.DownloadExportBatchZipRequest,
) (*financev1.DownloadExportBatchZipResponse, error) {
	if h.sheetZipH == nil {
		return nil, status.Error(codes.Unavailable, "storage unavailable")
	}
	parentJobID, err := uuid.Parse(req.GetParentJobId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid parent_job_id")
	}

	res, err := h.sheetZipH.Handle(ctx, costsheet.DownloadBatchZipQuery{ParentJobID: parentJobID})
	if err != nil {
		return nil, status.Error(costCalcErrToGRPCCode(err), err.Error())
	}
	return &financev1.DownloadExportBatchZipResponse{
		ZipData:  res.ZipData,
		FileName: res.FileName,
	}, nil
}

// GetProductCostSheetExportJobStatus polls a standalone or batch-parent
// export job's live status/progress while it is still in flight.
func (h *CostCalcHandler) GetProductCostSheetExportJobStatus(
	ctx context.Context, req *financev1.GetProductCostSheetExportJobStatusRequest,
) (*financev1.GetProductCostSheetExportJobStatusResponse, error) {
	if h.sheetStatusH == nil {
		return &financev1.GetProductCostSheetExportJobStatusResponse{
			Base: ErrorResponse("503", "export queue unavailable"),
		}, nil
	}
	jobID, err := uuid.Parse(req.GetJobId())
	if err != nil {
		return &financev1.GetProductCostSheetExportJobStatusResponse{ //nolint:nilerr // error travels in the response body
			Base: ErrorResponse("400", "invalid job_id"),
		}, nil
	}

	res, err := h.sheetStatusH.Handle(ctx, costsheet.GetJobStatusQuery{JobID: jobID})
	if err != nil {
		return &financev1.GetProductCostSheetExportJobStatusResponse{Base: costCalcErrToBase(err)}, nil
	}
	info := productCostSheetExportJobInfoFromExecution(res.Execution)
	return &financev1.GetProductCostSheetExportJobStatusResponse{
		Base:              successResponse("OK"),
		JobId:             info.GetJobId(),
		JobCode:           info.GetJobCode(),
		Status:            info.GetStatus(),
		IsBatch:           info.GetIsBatch(),
		TotalChildren:     info.GetTotalChildren(),
		CompletedChildren: info.GetCompletedChildren(),
		FailedChildren:    info.GetFailedChildren(),
	}, nil
}

// ListExportJobs returns a paginated, newest-first history of recent product
// cost sheet export jobs (both standalone jobs and batch parents; batch
// children never appear on their own), optionally filtered by period.
func (h *CostCalcHandler) ListExportJobs(
	ctx context.Context, req *financev1.ListExportJobsRequest,
) (*financev1.ListExportJobsResponse, error) {
	if h.sheetListH == nil {
		return &financev1.ListExportJobsResponse{
			Base: ErrorResponse("503", "export queue unavailable"),
		}, nil
	}

	res, err := h.sheetListH.Handle(ctx, costsheet.ListExportJobsQuery{
		Period:   req.GetPeriod(),
		Page:     int(req.GetPagination().GetPage()),
		PageSize: int(req.GetPagination().GetPageSize()),
	})
	if err != nil {
		return &financev1.ListExportJobsResponse{Base: costCalcErrToBase(err)}, nil
	}

	jobs := make([]*financev1.ExportJobSummary, 0, len(res.Items))
	for _, exec := range res.Items {
		jobs = append(jobs, exportJobSummaryFromExecution(exec))
	}

	return &financev1.ListExportJobsResponse{
		Base:       successResponse("OK"),
		Jobs:       jobs,
		Pagination: calcPaginationResponse(res.Page, res.PageSize, int(res.Total)),
	}, nil
}

// exportJobSummaryFromExecution maps a job.Execution to the wire summary used
// by the recent-exports history listing.
func exportJobSummaryFromExecution(exec *job.Execution) *financev1.ExportJobSummary {
	return &financev1.ExportJobSummary{
		JobId:             exec.ID().String(),
		JobCode:           exec.Code().String(),
		Period:            exec.Period(),
		Status:            exec.Status().String(),
		TotalChildren:     safeIntToInt32(exec.TotalChildren()),
		CompletedChildren: safeIntToInt32(exec.CompletedChildren()),
		FailedChildren:    safeIntToInt32(exec.FailedChildren()),
		QueuedAt:          timestamppb.New(exec.QueuedAt()),
		IsBatch:           exec.IsParent(),
		Layout:            exportLayoutToProto(costsheet.LayoutFromParams(exec.Params())),
	}
}

// ListCostHistory returns versioned cost history for a product.
func (h *CostCalcHandler) ListCostHistory(ctx context.Context, req *financev1.ListCostHistoryRequest) (*financev1.ListCostHistoryResponse, error) {
	res, err := h.listHistoryH.Handle(ctx, costcalc.ListCostHistoryQuery{
		ProductSysID: req.GetProductSysId(),
		CalcType:     protoToCalcType(req.GetCalculationType()),
		Page:         int(req.GetPagination().GetPage()),
		PageSize:     int(req.GetPagination().GetPageSize()),
	})
	if err != nil {
		return &financev1.ListCostHistoryResponse{Base: costCalcErrToBase(err)}, nil
	}
	items := make([]*financev1.CostHistoryEntry, 0, len(res.Items))
	for _, r := range res.Items {
		items = append(items, historyEntryToProto(r))
	}
	return &financev1.ListCostHistoryResponse{
		Base:       successResponse("OK"),
		Items:      items,
		Pagination: calcPaginationResponse(res.Page, res.PageSize, res.Total),
	}, nil
}

// ListCostResults lists active cost results across products for a period.
func (h *CostCalcHandler) ListCostResults(ctx context.Context, req *financev1.ListCostResultsRequest) (*financev1.ListCostResultsResponse, error) {
	res, err := h.listResultsH.Handle(ctx, costcalc.ListCostResultsQuery{
		Period:         req.GetPeriod(),
		CalcType:       protoToCalcType(req.GetCalculationType()),
		Status:         protoToResultStatusString(req.GetStatus()),
		Search:         req.GetSearch(),
		ProductTypeIDs: req.GetProductTypeIds(),
		SortBy:         req.GetSortBy(),
		SortOrder:      req.GetSortOrder(),
		Page:           int(req.GetPagination().GetPage()),
		PageSize:       int(req.GetPagination().GetPageSize()),
		ShadeCodes:     req.GetShadeCodes(),
		RMGroupCodes:   req.GetRmGroupCodes(),
	})
	if err != nil {
		return &financev1.ListCostResultsResponse{Base: costCalcErrToBase(err)}, nil
	}
	items := make([]*financev1.CostResult, 0, len(res.Items))
	for _, s := range res.Items {
		items = append(items, summaryToProto(s))
	}
	return &financev1.ListCostResultsResponse{
		Base:           successResponse("OK"),
		Items:          items,
		Pagination:     calcPaginationResponse(res.Page, res.PageSize, res.Total),
		ResolvedPeriod: res.ResolvedPeriod,
	}, nil
}

// ListCostResultPeriods returns distinct periods with cost results.
func (h *CostCalcHandler) ListCostResultPeriods(ctx context.Context, _ *financev1.ListCostResultPeriodsRequest) (*financev1.ListCostResultPeriodsResponse, error) {
	periods, err := h.periodsH.Handle(ctx)
	if err != nil {
		return &financev1.ListCostResultPeriodsResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.ListCostResultPeriodsResponse{
		Base:    successResponse("cost result periods retrieved successfully"),
		Periods: periods,
	}, nil
}

// VerifyCostResult transitions a CALCULATED result to VERIFIED.
func (h *CostCalcHandler) VerifyCostResult(ctx context.Context, req *financev1.VerifyCostResultRequest) (*financev1.VerifyCostResultResponse, error) {
	actor, _ := GetUserIDFromCtx(ctx)
	if err := h.verifyH.Handle(ctx, costcalc.VerifyCostCommand{
		CostID: req.GetCostId(),
		Actor:  actor,
	}); err != nil {
		return &financev1.VerifyCostResultResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.VerifyCostResultResponse{
		Base: successResponse("cost result verified"),
	}, nil
}

// ApproveCostResult transitions a VERIFIED result to APPROVED.
func (h *CostCalcHandler) ApproveCostResult(ctx context.Context, req *financev1.ApproveCostResultRequest) (*financev1.ApproveCostResultResponse, error) {
	actor, _ := GetUserIDFromCtx(ctx)
	if err := h.approveH.Handle(ctx, costcalc.ApproveCostCommand{
		CostID: req.GetCostId(),
		Actor:  actor,
	}); err != nil {
		return &financev1.ApproveCostResultResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.ApproveCostResultResponse{
		Base: successResponse("cost result approved"),
	}, nil
}

// BulkVerifyCostResults verifies many CALCULATED results, one transaction per row.
func (h *CostCalcHandler) BulkVerifyCostResults(ctx context.Context, req *financev1.BulkVerifyCostResultsRequest) (*financev1.BulkVerifyCostResultsResponse, error) {
	res, base := h.runBulk(ctx, h.bulkVerifyH, req.GetSelection(), "verified")
	if res == nil {
		return &financev1.BulkVerifyCostResultsResponse{Base: base}, nil
	}
	return &financev1.BulkVerifyCostResultsResponse{
		Base: base, OkCount: res.ok, FailedCount: res.failed, Failures: res.failures,
	}, nil
}

// BulkApproveCostResults approves many VERIFIED results, one transaction per row.
func (h *CostCalcHandler) BulkApproveCostResults(ctx context.Context, req *financev1.BulkApproveCostResultsRequest) (*financev1.BulkApproveCostResultsResponse, error) {
	res, base := h.runBulk(ctx, h.bulkApproveH, req.GetSelection(), "approved")
	if res == nil {
		return &financev1.BulkApproveCostResultsResponse{Base: base}, nil
	}
	return &financev1.BulkApproveCostResultsResponse{
		Base: base, OkCount: res.ok, FailedCount: res.failed, Failures: res.failures,
	}, nil
}

type bulkProtoResult struct {
	ok, failed int32
	failures   []*financev1.CostResultBulkFailure
}

// runBulk maps the selection, runs the bulk handler and converts the outcome.
// A nil result means the whole request was refused (base carries the error).
func (h *CostCalcHandler) runBulk(ctx context.Context, bh *costcalc.BulkTransitionHandler, sel *financev1.CostResultBulkSelection, verb string) (*bulkProtoResult, *commonv1.BaseResponse) {
	actor, _ := GetUserIDFromCtx(ctx)
	out, err := bh.Handle(ctx, costcalc.BulkSelection{
		CostIDs:        sel.GetCostIds(),
		Period:         sel.GetPeriod(),
		CalcType:       protoToCalcType(sel.GetCalculationType()),
		Search:         sel.GetSearch(),
		ProductTypeIDs: sel.GetProductTypeIds(),
		ShadeCodes:     sel.GetShadeCodes(),
		RMGroupCodes:   sel.GetRmGroupCodes(),
	}, actor)
	if err != nil {
		if errors.Is(err, costcalc.ErrBulkSelectionTooLarge) || errors.Is(err, costcalc.ErrBulkPeriodRequired) {
			return nil, ErrorResponse("400", err.Error())
		}
		return nil, costCalcErrToBase(err)
	}
	res := &bulkProtoResult{
		ok:       safeIntToInt32(out.OK),
		failed:   safeIntToInt32(out.Failed),
		failures: make([]*financev1.CostResultBulkFailure, 0, len(out.Failures)),
	}
	for _, f := range out.Failures {
		res.failures = append(res.failures, &financev1.CostResultBulkFailure{
			CostId: f.CostID, ProductCode: f.ProductCode, Reason: bulkFailureReason(f.Err),
		})
	}
	msg := strconv.Itoa(out.OK) + " cost results " + verb + ", " + strconv.Itoa(out.Failed) + " failed"
	if out.SkippedMB > 0 {
		msg += ", " + strconv.Itoa(out.SkippedMB) + " MB rows skipped (approved by MB Push to Head)"
	}
	return res, successResponse(msg)
}

// bulkFailureReason turns a per-row error into a client-safe reason; unknown
// (infrastructure) errors are not echoed.
func bulkFailureReason(err error) string {
	switch {
	case errors.Is(err, costcalcdom.ErrPeriodLocked):
		return "period is locked"
	case errors.Is(err, costcalcdom.ErrCostInvalidStatus):
		return "status does not allow this transition (already done or superseded)"
	case errors.Is(err, costcalc.ErrMBCostNotManuallyTransitionable):
		return costcalc.ErrMBCostNotManuallyTransitionable.Error()
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "not processed: request timed out, retry the remaining rows"
	default:
		return "internal error"
	}
}

// ProcessChunkInternal computes one chunk of products synchronously.
// Called by finance-cost-worker after consuming a chunk message from RMQ.
// This is a passthrough to Service.ProcessChunk — the chunk row lifecycle and
// per-product persistence are handled inside the application layer.
func (h *CostCalcHandler) ProcessChunkInternal(ctx context.Context, req *financev1.ProcessChunkInternalRequest) (*financev1.ProcessChunkInternalResponse, error) {
	out, err := h.svc.ProcessChunk(ctx, costcalc.ProcessChunkInput{
		JobID:    req.GetJobId(),
		ChunkID:  req.GetChunkId(),
		Period:   req.GetPeriod(),
		CalcType: protoToCalcType(req.GetCalculationType()),
		Products: req.GetProductIds(),
		Actor:    req.GetActor(),
	})
	if err != nil {
		return &financev1.ProcessChunkInternalResponse{Base: costCalcErrToBase(err)}, nil
	}
	return &financev1.ProcessChunkInternalResponse{
		Base:         successResponse("chunk processed"),
		SuccessCount: safeIntToInt32(out.Success),
		FailedCount:  safeIntToInt32(out.Failed),
		BlockedCount: safeIntToInt32(out.Blocked),
	}, nil
}

// =============================================================================
// enum mappers
// =============================================================================

func protoToCalcType(p financev1.CalculationType) costcalcdom.CalculationType {
	switch p {
	case financev1.CalculationType_CALCULATION_TYPE_ACTUAL:
		return costcalcdom.CalcTypeActual
	case financev1.CalculationType_CALCULATION_TYPE_FORECAST:
		return costcalcdom.CalcTypeForecast
	case financev1.CalculationType_CALCULATION_TYPE_SELLING:
		return costcalcdom.CalcTypeSelling
	case financev1.CalculationType_CALCULATION_TYPE_UNSPECIFIED:
		return ""
	}
	return ""
}

func calcTypeToProto(t costcalcdom.CalculationType) financev1.CalculationType {
	switch t {
	case costcalcdom.CalcTypeActual:
		return financev1.CalculationType_CALCULATION_TYPE_ACTUAL
	case costcalcdom.CalcTypeForecast:
		return financev1.CalculationType_CALCULATION_TYPE_FORECAST
	case costcalcdom.CalcTypeSelling:
		return financev1.CalculationType_CALCULATION_TYPE_SELLING
	}
	return financev1.CalculationType_CALCULATION_TYPE_UNSPECIFIED
}

func protoToScope(p financev1.CalcJobScope) costcalcdom.JobScope {
	switch p {
	case financev1.CalcJobScope_CALC_JOB_SCOPE_ALL:
		return costcalcdom.ScopeAll
	case financev1.CalcJobScope_CALC_JOB_SCOPE_FILTERED:
		return costcalcdom.ScopeFiltered
	case financev1.CalcJobScope_CALC_JOB_SCOPE_SINGLE_PRODUCT:
		return costcalcdom.ScopeSingleProduct
	case financev1.CalcJobScope_CALC_JOB_SCOPE_SINGLE_ROUTE:
		return costcalcdom.ScopeSingleRoute
	case financev1.CalcJobScope_CALC_JOB_SCOPE_UNSPECIFIED:
		return ""
	}
	return ""
}

func scopeToProto(s costcalcdom.JobScope) financev1.CalcJobScope {
	switch s {
	case costcalcdom.ScopeAll:
		return financev1.CalcJobScope_CALC_JOB_SCOPE_ALL
	case costcalcdom.ScopeFiltered:
		return financev1.CalcJobScope_CALC_JOB_SCOPE_FILTERED
	case costcalcdom.ScopeSingleProduct:
		return financev1.CalcJobScope_CALC_JOB_SCOPE_SINGLE_PRODUCT
	case costcalcdom.ScopeSingleRoute:
		return financev1.CalcJobScope_CALC_JOB_SCOPE_SINGLE_ROUTE
	default: // e.g. ScopeMBBatch has no proto enum value yet
		return financev1.CalcJobScope_CALC_JOB_SCOPE_UNSPECIFIED
	}
}

func protoToCalcJobStatus(p financev1.CalcJobStatus) costcalcdom.JobStatus {
	switch p {
	case financev1.CalcJobStatus_CALC_JOB_STATUS_QUEUED:
		return costcalcdom.JobStatusQueued
	case financev1.CalcJobStatus_CALC_JOB_STATUS_PLANNING:
		return costcalcdom.JobStatusPlanning
	case financev1.CalcJobStatus_CALC_JOB_STATUS_PROCESSING:
		return costcalcdom.JobStatusProcessing
	case financev1.CalcJobStatus_CALC_JOB_STATUS_SUCCESS:
		return costcalcdom.JobStatusSuccess
	case financev1.CalcJobStatus_CALC_JOB_STATUS_PARTIAL_FAILED:
		return costcalcdom.JobStatusPartialFailed
	case financev1.CalcJobStatus_CALC_JOB_STATUS_FAILED:
		return costcalcdom.JobStatusFailed
	case financev1.CalcJobStatus_CALC_JOB_STATUS_CANCELLED:
		return costcalcdom.JobStatusCancelled
	case financev1.CalcJobStatus_CALC_JOB_STATUS_UNSPECIFIED:
		return ""
	}
	return ""
}

func calcJobStatusToProto(s costcalcdom.JobStatus) financev1.CalcJobStatus {
	switch s {
	case costcalcdom.JobStatusQueued:
		return financev1.CalcJobStatus_CALC_JOB_STATUS_QUEUED
	case costcalcdom.JobStatusPlanning:
		return financev1.CalcJobStatus_CALC_JOB_STATUS_PLANNING
	case costcalcdom.JobStatusProcessing:
		return financev1.CalcJobStatus_CALC_JOB_STATUS_PROCESSING
	case costcalcdom.JobStatusSuccess:
		return financev1.CalcJobStatus_CALC_JOB_STATUS_SUCCESS
	case costcalcdom.JobStatusPartialFailed:
		return financev1.CalcJobStatus_CALC_JOB_STATUS_PARTIAL_FAILED
	case costcalcdom.JobStatusFailed:
		return financev1.CalcJobStatus_CALC_JOB_STATUS_FAILED
	case costcalcdom.JobStatusCancelled:
		return financev1.CalcJobStatus_CALC_JOB_STATUS_CANCELLED
	}
	return financev1.CalcJobStatus_CALC_JOB_STATUS_UNSPECIFIED
}

func protoToChunkStatus(p financev1.ChunkStatus) costcalcdom.ChunkStatus {
	switch p {
	case financev1.ChunkStatus_CHUNK_STATUS_QUEUED:
		return costcalcdom.ChunkStatusQueued
	case financev1.ChunkStatus_CHUNK_STATUS_DISPATCHED:
		return costcalcdom.ChunkStatusDispatched
	case financev1.ChunkStatus_CHUNK_STATUS_PROCESSING:
		return costcalcdom.ChunkStatusProcessing
	case financev1.ChunkStatus_CHUNK_STATUS_SUCCESS:
		return costcalcdom.ChunkStatusSuccess
	case financev1.ChunkStatus_CHUNK_STATUS_PARTIAL_FAILED:
		return costcalcdom.ChunkStatusPartialFailed
	case financev1.ChunkStatus_CHUNK_STATUS_FAILED:
		return costcalcdom.ChunkStatusFailed
	case financev1.ChunkStatus_CHUNK_STATUS_UNSPECIFIED:
		return ""
	}
	return ""
}

func chunkStatusToProto(s costcalcdom.ChunkStatus) financev1.ChunkStatus {
	switch s {
	case costcalcdom.ChunkStatusQueued:
		return financev1.ChunkStatus_CHUNK_STATUS_QUEUED
	case costcalcdom.ChunkStatusDispatched:
		return financev1.ChunkStatus_CHUNK_STATUS_DISPATCHED
	case costcalcdom.ChunkStatusProcessing:
		return financev1.ChunkStatus_CHUNK_STATUS_PROCESSING
	case costcalcdom.ChunkStatusSuccess:
		return financev1.ChunkStatus_CHUNK_STATUS_SUCCESS
	case costcalcdom.ChunkStatusPartialFailed:
		return financev1.ChunkStatus_CHUNK_STATUS_PARTIAL_FAILED
	case costcalcdom.ChunkStatusFailed:
		return financev1.ChunkStatus_CHUNK_STATUS_FAILED
	}
	return financev1.ChunkStatus_CHUNK_STATUS_UNSPECIFIED
}

func protoToJobProductStatus(p financev1.JobProductStatus) costcalcdom.JobProductStatus {
	switch p {
	case financev1.JobProductStatus_JOB_PRODUCT_STATUS_PENDING:
		return costcalcdom.JobProductStatusPending
	case financev1.JobProductStatus_JOB_PRODUCT_STATUS_READY:
		return costcalcdom.JobProductStatusReady
	case financev1.JobProductStatus_JOB_PRODUCT_STATUS_CALCULATING:
		return costcalcdom.JobProductStatusCalculating
	case financev1.JobProductStatus_JOB_PRODUCT_STATUS_SUCCESS:
		return costcalcdom.JobProductStatusSuccess
	case financev1.JobProductStatus_JOB_PRODUCT_STATUS_FAILED:
		return costcalcdom.JobProductStatusFailed
	case financev1.JobProductStatus_JOB_PRODUCT_STATUS_BLOCKED:
		return costcalcdom.JobProductStatusBlocked
	case financev1.JobProductStatus_JOB_PRODUCT_STATUS_SKIPPED:
		return costcalcdom.JobProductStatusSkipped
	case financev1.JobProductStatus_JOB_PRODUCT_STATUS_UNSPECIFIED:
		return ""
	}
	return ""
}

func jobProductStatusToProto(s costcalcdom.JobProductStatus) financev1.JobProductStatus {
	switch s {
	case costcalcdom.JobProductStatusPending:
		return financev1.JobProductStatus_JOB_PRODUCT_STATUS_PENDING
	case costcalcdom.JobProductStatusReady:
		return financev1.JobProductStatus_JOB_PRODUCT_STATUS_READY
	case costcalcdom.JobProductStatusCalculating:
		return financev1.JobProductStatus_JOB_PRODUCT_STATUS_CALCULATING
	case costcalcdom.JobProductStatusSuccess:
		return financev1.JobProductStatus_JOB_PRODUCT_STATUS_SUCCESS
	case costcalcdom.JobProductStatusFailed:
		return financev1.JobProductStatus_JOB_PRODUCT_STATUS_FAILED
	case costcalcdom.JobProductStatusBlocked:
		return financev1.JobProductStatus_JOB_PRODUCT_STATUS_BLOCKED
	case costcalcdom.JobProductStatusSkipped:
		return financev1.JobProductStatus_JOB_PRODUCT_STATUS_SKIPPED
	}
	return financev1.JobProductStatus_JOB_PRODUCT_STATUS_UNSPECIFIED
}

func resultStatusToProto(s costcalcdom.ResultStatus) financev1.CostResultStatus {
	switch s {
	case costcalcdom.ResultStatusCalculated:
		return financev1.CostResultStatus_COST_RESULT_STATUS_CALCULATED
	case costcalcdom.ResultStatusVerified:
		return financev1.CostResultStatus_COST_RESULT_STATUS_VERIFIED
	case costcalcdom.ResultStatusApproved:
		return financev1.CostResultStatus_COST_RESULT_STATUS_APPROVED
	case costcalcdom.ResultStatusSuperseded:
		return financev1.CostResultStatus_COST_RESULT_STATUS_SUPERSEDED
	}
	return financev1.CostResultStatus_COST_RESULT_STATUS_UNSPECIFIED
}

// =============================================================================
// aggregate -> proto mappers
// =============================================================================

func jobToProto(j *costcalcdom.Job) *financev1.CalJob {
	if j == nil {
		return nil
	}
	return &financev1.CalJob{
		JobId:             j.ID(),
		JobCode:           j.Code(),
		Period:            j.Period(),
		CalculationType:   calcTypeToProto(j.CalcType()),
		Scope:             scopeToProto(j.Scope()),
		ProductFilterJson: string(j.ProductFilter()),
		Status:            calcJobStatusToProto(j.Status()),
		Priority:          safeIntToInt32(j.Priority()),
		TotalProducts:     safeIntToInt32(j.TotalProducts()),
		TotalChunks:       safeIntToInt32(j.TotalChunks()),
		TotalWaves:        safeIntToInt32(j.TotalWaves()),
		ProcessedChunks:   safeIntToInt32(j.ProcessedChunks()),
		SuccessCount:      safeIntToInt32(j.SuccessCount()),
		FailedCount:       safeIntToInt32(j.FailedCount()),
		BlockedCount:      safeIntToInt32(j.BlockedCount()),
		ErrorSummaryJson:  string(j.ErrorSummary()),
		TriggeredBy:       j.TriggeredBy(),
		QueuedAt:          timeToProto(j.QueuedAt()),
		StartedAt:         timePtrToProto(j.StartedAt()),
		CompletedAt:       timePtrToProto(j.CompletedAt()),
		DurationMs:        j.DurationMs(),
		CreatedBy:         j.CreatedBy(),
	}
}

func chunkToProto(c *costcalcdom.Chunk) *financev1.CalJobChunk {
	if c == nil {
		return nil
	}
	return &financev1.CalJobChunk{
		ChunkId:      c.ID(),
		JobId:        c.JobID(),
		ChunkNumber:  safeIntToInt32(c.ChunkNumber()),
		WaveNo:       safeIntToInt32(c.WaveNo()),
		ProductIds:   c.ProductIDs(),
		ProductCount: safeIntToInt32(c.ProductCount()),
		Status:       chunkStatusToProto(c.Status()),
		WorkerId:     c.WorkerID(),
		QueuedAt:     timeToProto(c.QueuedAt()),
		DispatchedAt: timePtrToProto(c.DispatchedAt()),
		StartedAt:    timePtrToProto(c.StartedAt()),
		CompletedAt:  timePtrToProto(c.CompletedAt()),
		DurationMs:   safeIntToInt32(c.DurationMs()),
		SuccessCount: safeIntToInt32(c.SuccessCount()),
		FailedCount:  safeIntToInt32(c.FailedCount()),
		ErrorMessage: c.ErrorMessage(),
		RetryCount:   safeIntToInt32(c.RetryCount()),
		MaxRetries:   safeIntToInt32(c.MaxRetries()),
	}
}

func jobProductToProto(p *costcalcdom.JobProduct) *financev1.CalJobProduct {
	if p == nil {
		return nil
	}
	return &financev1.CalJobProduct{
		JobProductId:       p.ID(),
		JobId:              p.JobID(),
		ChunkId:            p.ChunkID(),
		ProductSysId:       p.ProductSysID(),
		RouteHeadId:        p.RouteHeadID(),
		WaveNo:             safeIntToInt32(p.WaveNo()),
		Status:             jobProductStatusToProto(p.Status()),
		BlockReason:        p.BlockReason(),
		StartedAt:          timePtrToProto(p.StartedAt()),
		CompletedAt:        timePtrToProto(p.CompletedAt()),
		DurationMs:         safeIntToInt32(p.DurationMs()),
		CostId:             p.CostID(),
		ErrorMessage:       p.ErrorMessage(),
		CalculationLogJson: string(p.CalculationLog()),
	}
}

func resultToProto(r *costcalcdom.Result) *financev1.CostResult {
	if r == nil {
		return nil
	}
	return &financev1.CostResult{
		CostId:          r.ID(),
		ProductSysId:    r.ProductSysID(),
		Period:          r.Period(),
		CalculationType: calcTypeToProto(r.CalcType()),
		RouteHeadId:     r.RouteHeadID(),
		Version:         safeIntToInt32(r.Version()),
		CostPerUnit:     formatNumeric(r.CostPerUnit()),
		TotalRmCost:     formatNumeric(r.TotalRMCost()),
		TotalConversion: formatNumeric(r.TotalConv()),
		TotalCost:       formatNumeric(r.TotalCost()),
		UomId:           safeIntToInt32(r.UomID()),
		CurrencyCode:    r.Currency(),
		Status:          resultStatusToProto(r.Status()),
		JobId:           r.JobID(),
		CalculatedAt:    timeToProto(r.CalculatedAt()),
		CalculatedBy:    r.CalculatedBy(),
		VerifiedAt:      timePtrToProto(r.VerifiedAt()),
		VerifiedBy:      r.VerifiedBy(),
		ApprovedAt:      erpRuleTimePtr(r.ApprovedAt()),
		ApprovedBy:      r.ApprovedBy(),
	}
}

// summaryToProto maps a flat ResultSummary (with resolved product code/name)
// to the CostResult proto for the cross-product list view.
func summaryToProto(s *costcalcdom.ResultSummary) *financev1.CostResult {
	if s == nil {
		return nil
	}
	return &financev1.CostResult{
		CostId:          s.CostID,
		ProductSysId:    s.ProductSysID,
		ProductCode:     s.ProductCode,
		ProductName:     s.ProductName,
		Period:          s.Period,
		CalculationType: calcTypeToProto(s.CalcType),
		RouteHeadId:     s.RouteHeadID,
		Version:         safeIntToInt32(s.Version),
		CostPerUnit:     formatNumeric(s.CostPerUnit),
		TotalRmCost:     formatNumeric(s.TotalRMCost),
		TotalConversion: formatNumeric(s.TotalConv),
		TotalCost:       formatNumeric(s.TotalCost),
		UomId:           safeIntToInt32(s.UOMID),
		CurrencyCode:    s.CurrencyCode,
		Status:          resultStatusToProto(costcalcdom.ResultStatus(s.Status)),
		JobId:           s.JobID,
		CalculatedAt:    timeToProto(s.CalculatedAt),
		CalculatedBy:    s.CalculatedBy,
		ProductTypeId:   s.ProductTypeID,
		ProductTypeCode: s.ProductTypeCode,
		ItemCode:        s.ItemCode,
		ItemName:        s.ItemName,
		ShadeCode:       s.ShadeCode,
		ShadeName:       s.ShadeName,
		PrimaryRmCode:   s.PrimaryRMCode,
		PrimaryRmName:   s.PrimaryRMName,
		RmCount:         s.RMCount,
		RmDetails:       rmDetailsToProto(s.RMDetails),
	}
}

// protoToResultStatusString maps the filter enum to the DB status string
// ("" when UNSPECIFIED — the repo then returns active rows only).
func protoToResultStatusString(p financev1.CostResultStatus) string {
	switch p {
	case financev1.CostResultStatus_COST_RESULT_STATUS_CALCULATED:
		return paramCategoryCalculated
	case financev1.CostResultStatus_COST_RESULT_STATUS_VERIFIED:
		return "VERIFIED"
	case financev1.CostResultStatus_COST_RESULT_STATUS_APPROVED:
		return "APPROVED"
	case financev1.CostResultStatus_COST_RESULT_STATUS_SUPERSEDED:
		return "SUPERSEDED"
	default:
		return ""
	}
}

func breakdownToProto(view *costcalc.CostBreakdownView) *financev1.CostBreakdown {
	if view == nil {
		return nil
	}
	// Compute total cost for ratio calculation.
	totalCost := float64(0)
	for _, lc := range view.CostByLevel {
		if lc.Level == 1 { // use FG level as total (it represents full cost)
			totalCost = lc.RMCost + lc.Conversion
			break
		}
	}

	byLevel := make([]*financev1.LevelBreakdown, 0, len(view.CostByLevel))
	for _, lc := range view.CostByLevel {
		contribution := lc.RMCost + lc.Conversion
		ratio := ""
		if totalCost > 0 {
			ratio = formatNumeric(contribution / totalCost)
		}
		lb := &financev1.LevelBreakdown{
			Level:            lc.Level,
			ProductSysId:     lc.ProductSysID,
			CostContribution: formatNumeric(contribution),
			Ratio:            ratio,
		}
		if info, ok := view.LevelProducts[lc.ProductSysID]; ok {
			lb.ProductCode = info.ProductCode
			lb.ProductName = info.ProductName
		}
		byLevel = append(byLevel, lb)
	}
	// view.Display.RMDetails (not the raw view.RMCostDetail) is used here so
	// RefLabel and RouteLevel are populated — see resolveResultDisplay for why
	// the raw JSONB blob alone cannot supply a display name (GROUP/ITEM/PRODUCT
	// refs all need a resolved join, exactly as ListCostResults does in SQL).
	rmDetails := rmDetailsToProto(view.Display.RMDetails)
	formulaTrace := make([]*financev1.FormulaEval, 0, len(view.FormulaTrace))
	for _, ft := range view.FormulaTrace {
		inputs := make(map[string]string, len(ft.Inputs))
		for k, v := range ft.Inputs {
			inputs[k] = formatNumeric(v)
		}
		formulaTrace = append(formulaTrace, &financev1.FormulaEval{
			FormulaCode:     ft.FormulaCode,
			Expression:      ft.Expression,
			Inputs:          inputs,
			OutputParamCode: ft.ResultParamCode,
			OutputValue:     formatNumeric(ft.Output),
		})
	}
	paramSnapshot := make(map[string]string, len(view.ParamSnapshot))
	for k, v := range view.ParamSnapshot {
		paramSnapshot[k] = formatNumeric(v)
	}
	summary := resultToProto(view.Result)
	applyResultDisplay(summary, view.Display)
	return &financev1.CostBreakdown{
		Summary:       summary,
		ByLevel:       byLevel,
		RmDetails:     rmDetails,
		FormulaTrace:  formulaTrace,
		ParamSnapshot: paramSnapshot,
	}
}

// applyResultDisplay overlays the Go-side-resolved display fields (item/shade
// identity, primary RM, full RM breakdown) onto an already-built CostResult
// proto. Used by the single-result paths (GetCostResult, GetCostBreakdown's
// Summary), which have no SQL join to source these from — unlike
// summaryToProto, which reads them straight off ResultSummary.
func applyResultDisplay(pb *financev1.CostResult, d costcalc.ResultDisplay) {
	if pb == nil {
		return
	}
	pb.ItemCode = d.ItemCode
	pb.ItemName = d.ItemName
	pb.ShadeCode = d.ShadeCode
	pb.ShadeName = d.ShadeName
	pb.PrimaryRmCode = d.PrimaryRMCode
	pb.PrimaryRmName = d.PrimaryRMName
	pb.RmCount = d.RMCount
	pb.RmDetails = rmDetailsToProto(d.RMDetails)
}

// rmDetailsToProto maps a resolved RM breakdown to the repeated CostRMDetail
// proto shape shared by CostResult.rm_details and CostBreakdown.rm_details.
func rmDetailsToProto(details []costcalcdom.RMDetailSummary) []*financev1.CostRMDetail {
	out := make([]*financev1.CostRMDetail, 0, len(details))
	for _, d := range details {
		out = append(out, &financev1.CostRMDetail{
			RmType:       d.RMType,
			RefCode:      d.RefCode,
			RefLabel:     d.RefName,
			ShadeCode:    d.ShadeCode,
			UnitCost:     formatNumeric(d.UnitCost),
			Ratio:        formatNumeric(d.Ratio),
			Contribution: formatNumeric(d.Contribution),
			RouteLevel:   d.RouteLevel,
			Denier:       d.Denier,
			RatioSource:  d.RatioSource,
			DenierSource: d.DenierSource,
		})
	}
	return out
}

func historyEntryToProto(r *costcalcdom.Result) *financev1.CostHistoryEntry {
	if r == nil {
		return nil
	}
	return &financev1.CostHistoryEntry{
		CostId:          r.ID(),
		Period:          r.Period(),
		CalculationType: calcTypeToProto(r.CalcType()),
		Version:         safeIntToInt32(r.Version()),
		CostPerUnit:     formatNumeric(r.CostPerUnit()),
		Status:          resultStatusToProto(r.Status()),
		JobId:           r.JobID(),
		CalculatedAt:    timeToProto(r.CalculatedAt()),
		CalculatedBy:    r.CalculatedBy(),
	}
}

// =============================================================================
// small helpers
// =============================================================================

func formatNumeric(v float64) string {
	return strconv.FormatFloat(v, 'f', 6, 64)
}

func timeToProto(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func timePtrToProto(t *time.Time) *timestamppb.Timestamp {
	if t == nil || t.IsZero() {
		return nil
	}
	return timestamppb.New(*t)
}

func calcPaginationResponse(page, pageSize, total int) *commonv1.PaginationResponse {
	if pageSize <= 0 {
		pageSize = 1
	}
	totalPages := safeIntToInt32((total + pageSize - 1) / pageSize)
	return &commonv1.PaginationResponse{
		CurrentPage: safeIntToInt32(page),
		PageSize:    safeIntToInt32(pageSize),
		TotalItems:  int64(total),
		TotalPages:  totalPages,
	}
}

// =============================================================================
// error mapping
// =============================================================================

// costCalcErrToGRPCCode maps domain + application errors to a gRPC status
// code, for the few RPCs (like DownloadExportBatchZip) whose response
// message has no BaseResponse envelope to carry the error in-band.
func costCalcErrToGRPCCode(err error) codes.Code {
	switch {
	case errors.Is(err, costcalcdom.ErrJobNotFound), errors.Is(err, costcalcdom.ErrCostNotFound), errors.Is(err, job.ErrNotFound):
		return codes.NotFound
	case errors.Is(err, job.ErrNotBatchParent), errors.Is(err, job.ErrNotBatchChild):
		return codes.FailedPrecondition
	default:
		return codes.Internal
	}
}

// costCalcErrToBase maps domain + application errors to a BaseResponse envelope.
func costCalcErrToBase(err error) *commonv1.BaseResponse {
	if base := mappedCostCalcErrToBase(err); base != nil {
		return base
	}
	if s, ok := status.FromError(err); ok && s != nil && s.Code() != codes.Unknown {
		return ErrorResponse(grpcCodeToStatusCode(s.Code()), s.Message())
	}
	// Validation errors from errors_validation.go are plain errors.New(...);
	// surface their text as 400 for client-visible feedback.
	if isCalcValidationErr(err) {
		return ErrorResponse("400", err.Error())
	}
	return ErrorResponse("500", err.Error())
}

// mappedCostCalcErrToBase matches the well-known sentinel domain/application
// errors, returning nil when err doesn't match any of them so the caller can
// fall through to gRPC-status / validation-string handling.
func mappedCostCalcErrToBase(err error) *commonv1.BaseResponse {
	switch {
	case errors.Is(err, costcalcdom.ErrJobNotFound):
		return ErrorResponse("404", "calc job not found")
	case errors.Is(err, costcalcdom.ErrCostNotFound):
		return ErrorResponse("404", "cost result not found")
	case errors.Is(err, job.ErrNotFound):
		return ErrorResponse("404", "job not found")
	case errors.Is(err, job.ErrNotBatchParent):
		return ErrorResponse("409", err.Error())
	case errors.Is(err, job.ErrNotBatchChild):
		return ErrorResponse("404", err.Error())
	case errors.Is(err, job.ErrDuplicateActiveJob):
		return ConflictResponse("An export is already in progress for this period. Please wait for it to complete.")
	case errors.Is(err, costcalcdom.ErrJobInvalidStatus):
		return ErrorResponse("409", err.Error())
	case errors.Is(err, costcalcdom.ErrCostInvalidStatus):
		return ErrorResponse("409", err.Error())
	case errors.Is(err, costcalcdom.ErrJobAlreadyRunning),
		errors.Is(err, costcalcdom.ErrCostAlreadyInFlight):
		return ErrorResponse("409", err.Error())
	case errors.Is(err, costcalc.ErrScopeNotYetSupported):
		return ErrorResponse("501", err.Error())
	case errors.Is(err, costcalc.ErrProductRequired),
		errors.Is(err, costcalc.ErrMBNotCalcJobEligible),
		errors.Is(err, costcalc.ErrMBCostNotManuallyTransitionable),
		errors.Is(err, costcalcdom.ErrInvalidPeriod):
		return ErrorResponse("400", err.Error())
	// Configuration gap, not a server fault: Finance has not entered a
	// mst_spin_fixed_cost row at or before the requested period.
	case errors.Is(err, costcalcdom.ErrMissingSpinFixedCost):
		return ErrorResponse("400", err.Error())
	default:
		return nil
	}
}

// isCalcValidationErr matches the well-known validation strings from
// costcalc/errors_validation.go. Plain errors.New values can't be matched
// with errors.Is, so we string-match by the messages defined there.
func isCalcValidationErr(err error) bool {
	if err == nil {
		return false
	}
	return slices.Contains([]string{
		"job_id must be > 0",
		"product_sys_id must be > 0",
		"cost_id must be > 0",
		"period must be YYYYMM",
		"actor required",
	}, err.Error())
}
