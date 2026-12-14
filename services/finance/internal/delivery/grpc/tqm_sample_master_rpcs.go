package grpc

import (
	"context"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
)

// --- lookups ---

// ListTqmSampleLookups lists lookup values.
func (h *TqmSampleMasterHandler) ListTqmSampleLookups(ctx context.Context, req *financev1.ListTqmSampleLookupsRequest) (*financev1.ListTqmSampleLookupsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListTqmSampleLookupsResponse{Base: b}, nil
	}
	f := tqmListFilter(req.GetPage(), req.GetPageSize(), req.GetSearch(), req.GetActiveFilter(), req.GetSortBy(), req.GetSortOrder())
	f.Category = req.GetCategory()
	r, err := h.lookups.List(ctx, f)
	if err != nil {
		return &financev1.ListTqmSampleLookupsResponse{Base: tqmErrToBase(err)}, nil
	}
	data := make([]*financev1.TqmSampleLookup, len(r.Items))
	for i, l := range r.Items {
		data[i] = tqmLookupProto(l)
	}
	return &financev1.ListTqmSampleLookupsResponse{Base: successResponse("Lookups retrieved successfully"), Data: data,
		Pagination: tqmPagination(req.GetPage(), req.GetPageSize(), r.Total)}, nil
}

// GetTqmSampleLookup returns one lookup.
func (h *TqmSampleMasterHandler) GetTqmSampleLookup(ctx context.Context, req *financev1.GetTqmSampleLookupRequest) (*financev1.GetTqmSampleLookupResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.GetTqmSampleLookupResponse{Base: b}, nil
	}
	l, err := h.lookups.Get(ctx, req.GetLookupId())
	if err != nil {
		return &financev1.GetTqmSampleLookupResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.GetTqmSampleLookupResponse{Base: successResponse("Lookup retrieved successfully"), Data: tqmLookupProto(l)}, nil
}

// CreateTqmSampleLookup creates a lookup.
func (h *TqmSampleMasterHandler) CreateTqmSampleLookup(ctx context.Context, req *financev1.CreateTqmSampleLookupRequest) (*financev1.CreateTqmSampleLookupResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CreateTqmSampleLookupResponse{Base: b}, nil
	}
	l, err := h.lookups.Create(ctx, req.GetCategory(), req.GetCode(), req.GetName(), req.GetSortOrder(), getUserFromContext(ctx))
	if err != nil {
		return &financev1.CreateTqmSampleLookupResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.CreateTqmSampleLookupResponse{Base: successResponse("Lookup created successfully"), Data: tqmLookupProto(l)}, nil
}

// UpdateTqmSampleLookup updates a lookup.
func (h *TqmSampleMasterHandler) UpdateTqmSampleLookup(ctx context.Context, req *financev1.UpdateTqmSampleLookupRequest) (*financev1.UpdateTqmSampleLookupResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.UpdateTqmSampleLookupResponse{Base: b}, nil
	}
	l, err := h.lookups.Update(ctx, req.GetLookupId(), req.Name, req.SortOrder, req.IsActive, getUserFromContext(ctx))
	if err != nil {
		return &financev1.UpdateTqmSampleLookupResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.UpdateTqmSampleLookupResponse{Base: successResponse("Lookup updated successfully"), Data: tqmLookupProto(l)}, nil
}

// DeactivateTqmSampleLookup deactivates a lookup.
func (h *TqmSampleMasterHandler) DeactivateTqmSampleLookup(ctx context.Context, req *financev1.DeactivateTqmSampleLookupRequest) (*financev1.DeactivateTqmSampleLookupResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.DeactivateTqmSampleLookupResponse{Base: b}, nil
	}
	off := false
	l, err := h.lookups.Update(ctx, req.GetLookupId(), nil, nil, &off, getUserFromContext(ctx))
	if err != nil {
		return &financev1.DeactivateTqmSampleLookupResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.DeactivateTqmSampleLookupResponse{Base: successResponse("Lookup deactivated successfully"), Data: tqmLookupProto(l)}, nil
}

// ExportTqmSampleLookups exports lookups to Excel.
func (h *TqmSampleMasterHandler) ExportTqmSampleLookups(ctx context.Context, req *financev1.ExportTqmSampleLookupsRequest) (*financev1.ExportTqmSampleLookupsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ExportTqmSampleLookupsResponse{Base: b}, nil
	}
	r, err := h.lookups.Export(ctx, tqm.ListFilter{Category: req.GetCategory(), IsActive: activeFilterToBoolPtr(req.GetActiveFilter())})
	if err != nil {
		return &financev1.ExportTqmSampleLookupsResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.ExportTqmSampleLookupsResponse{Base: successResponse("Lookups exported successfully"), FileContent: r.FileContent, FileName: r.FileName}, nil
}

// ImportTqmSampleLookups imports lookups from Excel.
func (h *TqmSampleMasterHandler) ImportTqmSampleLookups(ctx context.Context, req *financev1.ImportTqmSampleLookupsRequest) (*financev1.ImportTqmSampleLookupsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ImportTqmSampleLookupsResponse{Base: b}, nil
	}
	r, err := h.lookups.Import(ctx, tqmImportCmd(req.GetFileContent(), req.GetFileName(), req.GetDuplicateAction(), getUserFromContext(ctx)))
	if err != nil {
		return &financev1.ImportTqmSampleLookupsResponse{Base: BadRequestResponse(err.Error())}, nil
	}
	return &financev1.ImportTqmSampleLookupsResponse{Base: successResponse("Import completed"), SuccessCount: r.SuccessCount,
		SkippedCount: r.SkippedCount, UpdatedCount: r.UpdatedCount, FailedCount: r.FailedCount, Errors: tqmImportErrors(r.Errors)}, nil
}

// DownloadTqmSampleLookupTemplate returns the import template.
func (h *TqmSampleMasterHandler) DownloadTqmSampleLookupTemplate(_ context.Context, _ *financev1.DownloadTqmSampleLookupTemplateRequest) (*financev1.DownloadTqmSampleLookupTemplateResponse, error) {
	r, err := h.lookups.Template()
	if err != nil {
		return &financev1.DownloadTqmSampleLookupTemplateResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.DownloadTqmSampleLookupTemplateResponse{Base: successResponse("Template generated successfully"), FileContent: r.FileContent, FileName: r.FileName}, nil
}

// --- base colors ---

// ListTqmSampleBaseColors lists base colors.
func (h *TqmSampleMasterHandler) ListTqmSampleBaseColors(ctx context.Context, req *financev1.ListTqmSampleBaseColorsRequest) (*financev1.ListTqmSampleBaseColorsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListTqmSampleBaseColorsResponse{Base: b}, nil
	}
	r, err := h.bases.List(ctx, tqmListFilter(req.GetPage(), req.GetPageSize(), req.GetSearch(), req.GetActiveFilter(), req.GetSortBy(), req.GetSortOrder()))
	if err != nil {
		return &financev1.ListTqmSampleBaseColorsResponse{Base: tqmErrToBase(err)}, nil
	}
	data := make([]*financev1.TqmSampleBaseColor, len(r.Items))
	for i, b := range r.Items {
		data[i] = tqmBaseColorProto(b)
	}
	return &financev1.ListTqmSampleBaseColorsResponse{Base: successResponse("Base colors retrieved successfully"), Data: data,
		Pagination: tqmPagination(req.GetPage(), req.GetPageSize(), r.Total)}, nil
}

// GetTqmSampleBaseColor returns one base color.
func (h *TqmSampleMasterHandler) GetTqmSampleBaseColor(ctx context.Context, req *financev1.GetTqmSampleBaseColorRequest) (*financev1.GetTqmSampleBaseColorResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.GetTqmSampleBaseColorResponse{Base: b}, nil
	}
	b, err := h.bases.Get(ctx, req.GetBaseColorId())
	if err != nil {
		return &financev1.GetTqmSampleBaseColorResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.GetTqmSampleBaseColorResponse{Base: successResponse("Base color retrieved successfully"), Data: tqmBaseColorProto(b)}, nil
}

// CreateTqmSampleBaseColor creates a base color.
func (h *TqmSampleMasterHandler) CreateTqmSampleBaseColor(ctx context.Context, req *financev1.CreateTqmSampleBaseColorRequest) (*financev1.CreateTqmSampleBaseColorResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CreateTqmSampleBaseColorResponse{Base: b}, nil
	}
	b, err := h.bases.Create(ctx, req.GetCode(), req.GetName(), getUserFromContext(ctx))
	if err != nil {
		return &financev1.CreateTqmSampleBaseColorResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.CreateTqmSampleBaseColorResponse{Base: successResponse("Base color created successfully"), Data: tqmBaseColorProto(b)}, nil
}

// UpdateTqmSampleBaseColor updates a base color.
func (h *TqmSampleMasterHandler) UpdateTqmSampleBaseColor(ctx context.Context, req *financev1.UpdateTqmSampleBaseColorRequest) (*financev1.UpdateTqmSampleBaseColorResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.UpdateTqmSampleBaseColorResponse{Base: b}, nil
	}
	b, err := h.bases.Update(ctx, req.GetBaseColorId(), req.Name, req.IsActive, getUserFromContext(ctx))
	if err != nil {
		return &financev1.UpdateTqmSampleBaseColorResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.UpdateTqmSampleBaseColorResponse{Base: successResponse("Base color updated successfully"), Data: tqmBaseColorProto(b)}, nil
}

// DeactivateTqmSampleBaseColor deactivates a base color.
func (h *TqmSampleMasterHandler) DeactivateTqmSampleBaseColor(ctx context.Context, req *financev1.DeactivateTqmSampleBaseColorRequest) (*financev1.DeactivateTqmSampleBaseColorResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.DeactivateTqmSampleBaseColorResponse{Base: b}, nil
	}
	off := false
	b, err := h.bases.Update(ctx, req.GetBaseColorId(), nil, &off, getUserFromContext(ctx))
	if err != nil {
		return &financev1.DeactivateTqmSampleBaseColorResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.DeactivateTqmSampleBaseColorResponse{Base: successResponse("Base color deactivated successfully"), Data: tqmBaseColorProto(b)}, nil
}

// ExportTqmSampleBaseColors exports base colors to Excel.
func (h *TqmSampleMasterHandler) ExportTqmSampleBaseColors(ctx context.Context, req *financev1.ExportTqmSampleBaseColorsRequest) (*financev1.ExportTqmSampleBaseColorsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ExportTqmSampleBaseColorsResponse{Base: b}, nil
	}
	r, err := h.bases.Export(ctx, tqm.ListFilter{IsActive: activeFilterToBoolPtr(req.GetActiveFilter())})
	if err != nil {
		return &financev1.ExportTqmSampleBaseColorsResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.ExportTqmSampleBaseColorsResponse{Base: successResponse("Base colors exported successfully"), FileContent: r.FileContent, FileName: r.FileName}, nil
}

// ImportTqmSampleBaseColors imports base colors from Excel.
func (h *TqmSampleMasterHandler) ImportTqmSampleBaseColors(ctx context.Context, req *financev1.ImportTqmSampleBaseColorsRequest) (*financev1.ImportTqmSampleBaseColorsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ImportTqmSampleBaseColorsResponse{Base: b}, nil
	}
	r, err := h.bases.Import(ctx, tqmImportCmd(req.GetFileContent(), req.GetFileName(), req.GetDuplicateAction(), getUserFromContext(ctx)))
	if err != nil {
		return &financev1.ImportTqmSampleBaseColorsResponse{Base: BadRequestResponse(err.Error())}, nil
	}
	return &financev1.ImportTqmSampleBaseColorsResponse{Base: successResponse("Import completed"), SuccessCount: r.SuccessCount,
		SkippedCount: r.SkippedCount, UpdatedCount: r.UpdatedCount, FailedCount: r.FailedCount, Errors: tqmImportErrors(r.Errors)}, nil
}

// DownloadTqmSampleBaseColorTemplate returns the import template.
func (h *TqmSampleMasterHandler) DownloadTqmSampleBaseColorTemplate(_ context.Context, _ *financev1.DownloadTqmSampleBaseColorTemplateRequest) (*financev1.DownloadTqmSampleBaseColorTemplateResponse, error) {
	r, err := h.bases.Template()
	if err != nil {
		return &financev1.DownloadTqmSampleBaseColorTemplateResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.DownloadTqmSampleBaseColorTemplateResponse{Base: successResponse("Template generated successfully"), FileContent: r.FileContent, FileName: r.FileName}, nil
}

// --- colors ---

// ListTqmSampleColors lists colors.
func (h *TqmSampleMasterHandler) ListTqmSampleColors(ctx context.Context, req *financev1.ListTqmSampleColorsRequest) (*financev1.ListTqmSampleColorsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListTqmSampleColorsResponse{Base: b}, nil
	}
	f := tqmListFilter(req.GetPage(), req.GetPageSize(), req.GetSearch(), req.GetActiveFilter(), req.GetSortBy(), req.GetSortOrder())
	f.BaseColor = req.GetBaseColorId()
	r, err := h.colors.List(ctx, f)
	if err != nil {
		return &financev1.ListTqmSampleColorsResponse{Base: tqmErrToBase(err)}, nil
	}
	data := make([]*financev1.TqmSampleColor, len(r.Items))
	for i, c := range r.Items {
		data[i] = tqmColorProto(c)
	}
	return &financev1.ListTqmSampleColorsResponse{Base: successResponse("Colors retrieved successfully"), Data: data,
		Pagination: tqmPagination(req.GetPage(), req.GetPageSize(), r.Total)}, nil
}

// GetTqmSampleColor returns one color.
func (h *TqmSampleMasterHandler) GetTqmSampleColor(ctx context.Context, req *financev1.GetTqmSampleColorRequest) (*financev1.GetTqmSampleColorResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.GetTqmSampleColorResponse{Base: b}, nil
	}
	c, err := h.colors.Get(ctx, req.GetColorId())
	if err != nil {
		return &financev1.GetTqmSampleColorResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.GetTqmSampleColorResponse{Base: successResponse("Color retrieved successfully"), Data: tqmColorProto(c)}, nil
}

// CreateTqmSampleColor creates a color with a generated code.
func (h *TqmSampleMasterHandler) CreateTqmSampleColor(ctx context.Context, req *financev1.CreateTqmSampleColorRequest) (*financev1.CreateTqmSampleColorResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CreateTqmSampleColorResponse{Base: b}, nil
	}
	c, err := h.colors.Create(ctx, req.GetBaseColorId(), req.GetName(), getUserFromContext(ctx))
	if err != nil {
		return &financev1.CreateTqmSampleColorResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.CreateTqmSampleColorResponse{Base: successResponse("Color created successfully"), Data: tqmColorProto(c)}, nil
}

// UpdateTqmSampleColor updates a color.
func (h *TqmSampleMasterHandler) UpdateTqmSampleColor(ctx context.Context, req *financev1.UpdateTqmSampleColorRequest) (*financev1.UpdateTqmSampleColorResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.UpdateTqmSampleColorResponse{Base: b}, nil
	}
	c, err := h.colors.Update(ctx, req.GetColorId(), req.Name, req.IsActive, getUserFromContext(ctx))
	if err != nil {
		return &financev1.UpdateTqmSampleColorResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.UpdateTqmSampleColorResponse{Base: successResponse("Color updated successfully"), Data: tqmColorProto(c)}, nil
}

// DeactivateTqmSampleColor deactivates a color.
func (h *TqmSampleMasterHandler) DeactivateTqmSampleColor(ctx context.Context, req *financev1.DeactivateTqmSampleColorRequest) (*financev1.DeactivateTqmSampleColorResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.DeactivateTqmSampleColorResponse{Base: b}, nil
	}
	off := false
	c, err := h.colors.Update(ctx, req.GetColorId(), nil, &off, getUserFromContext(ctx))
	if err != nil {
		return &financev1.DeactivateTqmSampleColorResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.DeactivateTqmSampleColorResponse{Base: successResponse("Color deactivated successfully"), Data: tqmColorProto(c)}, nil
}

// ExportTqmSampleColors exports colors to Excel.
func (h *TqmSampleMasterHandler) ExportTqmSampleColors(ctx context.Context, req *financev1.ExportTqmSampleColorsRequest) (*financev1.ExportTqmSampleColorsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ExportTqmSampleColorsResponse{Base: b}, nil
	}
	r, err := h.colors.Export(ctx, tqm.ListFilter{BaseColor: req.GetBaseColorId(), IsActive: activeFilterToBoolPtr(req.GetActiveFilter())})
	if err != nil {
		return &financev1.ExportTqmSampleColorsResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.ExportTqmSampleColorsResponse{Base: successResponse("Colors exported successfully"), FileContent: r.FileContent, FileName: r.FileName}, nil
}

// ImportTqmSampleColors imports colors from Excel (all-or-nothing per file).
func (h *TqmSampleMasterHandler) ImportTqmSampleColors(ctx context.Context, req *financev1.ImportTqmSampleColorsRequest) (*financev1.ImportTqmSampleColorsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ImportTqmSampleColorsResponse{Base: b}, nil
	}
	r, err := h.colors.Import(ctx, tqmImportCmd(req.GetFileContent(), req.GetFileName(), req.GetDuplicateAction(), getUserFromContext(ctx)))
	if err != nil {
		return &financev1.ImportTqmSampleColorsResponse{Base: BadRequestResponse(err.Error())}, nil
	}
	return &financev1.ImportTqmSampleColorsResponse{Base: successResponse("Import completed"), SuccessCount: r.SuccessCount,
		SkippedCount: r.SkippedCount, UpdatedCount: r.UpdatedCount, FailedCount: r.FailedCount, Errors: tqmImportErrors(r.Errors)}, nil
}

// DownloadTqmSampleColorTemplate returns the import template.
func (h *TqmSampleMasterHandler) DownloadTqmSampleColorTemplate(_ context.Context, _ *financev1.DownloadTqmSampleColorTemplateRequest) (*financev1.DownloadTqmSampleColorTemplateResponse, error) {
	r, err := h.colors.Template()
	if err != nil {
		return &financev1.DownloadTqmSampleColorTemplateResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.DownloadTqmSampleColorTemplateResponse{Base: successResponse("Template generated successfully"), FileContent: r.FileContent, FileName: r.FileName}, nil
}

// --- suppliers ---

// ListTqmSampleSuppliers lists suppliers.
func (h *TqmSampleMasterHandler) ListTqmSampleSuppliers(ctx context.Context, req *financev1.ListTqmSampleSuppliersRequest) (*financev1.ListTqmSampleSuppliersResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListTqmSampleSuppliersResponse{Base: b}, nil
	}
	r, err := h.suppliers.List(ctx, tqmListFilter(req.GetPage(), req.GetPageSize(), req.GetSearch(), req.GetActiveFilter(), req.GetSortBy(), req.GetSortOrder()))
	if err != nil {
		return &financev1.ListTqmSampleSuppliersResponse{Base: tqmErrToBase(err)}, nil
	}
	data := make([]*financev1.TqmSampleSupplier, len(r.Items))
	for i, s := range r.Items {
		data[i] = tqmSupplierProto(s)
	}
	return &financev1.ListTqmSampleSuppliersResponse{Base: successResponse("Suppliers retrieved successfully"), Data: data,
		Pagination: tqmPagination(req.GetPage(), req.GetPageSize(), r.Total)}, nil
}

// GetTqmSampleSupplier returns one supplier.
func (h *TqmSampleMasterHandler) GetTqmSampleSupplier(ctx context.Context, req *financev1.GetTqmSampleSupplierRequest) (*financev1.GetTqmSampleSupplierResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.GetTqmSampleSupplierResponse{Base: b}, nil
	}
	s, err := h.suppliers.Get(ctx, req.GetSupplierId())
	if err != nil {
		return &financev1.GetTqmSampleSupplierResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.GetTqmSampleSupplierResponse{Base: successResponse("Supplier retrieved successfully"), Data: tqmSupplierProto(s)}, nil
}

// CreateTqmSampleSupplier creates a supplier.
func (h *TqmSampleMasterHandler) CreateTqmSampleSupplier(ctx context.Context, req *financev1.CreateTqmSampleSupplierRequest) (*financev1.CreateTqmSampleSupplierResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CreateTqmSampleSupplierResponse{Base: b}, nil
	}
	s, err := h.suppliers.Create(ctx, req.GetCode(), req.GetName(), req.GetIsInternal(), getUserFromContext(ctx))
	if err != nil {
		return &financev1.CreateTqmSampleSupplierResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.CreateTqmSampleSupplierResponse{Base: successResponse("Supplier created successfully"), Data: tqmSupplierProto(s)}, nil
}

// UpdateTqmSampleSupplier updates a supplier.
func (h *TqmSampleMasterHandler) UpdateTqmSampleSupplier(ctx context.Context, req *financev1.UpdateTqmSampleSupplierRequest) (*financev1.UpdateTqmSampleSupplierResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.UpdateTqmSampleSupplierResponse{Base: b}, nil
	}
	s, err := h.suppliers.Update(ctx, req.GetSupplierId(), req.Name, req.IsInternal, req.IsActive, getUserFromContext(ctx))
	if err != nil {
		return &financev1.UpdateTqmSampleSupplierResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.UpdateTqmSampleSupplierResponse{Base: successResponse("Supplier updated successfully"), Data: tqmSupplierProto(s)}, nil
}

// DeactivateTqmSampleSupplier deactivates a supplier.
func (h *TqmSampleMasterHandler) DeactivateTqmSampleSupplier(ctx context.Context, req *financev1.DeactivateTqmSampleSupplierRequest) (*financev1.DeactivateTqmSampleSupplierResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.DeactivateTqmSampleSupplierResponse{Base: b}, nil
	}
	off := false
	s, err := h.suppliers.Update(ctx, req.GetSupplierId(), nil, nil, &off, getUserFromContext(ctx))
	if err != nil {
		return &financev1.DeactivateTqmSampleSupplierResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.DeactivateTqmSampleSupplierResponse{Base: successResponse("Supplier deactivated successfully"), Data: tqmSupplierProto(s)}, nil
}

// ExportTqmSampleSuppliers exports suppliers to Excel.
func (h *TqmSampleMasterHandler) ExportTqmSampleSuppliers(ctx context.Context, req *financev1.ExportTqmSampleSuppliersRequest) (*financev1.ExportTqmSampleSuppliersResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ExportTqmSampleSuppliersResponse{Base: b}, nil
	}
	r, err := h.suppliers.Export(ctx, tqm.ListFilter{IsActive: activeFilterToBoolPtr(req.GetActiveFilter())})
	if err != nil {
		return &financev1.ExportTqmSampleSuppliersResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.ExportTqmSampleSuppliersResponse{Base: successResponse("Suppliers exported successfully"), FileContent: r.FileContent, FileName: r.FileName}, nil
}

// ImportTqmSampleSuppliers imports suppliers from Excel.
func (h *TqmSampleMasterHandler) ImportTqmSampleSuppliers(ctx context.Context, req *financev1.ImportTqmSampleSuppliersRequest) (*financev1.ImportTqmSampleSuppliersResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ImportTqmSampleSuppliersResponse{Base: b}, nil
	}
	r, err := h.suppliers.Import(ctx, tqmImportCmd(req.GetFileContent(), req.GetFileName(), req.GetDuplicateAction(), getUserFromContext(ctx)))
	if err != nil {
		return &financev1.ImportTqmSampleSuppliersResponse{Base: BadRequestResponse(err.Error())}, nil
	}
	return &financev1.ImportTqmSampleSuppliersResponse{Base: successResponse("Import completed"), SuccessCount: r.SuccessCount,
		SkippedCount: r.SkippedCount, UpdatedCount: r.UpdatedCount, FailedCount: r.FailedCount, Errors: tqmImportErrors(r.Errors)}, nil
}

// DownloadTqmSampleSupplierTemplate returns the import template.
func (h *TqmSampleMasterHandler) DownloadTqmSampleSupplierTemplate(_ context.Context, _ *financev1.DownloadTqmSampleSupplierTemplateRequest) (*financev1.DownloadTqmSampleSupplierTemplateResponse, error) {
	r, err := h.suppliers.Template()
	if err != nil {
		return &financev1.DownloadTqmSampleSupplierTemplateResponse{Base: tqmErrToBase(err)}, nil
	}
	return &financev1.DownloadTqmSampleSupplierTemplateResponse{Base: successResponse("Template generated successfully"), FileContent: r.FileContent, FileName: r.FileName}, nil
}
