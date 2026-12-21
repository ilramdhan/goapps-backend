// Package main is the entry point for the finance service.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/robfig/cron/v3"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	"github.com/mutugading/goapps-backend/pkg/costcalc/metrics"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/auditadapter"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/bi/bietl"
	chartdataapp "github.com/mutugading/goapps-backend/services/finance/internal/application/bi/chartdata"
	dashboardapp "github.com/mutugading/goapps-backend/services/finance/internal/application/bi/dashboard"
	datasourceapp "github.com/mutugading/goapps-backend/services/finance/internal/application/bi/datasource"
	groupapp "github.com/mutugading/goapps-backend/services/finance/internal/application/bi/group"
	jobapp "github.com/mutugading/goapps-backend/services/finance/internal/application/bi/job"
	uploadapp "github.com/mutugading/goapps-backend/services/finance/internal/application/bi/upload"
	auditapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costauditlog"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/costcalc"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/costcalc/evaluator"
	fillapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costfillassignment"
	costnotifapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costnotification"
	cappapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costproductapplicableparam"
	cpmapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costproductmaster"
	cppapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costproductparameter"
	cprapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costproductrequest"
	costrouteapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costroute"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/costsheet"
	appcustomer "github.com/mutugading/goapps-backend/services/finance/internal/application/customer"
	appkypdocument "github.com/mutugading/goapps-backend/services/finance/internal/application/kypdocument"
	appkypmaster "github.com/mutugading/goapps-backend/services/finance/internal/application/kypmaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/lookupregistry"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/lookupsync"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/lookupsyncjob"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbbatch"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbheadbulk"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbpush"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbsourceautofill"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/oraclesync"
	periodlockapp "github.com/mutugading/goapps-backend/services/finance/internal/application/periodlock"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/productparambulk"
	apprmcost "github.com/mutugading/goapps-backend/services/finance/internal/application/rmcost"
	appshade "github.com/mutugading/goapps-backend/services/finance/internal/application/shade"
	appsuperbacostsp "github.com/mutugading/goapps-backend/services/finance/internal/application/superbacostsp"
	apptqmreq "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsample"
	apptqmmaster "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsamplemaster"
	grpcdelivery "github.com/mutugading/goapps-backend/services/finance/internal/delivery/grpc"
	httpdelivery "github.com/mutugading/goapps-backend/services/finance/internal/delivery/httpdelivery"
	notifDomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/costnotification"
	cpmdomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
	domaincustomer "github.com/mutugading/goapps-backend/services/finance/internal/domain/customer"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbsource"
	domainshade "github.com/mutugading/goapps-backend/services/finance/internal/domain/shade"

	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/config"
	fillnotifierinfra "github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/fillnotifier"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/iamclient"
	iamnotifier "github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/iamnotifier"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/mbrelock"
	erpmetrics "github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/metrics"
	oracleinfra "github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/oracle"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/rabbitmq"
	redisinfra "github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/redis"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/storage"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/tracing"
)

func main() {
	if err := run(); err != nil {
		log.Fatal().Err(err).Msg("Service failed")
	}
}

// run contains the main application logic, separated for cleaner error handling.
func run() error { //nolint:gocognit,gocyclo // linear service wiring / DI setup
	setupLogger()

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log.Info().
		Str("service", cfg.App.Name).
		Str("version", cfg.App.Version).
		Str("environment", cfg.App.Env).
		Msg("Starting finance service")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Setup tracing (optional)
	cleanupTracing := setupTracing(ctx, cfg)
	defer cleanupTracing()

	// Setup database
	db, err := setupDatabase(cfg)
	if err != nil {
		return err
	}
	defer closeDatabase(db)

	// Background DB-pool gauge scraper for cost-calc observability.
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				stats := db.Stats()
				metrics.DBPoolInUse.WithLabelValues("finance").Set(float64(stats.InUse))
				metrics.DBPoolMaxOpen.WithLabelValues("finance").Set(float64(stats.MaxOpenConnections))
			}
		}
	}()

	// Setup Redis (optional - graceful degradation)
	redisClient, uomCache := setupRedis(cfg)
	if redisClient != nil {
		defer closeRedis(redisClient)
	}

	// Setup shared auth Redis for token blacklist (optional - graceful degradation)
	tokenBlacklist := setupAuthRedis(cfg)
	if tokenBlacklist != nil {
		defer closeAuthRedis(tokenBlacklist)
	}

	// Setup RabbitMQ (optional - graceful degradation for publisher)
	rmqAdapter, costJobPub, closeRabbitMQ := setupRabbitMQ(ctx, cfg)
	defer closeRabbitMQ()

	// Wrap into explicit interface values so that when RabbitMQ is unavailable
	// the handlers receive a true nil interface (not a typed-nil pointer).
	var oracleSyncPublisher oraclesync.JobPublisher
	var rmCostPublisher apprmcost.JobPublisher
	var rmCostExportPublisher apprmcost.ExportJobPublisher
	var costSheetExportPublisher costsheet.ExportJobPublisher
	var costCalcJobTriggerPub costcalc.JobTriggerPublisher
	var bulkTransitionPublisher mbheadbulk.BulkTransitionJobPublisher
	var productParamBulkPublisher productparambulk.BulkEditJobPublisher
	var lookupSyncPublisher lookupsyncjob.JobPublisher
	if rmqAdapter != nil {
		oracleSyncPublisher = rmqAdapter
		rmCostPublisher = rmqAdapter
		rmCostExportPublisher = rmqAdapter
		costSheetExportPublisher = rmqAdapter
		bulkTransitionPublisher = rmqAdapter
		productParamBulkPublisher = rmqAdapter
		lookupSyncPublisher = rmqAdapter
	}
	if costJobPub != nil {
		costCalcJobTriggerPub = costJobPub
	}

	// Setup repositories
	uomRepo := postgres.NewUOMRepository(db)
	rmCategoryRepo := postgres.NewRMCategoryRepository(db)
	parameterRepo := postgres.NewParameterRepository(db)
	formulaRepo := postgres.NewFormulaRepository(db)
	uomCategoryRepo := postgres.NewUOMCategoryRepository(db)
	jobRepo := postgres.NewJobRepository(db)
	syncDataRepo := postgres.NewSyncDataRepository(db)
	rmGroupRepo := postgres.NewRMGroupRepository(db)
	rmCostRepo := postgres.NewRMCostRepository(db)
	rmCostDetailRepo := postgres.NewRMCostDetailRepository(db)
	rmCostInputsRepo := postgres.NewRMCostInputsRepository(db)
	boxBobbinCostRepo := postgres.NewBoxBobbinCostRepository(db)
	mbCompositionRepo := postgres.NewMBCompositionRepository(db)
	mbHeadRepo := postgres.NewMBHeadRepository(db, mbCompositionRepo)
	mbParamRepo := postgres.NewMBParamRepository(db)
	mbSpinRepo := postgres.NewMBSpinRepository(db)
	mbLustureRepo := postgres.NewMBLustureRepository(db)
	mbCrossSectionRepo := postgres.NewMBCrossSectionRepository(db)
	mbCrossSectionFactorRepo := postgres.NewMBCrossSectionFactorRepository(db)
	mbDozingImpactRepo := postgres.NewMBDozingImpactRepository(db)
	mbPushLogRepo := postgres.NewMBPushLogRepository(db)
	mbWorkflowLogRepo := postgres.NewMBWorkflowLogRepository(db)
	cstMBCostRepo := postgres.NewCstMBCostRepository(db)
	machineRepo := postgres.NewMachineRepository(db)
	interminglingRepo := postgres.NewInterminglingRepository(db)
	spinFixedCostRepo := postgres.NewSpinFixedCostRepository(db)
	yarnTxWeightRepo := postgres.NewYarnTxWeightRepository(db)
	yarnTxWeightGroupRepo := postgres.NewYarnTxWeightGroupRepository(db)
	productGradeRepo := postgres.NewProductGradeRepository(db)
	lookupMasterRepo := postgres.NewLookupMasterRepository(db)
	// oil-cost-rm-group: OIL_NAME allowed/default oil RM groups per product type.
	oilGroupPolicy := postgres.NewOilGroupPolicyRepository(db)
	shadeRepo := postgres.NewShadeRepository(db)
	superbaCostSpRepo := postgres.NewSuperbaCostSpRepository(db)
	// NOTE: legacy productRepo / prdRequestRepo wired to dropped tables — removed.
	// Canonical Phase B (cost_product_master, cost_product_order) wiring added in S2.8-S2.10.

	// Setup oracle sync handlers
	triggerHandler := oraclesync.NewTriggerHandler(jobRepo, oracleSyncPublisher)
	getJobHandler := oraclesync.NewGetJobHandler(jobRepo)
	listJobsHandler := oraclesync.NewListJobsHandler(jobRepo)
	cancelJobHandler := oraclesync.NewCancelJobHandler(jobRepo)
	listDataHandler := oraclesync.NewListDataHandler(syncDataRepo)
	listPeriodsHandler := oraclesync.NewListPeriodsHandler(syncDataRepo)

	// BI repositories + cache
	biDashboardRepo := postgres.NewBiDashboardRepository(db)
	biGroupRepo := postgres.NewBiDashboardGroupRepository(db)
	biFactRepo := postgres.NewBiFactMetricRepository(db)
	biDataSourceRepo := postgres.NewBiDataSourceRepository(db)
	biJobRepo := postgres.NewBiJobRepository(db)
	biUploadRepo := postgres.NewBiUploadRepository(db)
	biAuditRepo := postgres.NewBiAuditRepository(db)
	biChartCache := redisinfra.NewChartCache(redisClient)

	// Setup gRPC handlers
	uomHandler, err := grpcdelivery.NewUOMHandler(uomRepo, uomCategoryRepo, uomCache)
	if err != nil {
		return err
	}

	rmCategoryHandler, err := grpcdelivery.NewRMCategoryHandler(rmCategoryRepo)
	if err != nil {
		return err
	}

	parameterHandler, err := grpcdelivery.NewParameterHandler(parameterRepo)
	if err != nil {
		return err
	}

	formulaHandler, err := grpcdelivery.NewFormulaHandler(formulaRepo)
	if err != nil {
		return err
	}

	uomCategoryHandler, err := grpcdelivery.NewUOMCategoryHandler(uomCategoryRepo)
	if err != nil {
		return err
	}

	boxBobbinCostHandler, err := grpcdelivery.NewBoxBobbinCostHandler(boxBobbinCostRepo)
	if err != nil {
		return err
	}

	mbRecipeFullExportRepo := postgres.NewMBRecipeFullExportRepository(db)
	mbHeadHandler, err := grpcdelivery.NewMBHeadHandlerWithRecipeFull(mbHeadRepo, mbParamRepo, machineRepo, mbCompositionRepo, mbRecipeFullExportRepo)
	if err != nil {
		return err
	}
	// The 29-column calc dump gets its OWN read-only repository. ⛔ It deliberately
	// does not reuse mbRecipeFullExportRepo: that repo owns the 37-column export's
	// query, which must stay byte-for-byte unchanged.
	mbHeadHandler = mbHeadHandler.WithCostCalcDetail(postgres.NewMBCostCalcDetailExportRepository(db))
	// Recipe create/update auto-creates a MANUAL shade master row for an unknown shade
	// code (best-effort, never fails the save).
	mbHeadHandler = mbHeadHandler.WithShadeMaster(shadeRepo)
	// FG (POY) link validation on head create/update (design 2.1).
	mbHeadHandler = mbHeadHandler.WithFgReader(postgres.NewFgProductReader(db))
	// Read-only supersede preview (mb-spin-fg-poy-link P3, design 2.3).
	mbHeadHandler = mbHeadHandler.WithSupersedeReader(mbHeadRepo, postgres.NewMBSupersedeRepository(db))

	// Full wiring: duplicate spin + child-recalc cascade. mbSpinRepo supplies both
	// the read side and the recalc write side; mbDozingImpactRepo is READ-ONLY and
	// only counts the products a change WOULD affect (D24 preview) — ⛔ no yarn
	// product is recalculated on this path.
	mbSpinHandler, err := grpcdelivery.NewMBSpinHandlerWithRecalc(mbSpinRepo, mbSpinRepo, mbDozingImpactRepo, mbCrossSectionFactorRepo)
	if err != nil {
		return err
	}
	// Un-supersede (restore a superseded spin); the lookup-sync trigger is added below when RabbitMQ is wired.
	mbUnsupersedeRepo := postgres.NewMBUnsupersedeRepository(db)
	mbSpinHandler = mbSpinHandler.WithUnsuperseder(mbUnsupersedeRepo, nil)
	mbSpinReplaceRepo := postgres.NewMBSpinReplaceRepository(db)
	mbSpinHandler = mbSpinHandler.WithReplacer(mbSpinReplaceRepo, nil)
	mbSpinHandler = mbSpinHandler.WithCrossSections(mbCrossSectionRepo)

	mbCompositionHandler, err := grpcdelivery.NewMBCompositionHandler(mbCompositionRepo)
	if err != nil {
		return err
	}

	mbParamHandler, err := grpcdelivery.NewMBParamHandler(mbParamRepo)
	if err != nil {
		return err
	}

	mbLustureHandler, err := grpcdelivery.NewMBLustureHandler(mbLustureRepo)
	if err != nil {
		return err
	}

	mbCrossSectionHandler, err := grpcdelivery.NewMBCrossSectionHandler(mbCrossSectionRepo)
	if err != nil {
		return err
	}

	mbCrossSectionFactorHandler, err := grpcdelivery.NewMBCrossSectionFactorHandler(mbCrossSectionFactorRepo)
	if err != nil {
		return err
	}

	// MB dozing: read-only LDR calculation + impact preview. Reuses the existing
	// cross-section factor and formula repositories — no second instance.
	mbDozingHandler, err := grpcdelivery.NewMBDozingHandler(mbCrossSectionFactorRepo, formulaRepo, mbSpinRepo, mbDozingImpactRepo)
	if err != nil {
		return err
	}

	mbWorkflowLogHandler, err := grpcdelivery.NewMBWorkflowLogHandler(mbWorkflowLogRepo)
	if err != nil {
		return err
	}

	machineHandler, err := grpcdelivery.NewMachineHandler(machineRepo)
	if err != nil {
		return err
	}

	interminglingHandler, err := grpcdelivery.NewInterminglingHandler(interminglingRepo)
	if err != nil {
		return err
	}

	spinFixedCostHandler, err := grpcdelivery.NewSpinFixedCostHandler(spinFixedCostRepo)
	if err != nil {
		return err
	}

	yarnTxWeightHandler, err := grpcdelivery.NewYarnTxWeightHandler(yarnTxWeightRepo)
	if err != nil {
		return err
	}

	yarnTxWeightGroupHandler, err := grpcdelivery.NewYarnTxWeightGroupHandler(yarnTxWeightGroupRepo)
	if err != nil {
		return err
	}

	productGradeHandler, err := grpcdelivery.NewProductGradeHandler(productGradeRepo)
	if err != nil {
		return err
	}

	lookupMasterHandler, err := grpcdelivery.NewLookupMasterHandler(lookupMasterRepo, oilGroupPolicy)
	if err != nil {
		return fmt.Errorf("new lookup master handler: %w", err)
	}

	yarnLookupFillHandler, err := grpcdelivery.NewYarnLookupFillHandler(
		machineRepo, interminglingRepo, productGradeRepo, mbHeadRepo, mbSpinRepo, boxBobbinCostRepo, parameterRepo,
	)
	if err != nil {
		return fmt.Errorf("new yarn lookup fill handler: %w", err)
	}
	yarnLookupFillHandler.WithSuperbaFallback(mbsource.NewSuperbaProvider(superbaCostSpRepo))

	// R30 — compare the live mst_lookup_master_column rows against the readers
	// compiled into the fill handler and log any divergence. Deliberately
	// non-fatal and self-timeboxed: the divergences it reports already exist in
	// production, and a registry query failure must never block startup.
	lookupregistry.NewStartupChecker(lookupMasterRepo, grpcdelivery.LookupReaderColumns()).Run(ctx)

	oracleSyncHandler, err := grpcdelivery.NewOracleSyncHandler(
		triggerHandler, getJobHandler, listJobsHandler,
		cancelJobHandler, listDataHandler, listPeriodsHandler,
	)
	if err != nil {
		return err
	}

	recalcChain := grpcdelivery.NewRecalcChain(
		jobRepo,
		rmCostPublisher,
		rmCostRepo.ListDistinctPeriods,
		syncDataRepo.GetDistinctPeriods,
	)
	rmGroupHandler, err := grpcdelivery.NewRMGroupHandler(rmGroupRepo, syncDataRepo, syncDataRepo, syncDataRepo, rmCostRepo, syncDataRepo, rmGroupRepo, recalcChain)
	if err != nil {
		return err
	}

	rmCostTrigger := apprmcost.NewTriggerHandler(jobRepo, rmCostPublisher)
	rmCostGet := apprmcost.NewGetHandler(rmCostRepo)
	rmCostList := apprmcost.NewListHandler(rmCostRepo)
	rmCostHistory := apprmcost.NewHistoryHandler(rmCostRepo)
	rmCostPeriods := apprmcost.NewPeriodsHandler(rmCostRepo)
	rmCostExport := apprmcost.NewExportHandler(rmCostRepo)
	rmCostRequestExport := apprmcost.NewRequestExportHandler(jobRepo, rmCostExportPublisher)

	// MinIO storage — shared between RM Cost export downloads and Phase A attachments.
	var rmCostExportURL *apprmcost.GetExportURLHandler
	var costSheetExportURL *costsheet.GetExportURLHandler
	var costSheetChildURL *costsheet.GetBatchChildDownloadURLHandler
	var costSheetZip *costsheet.DownloadBatchZipHandler
	var storageSvc storage.Service
	if client, sErr := storage.NewMinIOClient(storage.Config{
		Endpoint:           cfg.Storage.Endpoint,
		AccessKey:          cfg.Storage.AccessKey,
		SecretKey:          cfg.Storage.SecretKey,
		Bucket:             cfg.Storage.Bucket,
		UseSSL:             cfg.Storage.UseSSL,
		InsecureSkipVerify: cfg.Storage.InsecureSkipVerify,
		Region:             cfg.Storage.Region,
		PublicURL:          cfg.Storage.PublicURL,
	}); sErr != nil {
		log.Warn().Err(sErr).Msg("MinIO unavailable; export download URLs + attachments will return 503")
	} else {
		storageSvc = client
		rmCostExportURL = apprmcost.NewGetExportURLHandler(jobRepo, client, 5*time.Minute)
		costSheetExportURL = costsheet.NewGetExportURLHandler(jobRepo, client, 5*time.Minute)
		costSheetChildURL = costsheet.NewGetBatchChildDownloadURLHandler(jobRepo, client)
		costSheetZip = costsheet.NewDownloadBatchZipHandler(jobRepo, client)
	}

	editInputsHandler := apprmcost.NewEditInputsHandler(rmCostRepo, rmCostInputsRepo)
	editFixRateHandler := apprmcost.NewEditFixRateHandler(rmCostRepo, rmCostDetailRepo, rmCostInputsRepo)

	rmCostHandler, err := grpcdelivery.NewRMCostHandler(
		rmCostTrigger, rmCostGet, rmCostList, rmCostHistory, rmCostPeriods, rmCostExport, rmCostRequestExport, rmCostExportURL,
		rmCostDetailRepo, editInputsHandler, editFixRateHandler,
	)
	if err != nil {
		return err
	}

	// Canonical Phase B (cost_*) repositories + handlers.
	costProductTypeRepo := postgres.NewCostProductTypeRepository(db)
	costRmTypeRepo := postgres.NewCostRmTypeRepository(db)
	costErpRepo := postgres.NewCostErpRepository(db)
	costProductMasterRepo := postgres.NewCostProductMasterRepository(db)
	costRouteRepo := postgres.NewCostRouteRepository(db)
	// Read-only master projections consumed by PPC (CostMasterLookupService).
	costMasterLookupRepo := postgres.NewCostMasterLookupRepository(db)
	// Canonical Phase A (PRD §7.1) repositories.
	costRequestTypeRepo := postgres.NewCostRequestTypeRepository(db)
	costPaperTubeTypeRepo := postgres.NewCostPaperTubeTypeRepository(db)
	costProductRequestRepo := postgres.NewCostProductRequestRepository(db)
	costRequestCommentRepo := postgres.NewCostRequestCommentRepository(db)
	costAttachmentRepo := postgres.NewCostAttachmentRepository(db)
	costRoutingRuleRepo := postgres.NewCostRoutingRuleRepository(db)
	costAuditLogRepo := postgres.NewCostAuditLogRepository(db)
	costNotificationRepo := postgres.NewCostNotificationRepository(db)
	costProductParameterRepo := postgres.NewCostProductParameterRepository(db)
	costImportJobRepo := postgres.NewCostImportJobRepository(db)
	requestHistoryRepo := postgres.NewRequestHistoryRepository(db)

	costProductTypeHandler, err := grpcdelivery.NewCostProductTypeHandler(costProductTypeRepo)
	if err != nil {
		return err
	}
	costProductTypeHandler.WithOilConfig(costProductTypeRepo) // oil-cost-rm-group: Get/SetCostProductTypeOilConfig
	costRmTypeHandler, err := grpcdelivery.NewCostRmTypeHandler(costRmTypeRepo)
	if err != nil {
		return err
	}
	costErpHandler, err := grpcdelivery.NewCostErpHandler(costErpRepo)
	if err != nil {
		return err
	}
	mbFgProvider := mbsource.NewMBSpinFgProvider(postgres.NewFgCandidateReader(db), mbSpinRepo, parameterRepo)
	mbResolver := mbsource.NewResolver(
		mbFgProvider,
		mbsource.NewMBSpinProvider(mbSpinRepo, parameterRepo),
		mbsource.NewSuperbaProvider(superbaCostSpRepo),
	)
	mbSourceStore := postgres.NewMBSourceAutoFillStore(db)
	mbSourceAutoFill := mbsourceautofill.New(mbSourceStore, mbResolver, parameterRepo)
	mbLinkService := mbsourceautofill.NewLinkService(
		postgres.NewMBSourceLinkReader(db), mbResolver, mbFgProvider, mbSourceStore, mbSourceAutoFill)
	costProductMasterHandler, err := grpcdelivery.NewCostProductMasterHandler(costProductMasterRepo, costProductTypeRepo)
	if err != nil {
		return err
	}

	// Wire async import support (storage + job repo + publisher) into CPM handler.
	costProductMasterHandler.WithImportSupport(costImportJobRepo, storageSvc, rmqAdapter)
	costProductMasterHandler.WithAuditSupport(costAuditLogRepo)
	costProductMasterHandler.WithRMDenierOverrides(costProductMasterRepo)
	costProductMasterHandler.WithRmUsages(postgres.NewCostProductRmUsageRepository(db))
	costProductMasterHandler.WithMBSourceAutoFill(mbSourceAutoFill)
	costProductMasterHandler.WithMBLink(mbLinkService)
	costProductMasterHandler.WithShadeMaster(shadeRepo)
	costProductMasterHandler.WithErpLinkOnCreate(costProductMasterRepo, costProductMasterRepo, auditapp.NewEmitter(costAuditLogRepo))

	// Build CostDataImportHandler (CAPP/CPP async import + export/template for CAPP/CPP/CPM).
	cappExportH := cappapp.NewExportHandler(costProductParameterRepo)
	cappTemplateH := cappapp.NewTemplateHandler()
	cppExportH := cppapp.NewExportHandler(costProductParameterRepo)
	cppTemplateH := cppapp.NewTemplateHandler()
	cpmExportH := cpmapp.NewExportHandler(costProductMasterRepo)
	cpmTemplateH := cpmapp.NewTemplateHandler()
	costDataImportHandler := grpcdelivery.NewCostDataImportHandler(
		costImportJobRepo, storageSvc,
		cappExportH, cappTemplateH,
		cppExportH, cppTemplateH,
		cpmExportH, cpmTemplateH,
		rmqAdapter,
	)

	costRouteHandler, err := grpcdelivery.NewCostRouteHandler(costRouteRepo, costProductRequestRepo)
	if err != nil {
		return err
	}
	costMasterLookupHandler, err := grpcdelivery.NewCostMasterLookupHandler(costMasterLookupRepo)
	if err != nil {
		return err
	}
	costRequestTypeHandler, err := grpcdelivery.NewCostRequestTypeHandler(costRequestTypeRepo)
	if err != nil {
		return err
	}
	costPaperTubeTypeHandler, err := grpcdelivery.NewCostPaperTubeTypeHandler(costPaperTubeTypeRepo)
	if err != nil {
		return err
	}
	// Audit emitter — appends CAL_ rows from request state transitions (S7.5).
	auditEmitter := auditadapter.NewCprEmitter(auditapp.NewEmitter(costAuditLogRepo))
	costProductRequestHandler, err := grpcdelivery.NewCostProductRequestHandler(costProductRequestRepo, costRouteRepo, auditEmitter, costRequestTypeRepo, costProductMasterRepo)
	if err != nil {
		return err
	}
	costRequestCommentHandler, err := grpcdelivery.NewCostRequestCommentHandler(costRequestCommentRepo)
	if err != nil {
		return err
	}
	costAttachmentHandler, err := grpcdelivery.NewCostAttachmentHandler(costAttachmentRepo, storageSvc)
	if err != nil {
		return err
	}
	costRoutingRuleHandler, err := grpcdelivery.NewCostRoutingRuleHandler(costRoutingRuleRepo)
	if err != nil {
		return err
	}
	costAuditLogHandler, err := grpcdelivery.NewCostAuditLogHandler(costAuditLogRepo)
	if err != nil {
		return err
	}
	costNotificationHandler, err := grpcdelivery.NewCostNotificationHandler(costNotificationRepo)
	if err != nil {
		return err
	}
	// Shared notification emitter used by both gRPC handlers and cron jobs.
	costNotifEmitter := costnotifapp.NewEmitter(costNotificationRepo)

	// IAM notification client — used by CPRNotifier and FillNotifier for rule-based
	// fan-out to multiple recipients. Falls back to nop client on dial failure so
	// the server still starts (notifications are best-effort).
	iamNotifClient, iamNotifErr := iamclient.NewClient(
		cfg.IAMClient.Host,
		cfg.IAMClient.Port,
		cfg.IAMClient.InternalServiceToken,
	)
	if iamNotifErr != nil {
		log.Warn().Err(iamNotifErr).Msg("IAM notification client dial failed; using nop (notifications disabled)")
		iamNotifClient = iamclient.NewNopClient()
	} else {
		defer func() {
			if closeErr := iamNotifClient.Close(); closeErr != nil {
				log.Warn().Err(closeErr).Msg("IAM notification client close error")
			}
		}()
	}

	cprIAMNotifier := iamnotifier.NewCPRNotifier(iamNotifClient)
	mbHeadIAMNotifier := iamnotifier.NewMBHeadNotifier(iamNotifClient)
	// Attach MB recipe lifecycle notifications. Best-effort: with the nop client above
	// this is inert, and a notification failure never fails a transition.
	mbHeadHandler = mbHeadHandler.WithNotifier(mbHeadIAMNotifier)
	// E4/E5 need the requester's UUID, which lives in mst_mb_head_lock_log.mbhl_meta.
	// The MB head repository is the only thing that can read or write it.
	mbHeadHandler = mbHeadHandler.WithUnlockActors(mbHeadRepo)
	// Bulk MB Head Regenerate (Phase C). bulkTransitionPublisher is the SAME
	// rmqAdapter every other job publisher above uses — nil when RabbitMQ is
	// unavailable, in which case RequestBulkTransitionHandler.Handle refuses with
	// mbheadbulk.ErrPublisherUnavailable and the gRPC handlers fold that into a
	// clean 503 rather than panicking.
	bulkTransitionHandler := mbheadbulk.NewRequestBulkTransitionHandler(jobRepo, bulkTransitionPublisher, mbCompositionRepo)
	mbHeadHandler = mbHeadHandler.WithBulkTransition(bulkTransitionHandler, jobRepo, mbHeadRepo)
	fillIAMNotifier := iamnotifier.NewFillNotifier(iamNotifClient)

	costProductParameterApp := cppapp.New(costProductParameterRepo, mbSpinRepo).WithOilGroupPolicy(oilGroupPolicy)
	costProductParameterHandler := grpcdelivery.NewCostProductParameterHandler(costProductParameterApp).
		WithParamRepo(parameterRepo).
		WithFormulaRepo(formulaRepo).
		WithAuditSupport(costAuditLogRepo).
		WithSuperbaColours(costcalc.NewSuperbaColourLoader(db.DB)).
		WithMachineParamDefaults(costcalc.NewMachineParamDefaultLoader(db.DB))

	// Bulk Edit Product Params (F4, B4). productParamBulkPublisher is the SAME
	// rmqAdapter every other job publisher above uses — nil when RabbitMQ is
	// unavailable, in which case RequestBulkEditHandler.Handle refuses with
	// productparambulk.ErrPublisherUnavailable and the gRPC handlers fold that
	// into a clean 503 rather than panicking. costProductParameterRepo already
	// implements ProductChecker (ProductExists); costProductMasterRepo backs
	// the best-effort product_code lookup in ListBulkProductParamJobFailures.
	productParamBulkSubmitHandler := productparambulk.NewRequestBulkEditHandler(jobRepo, productParamBulkPublisher, costProductParameterRepo).
		WithOilGroupPolicy(oilGroupPolicy, costProductParameterRepo)
	costProductParamBulkHandler := grpcdelivery.NewCostProductParamBulkHandler().
		WithSubmitHandler(productParamBulkSubmitHandler, jobRepo, costProductMasterRepo)

	// master-lookup-sync: read side (P5) + apply job enqueuer / tracker (P6).
	// lookupSyncPublisher is nil without RabbitMQ → Apply answers 503.
	lookupSyncResolver := lookupsync.NewResolver(
		machineRepo, interminglingRepo, productGradeRepo, mbHeadRepo, mbSpinRepo, boxBobbinCostRepo, parameterRepo,
	).WithSuperbaFallback(mbsource.NewSuperbaProvider(superbaCostSpRepo))
	lookupSyncPlanner := lookupsync.NewPlanner(lookupSyncResolver, parameterRepo, postgres.NewLookupSyncRepository(db))
	costProductLookupSyncHandler, err := grpcdelivery.NewCostProductLookupSyncHandler(lookupSyncPlanner)
	if err != nil {
		return fmt.Errorf("new cost product lookup sync handler: %w", err)
	}
	lookupSyncEnqueuer := lookupsyncjob.NewEnqueuer(jobRepo, lookupSyncPublisher, lookupSyncPlanner)
	lookupSyncJobs := grpcdelivery.NewLookupSyncJobAdapter(
		lookupSyncEnqueuer,
		lookupsyncjob.NewTracker(jobRepo, costProductMasterRepo),
	)
	costProductLookupSyncHandler.WithEnqueuer(lookupSyncJobs).WithJobTracker(lookupSyncJobs)
	// MB Recipe cascade: an edit of a validated recipe queues a lookup sync per cascaded
	// spin after commit (best-effort). Only wired with RabbitMQ — without it the trigger
	// would only ever log ErrPublisherUnavailable.
	if lookupSyncPublisher != nil {
		mbHeadHandler = mbHeadHandler.WithLookupSyncTrigger(lookupsyncjob.NewCascadeTrigger(lookupSyncPlanner, lookupSyncEnqueuer))
		mbSpinHandler = mbSpinHandler.WithUnsuperseder(mbUnsupersedeRepo, lookupsyncjob.NewCascadeTrigger(lookupSyncPlanner, lookupSyncEnqueuer))
		mbSpinHandler = mbSpinHandler.WithReplacer(mbSpinReplaceRepo, lookupsyncjob.NewCascadeTrigger(lookupSyncPlanner, lookupSyncEnqueuer))
		// Spin LDR / dozing / fill-value edits and re-validate keep product copies fresh.
		mbSpinHandler = mbSpinHandler.WithLookupSyncTrigger(lookupsyncjob.NewCascadeTrigger(lookupSyncPlanner, lookupSyncEnqueuer))
		mbHeadHandler = mbHeadHandler.WithRevalidateSpinSync(mbSourceStore)
	}
	// MB spin auto-relink (mb-spin-auto-relink, D1): after Duplicate / Validate / recipe
	// (de)activation / spin is_active or FG edit, relink only products of
	// the affected shade(s) whose pointer is dead or now has a better FG spin (detached,
	// best-effort), then queue a lookup sync per new spin.
	var relinkSync mbsourceautofill.SpinSyncTrigger
	if lookupSyncPublisher != nil {
		relinkSync = lookupsyncjob.NewCascadeTrigger(lookupSyncPlanner, lookupSyncEnqueuer)
	}
	mbLinkService.WithShadeRelink(mbSourceStore, relinkSync)
	mbHeadHandler = mbHeadHandler.WithAutoRelink(mbLinkService)
	mbSpinHandler = mbSpinHandler.WithAutoRelink(mbLinkService)

	// Fill-assignment repositories + handlers.
	fillConfigRepo := postgres.NewCostFillConfigRepository(db)
	fillTaskRepo := postgres.NewCostFillTaskRepository(db)
	// Wire fill-task approval check into the route lock handler.
	// Only tasks with an approver configured block locking; no-approver levels are ignored.
	costRouteHandler.WithFillApprovalChecker(fillTaskRepo)
	// Wire read-time nested-MB flattening into the route graph viewer. Display-only:
	// SaveRouteGraph never consults this, and no write path is touched by it.
	nestedMBFlattener := costrouteapp.NewNestedMBFlattener(costRouteRepo, postgres.NewMBTypeChecker(db))
	costRouteHandler.WithNestedMBFlattener(nestedMBFlattener)
	// Wire read-time computed RM ratio annotation (DENIER-mode products) into the
	// route graph viewer. Same SQL + domain function as the calc engine; read-only.
	costRouteHandler.WithRatioLoader(postgres.NewRouteRMRatioLoader(db))

	upsertGlobalHandler := fillapp.NewUpsertGlobalConfigHandler(fillConfigRepo)
	upsertOverrideHandler := fillapp.NewUpsertOverrideHandler(fillConfigRepo)
	deleteGlobalHandler := fillapp.NewDeleteGlobalConfigHandler(fillConfigRepo)
	listGlobalHandler := fillapp.NewListGlobalConfigHandler(fillConfigRepo)

	createAllTasksHandler := fillapp.NewCreateAllTasksHandler(fillConfigRepo, fillTaskRepo)
	createAllTasksHandler.WithNotifier(fillIAMNotifier)
	costProductRequestHandler.WithFillCreator(createAllTasksHandler)
	costProductRequestHandler.WithFillChecker(fillTaskRepo)
	costProductRequestHandler.WithRouteLockChecker(costRouteRepo)
	costProductRequestHandler.WithParamCounter(costProductParameterRepo)

	// Wire in-app notification emitter to the CPR TransitionHandler so that
	// status-change events (Submit, StartReview, Reject, etc.) produce persisted
	// notifications visible in the frontend bell icon.
	costProductRequestHandler.WithNotifier(&cprNotifEmitterAdapter{emitter: costNotifEmitter})

	// Wire IAM-backed CPR notifier for rule-based multi-recipient fan-out.
	costProductRequestHandler.WithCPRNotifier(cprIAMNotifier)

	// Wire CPR notifier into the comment handler so that CPR_COMMENT_ADDED
	// notifications are emitted whenever a new comment is posted.
	costRequestCommentHandler.WithCPRNotifier(costProductRequestRepo, cprIAMNotifier)

	// Wire approval trace repository so every state transition is recorded and
	// the GetCostProductRequestHistory RPC is enabled.
	costProductRequestHandler.WithHistoryRepo(requestHistoryRepo)

	// Wire param edit log repo (audit trail for param value overrides).
	paramEditLogRepo := postgres.NewCostParamEditLogRepository(db.DB)
	overrideParamHandler := cppapp.NewOverrideParamValuesHandler(costProductParameterRepo, costRouteRepo, paramEditLogRepo)
	overrideParamHandler.WithTaskResetter(fillTaskRepo)
	costProductParameterHandler.WithOverrideHandler(overrideParamHandler)
	costProductParameterHandler.WithEditLogRepo(paramEditLogRepo)

	// Wire param summary handler for GetParamSummary RPC.
	paramSummaryRepo := postgres.NewParamSummaryRepository(db)
	paramSummaryHandler := cprapp.NewGetParamSummaryHandler(paramSummaryRepo).WithEditLogLoader(paramEditLogRepo)
	costProductRequestHandler.WithParamSummary(paramSummaryHandler)

	// Build the completion gate: L100-L102 chain creation + CPR state machine trigger.
	cprCompleter := &cprCompleterAdapter{handler: costProductRequestHandler}
	completionNotifier := &completionNotifierAdapter{emitter: costNotifEmitter}
	completionGate := fillapp.NewCompletionGateHandler(fillTaskRepo, fillConfigRepo, cprCompleter, completionNotifier)
	completionGate.WithFillNotifier(fillIAMNotifier)

	costFillConfigHandler := grpcdelivery.NewCostFillConfigHandler(
		upsertGlobalHandler, upsertOverrideHandler, deleteGlobalHandler, listGlobalHandler,
	)
	costFillTaskHandler := grpcdelivery.NewCostFillTaskHandler(fillTaskRepo, completionGate)
	costFillTaskHandler.WithSubmitFillNotifier(fillIAMNotifier, &cprRequestNoAdapter{repo: costProductRequestRepo})

	// SLA + reminder cron jobs for fill-assignment notifications.
	// reminderGapHours=4: at most one reminder per task per 4 hours.
	const reminderGapHours = 4
	fillSLANotifier := fillnotifierinfra.New(fillTaskRepo, costNotifEmitter)
	slaJob := fillapp.NewSLANotifierJob(fillTaskRepo, fillSLANotifier, reminderGapHours)
	slaJob.WithFillNotifier(fillIAMNotifier)
	reminderJob := fillnotifierinfra.NewReminderJob(fillTaskRepo, costNotifEmitter, reminderGapHours)
	reminderJob.WithFillNotifier(fillIAMNotifier)
	fillCron := cron.New()
	if _, addErr := fillCron.AddFunc("0 * * * *", slaJob.Run); addErr != nil {
		return fmt.Errorf("register sla notifier cron: %w", addErr)
	}
	if _, addErr := fillCron.AddFunc("30 * * * *", reminderJob.Run); addErr != nil {
		return fmt.Errorf("register reminder cron: %w", addErr)
	}
	// P10 auto-relock (K-57 option (a)): an MB recipe whose granted unlock window has
	// expired goes back to the state it was unlocked FROM and is locked again. Minute 15
	// keeps it clear of the hourly (:00) and half-hourly (:30) jobs above.
	mbRelockJob := mbrelock.NewJob(mbHeadRepo)
	if _, addErr := fillCron.AddFunc("15 * * * *", mbRelockJob.Run); addErr != nil {
		return fmt.Errorf("register mb auto-relock cron: %w", addErr)
	}
	fillCron.Start()
	defer fillCron.Stop()

	// S8b: real CostCalcService wiring. Service holds 5 repos + loader + evaluator
	// cache; 11 application handlers wrap individual use cases. Audit emitter is
	// nil for now (cost_audit_log integration lands in S8c orchestrator).
	calcJobRepo := postgres.NewCostCalcJobRepository(db)
	calcChunkRepo := postgres.NewCostCalcChunkRepository(db)
	calcJobProductRepo := postgres.NewCostCalcJobProductRepository(db)
	costResultRepo := postgres.NewCostResultRepository(db)
	costAuditHistoryRepo := postgres.NewCostAuditHistoryRepository(db)
	calcEvalCache := evaluator.NewCache()
	calcLoader := costcalc.NewProductLoader(db.DB)
	// One checker instance serves all three MB guards: the trigger-time scope rejection,
	// the persist-time refusal inside ProcessChunk, and the manual verify/approve block.
	mbTypeChecker := postgres.NewMBTypeChecker(db)
	// Period lock (plan-02 P1-T3): one read-only checker guards costcalc
	// trigger/verify/approve, MB_BATCH and MB push for locked (period, ACTUAL).
	// With no cst_period_lock row every guard passes, so behavior is unchanged.
	periodLockRepo := postgres.NewPeriodLockRepository(db)
	calcSvcOpts := []costcalc.ServiceOption{costcalc.WithMBProductGuard(mbTypeChecker)}
	if rmRateLoader, ok := calcLoader.(costcalc.RMRateOrderLoader); ok {
		calcSvcOpts = append(calcSvcOpts, costcalc.WithRMRateOrderLoader(rmRateLoader))
	}
	if rmLandedLoader, ok := calcLoader.(costcalc.RMLandedOrderLoader); ok {
		calcSvcOpts = append(calcSvcOpts, costcalc.WithRMLandedOrderLoader(rmLandedLoader))
	}
	calcSvc := costcalc.NewService(
		calcJobRepo, calcChunkRepo, calcJobProductRepo, costResultRepo, costAuditHistoryRepo,
		calcLoader, calcEvalCache,
		auditadapter.NewCostCalcEmitter(auditapp.NewEmitter(costAuditLogRepo)), // P0-T9: verify/approve audit (best-effort)
		costCalcJobTriggerPub,
		calcSvcOpts...,
	)
	costCalcHandler := grpcdelivery.NewCostCalcHandler(
		calcSvc,
		costcalc.NewTriggerJobHandler(calcSvc, costcalc.WithMBGuard(mbTypeChecker), costcalc.WithTriggerPeriodLock(periodLockRepo)),
		costcalc.NewGetJobHandler(calcSvc),
		costcalc.NewListJobsHandler(calcSvc),
		costcalc.NewListChunksHandler(calcSvc),
		costcalc.NewListJobProductsHandler(calcSvc),
		costcalc.NewCancelJobHandler(calcSvc),
		costcalc.NewGetCostResultHandler(calcSvc),
		costcalc.NewGetCostBreakdownHandler(calcSvc),
		costcalc.NewListCostHistoryHandler(calcSvc),
		costcalc.NewListCostResultsHandler(calcSvc),
		costcalc.NewPeriodsHandler(calcSvc),
		costcalc.NewVerifyCostHandler(calcSvc, costcalc.WithVerifyMBGuard(mbTypeChecker), costcalc.WithVerifyPeriodLock(periodLockRepo)),
		costcalc.NewApproveCostHandler(calcSvc, costcalc.WithApproveMBGuard(mbTypeChecker), costcalc.WithApprovePeriodLock(periodLockRepo)),
		costcalc.NewGetRouteCostSheetHandler(calcSvc),
		costsheet.NewRequestExportHandler(jobRepo, costResultRepo, costSheetExportPublisher),
		costSheetExportURL,
		costsheet.NewListBatchChildrenHandler(jobRepo, storageSvc),
		costSheetChildURL,
		costsheet.NewGetJobStatusHandler(jobRepo),
		costSheetZip,
		costsheet.NewListExportJobsHandler(jobRepo),
	)

	// MB Push-to-Head: adapts MBHeadRepository/CostResultRepository to mbpush's ports.
	mbPushHeadReader := mbpush.NewMBHeadReaderAdapter(mbHeadRepo)
	mbPushCostReader := mbpush.NewCostReaderAdapter(costResultRepo)
	mbPushPreviewHandler := mbpush.NewPreviewHandler(mbPushHeadReader, mbPushCostReader, cstMBCostRepo)
	mbPushExecuteHandler := mbpush.NewExecuteHandler(db, mbPushHeadReader, mbPushCostReader, cstMBCostRepo, mbPushLogRepo, mbpush.WithPeriodLock(periodLockRepo))
	mbPushHandler, err := grpcdelivery.NewMBPushHandler(mbPushPreviewHandler, mbPushExecuteHandler, mbPushLogRepo)
	if err != nil {
		return err
	}

	// MB_BATCH: computes cst_product_cost rows for every VALIDATED MB Head, reusing the
	// costcalc calc engine + cal_job tracking (design doc §10.3, §10 addendum).
	mbBatchSvc := mbbatch.NewService(
		db,
		mbbatch.NewMBHeadReaderAdapter(mbHeadRepo),
		mbbatch.NewMBEdgeReaderAdapter(mbCompositionRepo),
		mbbatch.NewResultWriterAdapter(costResultRepo),
		calcLoader, calcEvalCache,
		costAuditHistoryRepo,
		calcJobRepo,
	)
	mbBatchTriggerHandler := mbbatch.NewTriggerHandler(mbBatchSvc, calcJobRepo, mbbatch.WithPeriodLock(periodLockRepo),
		mbbatch.WithSnapshotPeriods(costResultRepo))
	// Re-validating an already-costed recipe refreshes its snapshots (+ MB dependents) for
	// every unlocked period that has one, after commit, detached from the approve request.
	mbHeadHandler = mbHeadHandler.WithRevalidateRecompute(mbBatchTriggerHandler)
	mbBatchHandler, err := grpcdelivery.NewMBBatchHandler(mbBatchTriggerHandler)
	if err != nil {
		return err
	}

	// BI (Executive Dashboard) gRPC handlers.
	biDashboardHandler, err := grpcdelivery.NewBIDashboardHandler(
		dashboardapp.NewCreateHandler(biDashboardRepo),
		dashboardapp.NewGetHandler(biDashboardRepo),
		dashboardapp.NewListHandler(biDashboardRepo),
		dashboardapp.NewUpdateHandler(biDashboardRepo, biChartCache),
		dashboardapp.NewDeleteHandler(biDashboardRepo, biChartCache),
		dashboardapp.NewDuplicateHandler(biDashboardRepo),
		dashboardapp.NewSetRolesHandler(biDashboardRepo, biChartCache),
		dashboardapp.NewListAccessibleHandler(biDashboardRepo),
		dashboardapp.NewListFeaturedHandler(biDashboardRepo),
		groupapp.NewCreateHandler(biGroupRepo),
		groupapp.NewListHandler(biGroupRepo),
		groupapp.NewUpdateHandler(biGroupRepo),
		groupapp.NewDeleteHandler(biGroupRepo),
		biAuditRepo,
	)
	if err != nil {
		return err
	}

	biChartDataHandler, err := grpcdelivery.NewBIChartDataHandler(
		chartdataapp.NewGetDataHandler(biDashboardRepo, biFactRepo, biChartCache, redisinfra.HashFilters),
		chartdataapp.NewPreviewHandler(biFactRepo),
	)
	if err != nil {
		return err
	}

	biDataSourceHandler, err := grpcdelivery.NewBIDataSourceHandler(
		datasourceapp.NewListHandler(biDataSourceRepo),
		datasourceapp.NewGetDistinctsHandler(biFactRepo),
	)
	if err != nil {
		return err
	}

	// ERP cost integration writer (P0-T14). Always non-nil and fails closed to
	// "disabled". In oracle mode the oracle_if pool is opened lazily (no
	// connection until a call), so the service boots unchanged when Oracle is
	// absent; the server only reads the mode (G2), the worker does the calls.
	erpWriter := setupErpWriter(cfg)

	// Oracle BI ETL runners (optional — graceful degradation when Oracle is unavailable).
	// bietl.Router picks the runner by the job's data source (HD-01): ERP_ORACLE → MV loader,
	// HRIS_ORACLE → HRIS loader (H010). A source without a runner fails its job with a clear
	// message; the service itself keeps running.
	biETLRouter := bietl.NewRouter(biDataSourceRepo)
	oracleClient, oracleErr := oracleinfra.NewClient(cfg.Oracle, log.Logger)
	if oracleErr != nil {
		log.Warn().Err(oracleErr).Msg("Oracle unavailable; BI ETL jobs (etl_mis/etl_delivery_margin/etl_sales) will fail gracefully")
	} else {
		defer func() {
			if cErr := oracleClient.Close(); cErr != nil {
				log.Warn().Err(cErr).Msg("Failed to close Oracle connection")
			}
		}()
		biMVRepo := oracleinfra.NewBIMVRepository(oracleClient)
		biETLRouter.Register(bietl.SourceERPOracle, bietl.NewMVLoader(biMVRepo, biFactRepo))
	}
	// Oracle -> Product Master ETL (P5): source only when Oracle is up; otherwise RPCs answer 503.
	var etlSrc cpmdomain.EtlSource
	if oracleErr == nil {
		etlSrc = oracleinfra.NewASPAKMergeItemRepository(oracleClient.ReadOnly())
	} else {
		log.Warn().Msg("Product ETL from Oracle disabled (Oracle unavailable); RPCs return 503")
	}
	costProductMasterHandler.WithProductEtl(cpmapp.NewProductEtlService(etlSrc,
		postgres.NewCostProductEtlRepository(db), shadeRepo, mbSourceAutoFill, cfg.ProductETL.ProductApplyLimit))
	// HRIS connection (HD-02): separate read-only account; opt-in via ORACLE_HRIS_* env.
	if hrisClient := setupHRISClient(cfg.OracleHRIS); hrisClient != nil {
		defer func() {
			if cErr := hrisClient.Close(); cErr != nil {
				log.Warn().Err(cErr).Msg("Failed to close Oracle HRIS connection")
			}
		}()
		hrStaging := postgres.NewBiHRStagingRepository(db)
		biETLRouter.Register(bietl.SourceHRISOracle, bietl.NewHRISLoader(
			oracleinfra.NewHRISOTRepository(hrisClient),
			hrStaging,
		).WithATT(oracleinfra.NewHRISATTRepository(hrisClient), hrStaging))
		// The HRIS loader is registered here by H010 (bietl.SourceHRISOracle).
		// Packed production (PP-03): same connection, routed by target_type PP_PACK.
		biETLRouter.RegisterTarget(bietl.SourceHRISOracle, bietl.TargetPPPack, bietl.NewPPLoader(
			oracleinfra.NewASPAKPackProdRepository(hrisClient), postgres.NewBiPPStagingRepository(db), log.Logger))
	}
	var biETLRunner jobapp.BIETLRunner = biETLRouter

	// ERP cost integration (plan-04 P3-T3/T4): CreateBatch, batch-step
	// trigger and period lock/unlock with the real read-only ADJ posted probe.
	// Core RPCs exposed via ErpIntegrationService (P6-T3a).
	costProductMasterHandler.WithErpAttributes(cpmapp.NewUpdateErpAttributesHandler(costProductMasterRepo, costProductMasterRepo, auditapp.NewEmitter(costAuditLogRepo)))
	costProductMasterHandler.WithRMRatioMode(cpmapp.NewUpdateRMRatioModeHandler(costProductMasterRepo, costProductMasterRepo, auditapp.NewEmitter(costAuditLogRepo)))
	costProductMasterHandler.WithFixCostMinThreshold(cpmapp.NewUpdateFixCostMinThresholdHandler(costProductMasterRepo, costProductMasterRepo, auditapp.NewEmitter(costAuditLogRepo)))
	erpInt := setupErpIntegration(cfg, db, jobRepo, periodLockRepo, costAuditLogRepo, oracleClient, oracleErr, rmqAdapter, erpWriter, costProductMasterRepo, costProductTypeRepo)
	erpIntegrationHandler := grpcdelivery.NewErpIntegrationGRPCHandler(grpcdelivery.ErpIntegrationDeps{
		Create: erpInt.createBatch, Steps: erpInt.stepTrigger, Batches: erpInt.batches, Ack: erpInt.ackWarnings,
		PushPrev: erpInt.pushPreview, ValPreview: erpInt.valuationPreview, Lock: erpInt.lock, Unlock: erpInt.unlock,
		Previews: erpInt.previews, Schedule: erpInt.scheduleHandler, PeriodLock: periodlockapp.NewGetHandler(periodLockRepo),
		Coverage: erpInt.coverage, StdCost: erpInt.stdCost, AdjControl: erpInt.stdCost, Recon: erpInt.stdCost, OracleCall: erpInt.oracleCall, Sanity: erpInt.sanity,
		LinkReport: erpInt.linkReadiness, Backtest: erpInt.backtest, Config: erpInt.cfgView,
		Abandon: erpInt.abandon, LinkErp: erpInt.linkErp, CreateProduct: erpInt.createProduct, MasterSync: erpInt.masterSync,
	})
	erpRuleHandler := setupErpRule(db, erpInt.batches, costAuditLogRepo)
	// ERP integration gauges (plan-06 P5-T8): read-only PG aggregates sampled
	// every minute until shutdown.
	go erpmetrics.NewErpStatsSampler(postgres.NewErpMetricsRepository(db), time.Minute).Run(ctx)

	// Shade master Oracle sync (R8) — same graceful-degradation shape as the BI
	// ETL runner above: a nil shade.Source makes SyncHandler.Execute return
	// shade.ErrSyncNotConfigured through the normal error-response path instead
	// of crashing the service when Oracle credentials are unset.
	var shadeOracleSource domainshade.Source
	if oracleErr == nil {
		shadeOracleSource = oracleinfra.NewShadeRepository(oracleClient)
	} else {
		log.Warn().Msg("Oracle unavailable; shade master Sync RPC will report ErrSyncNotConfigured")
	}
	shadeSyncHandler := appshade.NewSyncHandler(shadeOracleSource, shadeRepo, log.Logger)
	// Superba Cost SP master. The Oracle source is not wired yet (phase P4), so
	// the nil Source makes the Sync RPC report ErrSyncNotConfigured.
	superbaCostSpHandler, err := grpcdelivery.NewSuperbaCostSpHandler(
		appsuperbacostsp.NewCreateHandler(superbaCostSpRepo),
		appsuperbacostsp.NewGetHandler(superbaCostSpRepo),
		appsuperbacostsp.NewListHandler(superbaCostSpRepo),
		appsuperbacostsp.NewUpdateHandler(superbaCostSpRepo),
		appsuperbacostsp.NewDeleteHandler(superbaCostSpRepo),
		appsuperbacostsp.NewSyncHandler(nil, superbaCostSpRepo, log.Logger),
	)
	if err != nil {
		return fmt.Errorf("new superba cost sp handler: %w", err)
	}
	shadeHandler, err := grpcdelivery.NewShadeHandler(
		appshade.NewCreateHandler(shadeRepo),
		appshade.NewGetHandler(shadeRepo),
		appshade.NewListHandler(shadeRepo),
		appshade.NewUpdateHandler(shadeRepo),
		shadeSyncHandler,
	)
	if err != nil {
		return fmt.Errorf("new shade handler: %w", err)
	}

	// Customer master Oracle sync (Q004) — same graceful degradation as shade: a nil
	// Source makes SyncCustomers report ErrSyncNotConfigured instead of crashing.
	customerRepo := postgres.NewCustomerRepository(db)
	var customerOracleSource domaincustomer.Source
	if oracleErr == nil {
		customerOracleSource = oracleinfra.NewCustomerRepository(oracleClient)
	} else {
		log.Warn().Msg("Oracle unavailable; customer master Sync RPC will report ErrSyncNotConfigured")
	}
	customerHandler, err := grpcdelivery.NewCustomerHandler(
		appcustomer.NewCreateHandler(customerRepo),
		appcustomer.NewGetHandler(customerRepo),
		appcustomer.NewListHandler(customerRepo),
		appcustomer.NewUpdateHandler(customerRepo),
		appcustomer.NewSyncHandler(customerOracleSource, customerRepo, log.Logger),
	)
	if err != nil {
		return fmt.Errorf("new customer handler: %w", err)
	}

	// TQM sample master data (Q010).
	tqmBaseRepo := postgres.NewTqmSampleBaseColorRepository(db)
	tqmLookupRepo := postgres.NewTqmSampleLookupRepository(db)
	tqmMasterHandler, err := grpcdelivery.NewTqmSampleMasterHandler(
		apptqmmaster.NewLookupService(tqmLookupRepo),
		apptqmmaster.NewBaseColorService(tqmBaseRepo),
		apptqmmaster.NewColorService(postgres.NewTqmSampleColorRepository(db), tqmBaseRepo),
		apptqmmaster.NewSupplierService(postgres.NewTqmSampleSupplierRepository(db)),
	)
	if err != nil {
		return fmt.Errorf("new tqm sample master handler: %w", err)
	}

	// KYP master data (K003).
	kypMasterHandler, err := grpcdelivery.NewKypMasterHandler(
		appkypmaster.NewProcessTypeService(postgres.NewKypProcessTypeRepository(db)),
		appkypmaster.NewClassificationService(postgres.NewKypClassificationRepository(db)),
		appkypmaster.NewMaterialTypeService(postgres.NewKypMaterialTypeRepository(db)),
	)
	if err != nil {
		return fmt.Errorf("new kyp master handler: %w", err)
	}
	// KYP documents + revisions (K004; release/revision lifecycle in K005).
	kypHandler, err := grpcdelivery.NewKypHandler(
		appkypdocument.NewService(postgres.NewKypDocumentRepository(db), customerRepo),
	)
	if err != nil {
		return fmt.Errorf("new kyp handler: %w", err)
	}

	// TQM sample development requests (Q012). Approve/reject notify the requester via IAM (Q013).
	tqmReqRepo := postgres.NewTqmSampleRequestRepository(db)
	tqmAudit := auditapp.NewEmitter(costAuditLogRepo)
	tqmValidator := apptqmreq.NewValidator(tqmReqRepo, customerRepo, tqmLookupRepo)
	tqmTransition := apptqmreq.NewTransitionHandler(tqmReqRepo, tqmValidator, tqmAudit)
	tqmTransition.Notifier = iamnotifier.NewTqmSampleNotifier(iamNotifClient)
	tqmRequestHandler, err := grpcdelivery.NewTqmSampleRequestHandler(grpcdelivery.TqmSampleRequestDeps{
		Create:     apptqmreq.NewCreateHandler(tqmReqRepo, tqmValidator, tqmAudit),
		Update:     apptqmreq.NewUpdateHandler(tqmReqRepo, tqmValidator, tqmAudit),
		Query:      apptqmreq.NewQueryHandler(tqmReqRepo),
		Transition: tqmTransition,
		Duplicate:  apptqmreq.NewDuplicateHandler(tqmReqRepo, tqmValidator, tqmAudit),
		FromColor:  apptqmreq.NewCreateFromColorHandler(tqmReqRepo, tqmValidator, tqmAudit),
	})
	if err != nil {
		return fmt.Errorf("new tqm sample request handler: %w", err)
	}
	// TQM sample lab trials (Q020). Complete notifies the requester (Decision 9).
	tqmLab := apptqmreq.NewLabHandler(tqmReqRepo, postgres.NewTqmSampleSupplierRepository(db), tqmAudit)
	tqmLab.Notifier = tqmTransition.Notifier
	tqmLabHandler, err := grpcdelivery.NewTqmSampleLabHandler(tqmLab)
	if err != nil {
		return fmt.Errorf("new tqm sample lab handler: %w", err)
	}

	// TQM sample shipment and despatch (Q022). Despatch notifies the requester (Decision 9).
	tqmShipment := apptqmreq.NewShipmentHandler(tqmReqRepo, tqmLookupRepo, tqmAudit)
	tqmShipment.Notifier = tqmTransition.Notifier
	// The recipient name snapshot comes from IAM. grpc.NewClient dials lazily, so the nop
	// fallback below only covers a bad address; a runtime IAM outage or timeout is handled
	// per call in ShipmentHandler.resolveRecipient (logged, name left empty, shipment still
	// created; an unknown user is still rejected).
	iamUserClient, iamUserErr := iamclient.NewUserClient(cfg.IAMClient.Host, cfg.IAMClient.Port, cfg.IAMClient.InternalServiceToken)
	if iamUserErr != nil {
		log.Warn().Err(iamUserErr).Msg("IAM user client init failed; TQM shipment recipient names stay empty")
		iamUserClient = iamclient.NewNopUserClient()
	} else {
		defer func() {
			if closeErr := iamUserClient.Close(); closeErr != nil {
				log.Warn().Err(closeErr).Msg("IAM user client close error")
			}
		}()
	}
	tqmShipment.Users = iamnotifier.NewTqmUserNames(iamUserClient)
	tqmShipmentHandler, err := grpcdelivery.NewTqmSampleShipmentHandler(tqmShipment)
	if err != nil {
		return fmt.Errorf("new tqm sample shipment handler: %w", err)
	}
	// TQM sample attachments (Q027); storageSvc may be nil (uploads then answer 503).
	tqmAttachmentHandler, err := grpcdelivery.NewTqmSampleAttachmentHandler(
		apptqmreq.NewAttachmentHandler(tqmReqRepo, postgres.NewTqmSampleAttachmentRepository(db), storageSvc))
	if err != nil {
		return fmt.Errorf("new tqm sample attachment handler: %w", err)
	}

	biMVRefresher := &biMVRefresherAdapter{db: db}
	biJobTriggerHandler := jobapp.NewTriggerHandler(biJobRepo, biMVRefresher, biETLRunner, biChartCache)
	biJobHandler, err := grpcdelivery.NewBIJobHandler(
		jobapp.NewListHandler(biJobRepo),
		jobapp.NewListLogsHandler(biJobRepo),
		jobapp.NewEtlStatusHandler(biJobRepo),
		biJobTriggerHandler,
		jobapp.NewCreateHandler(biJobRepo),
		jobapp.NewUpdateHandler(biJobRepo),
		jobapp.NewDeleteHandler(biJobRepo),
	)
	if err != nil {
		return fmt.Errorf("create BI job handler: %w", err)
	}
	// BI job scheduler — fires ETL/MV_REFRESH jobs automatically on their cron schedule.
	// Syncs active jobs from DB every 5 minutes to pick up admin changes without restart.
	biJobScheduler := jobapp.NewBiJobScheduler(biJobRepo, biJobTriggerHandler, log.Logger, 5*time.Minute)
	go biJobScheduler.Start(ctx)

	excelUploadSourceLookup := func(ctx context.Context) (uuid.UUID, error) {
		ds, err := biDataSourceRepo.GetByCode(ctx, "EXCEL_UPLOAD")
		if err != nil {
			return uuid.Nil, err
		}
		return ds.ID, nil
	}
	biUploadHandler, err := grpcdelivery.NewBIUploadHandler(
		uploadapp.NewTemplateHandler(),
		uploadapp.NewParseHandler(biUploadRepo, excelUploadSourceLookup),
		uploadapp.NewCommitHandler(biUploadRepo),
		uploadapp.NewCancelHandler(biUploadRepo),
		uploadapp.NewListHandler(biUploadRepo),
	)
	if err != nil {
		return err
	}

	// Setup and start servers
	return startServers(ctx, cfg,
		uomHandler, rmCategoryHandler, parameterHandler, formulaHandler, uomCategoryHandler,
		boxBobbinCostHandler,
		mbHeadHandler, mbSpinHandler,
		mbCompositionHandler, mbParamHandler, mbLustureHandler, mbWorkflowLogHandler, mbPushHandler,
		mbCrossSectionHandler, mbCrossSectionFactorHandler, mbDozingHandler,
		mbBatchHandler,
		machineHandler, interminglingHandler, spinFixedCostHandler, yarnTxWeightHandler, yarnTxWeightGroupHandler, productGradeHandler, lookupMasterHandler, yarnLookupFillHandler,
		shadeHandler, customerHandler, tqmMasterHandler, tqmRequestHandler, tqmLabHandler, tqmShipmentHandler, tqmAttachmentHandler,
		kypMasterHandler, kypHandler,
		superbaCostSpHandler,
		oracleSyncHandler, rmGroupHandler, rmCostHandler,
		costProductTypeHandler, costRmTypeHandler, costErpHandler, costProductMasterHandler, costRouteHandler,
		costMasterLookupHandler,
		costRequestTypeHandler, costPaperTubeTypeHandler, costProductRequestHandler,
		costRequestCommentHandler, costAttachmentHandler,
		costRoutingRuleHandler, costAuditLogHandler, costNotificationHandler,
		costProductParameterHandler,
		costProductParamBulkHandler,
		costProductLookupSyncHandler,
		costDataImportHandler,
		costCalcHandler,
		costFillConfigHandler, costFillTaskHandler,
		biDashboardHandler, biChartDataHandler, biDataSourceHandler, biJobHandler, erpIntegrationHandler, erpRuleHandler, biUploadHandler,
		tokenBlacklist)
}

// setupLogger configures the application logger.
func setupLogger() {
	zerolog.TimeFieldFormat = time.RFC3339
	if os.Getenv("APP_ENV") == "development" {
		log.Logger = log.Output(zerolog.ConsoleWriter{Out: os.Stderr})
	}
}

// setupTracing initializes tracing and returns a cleanup function.
func setupTracing(ctx context.Context, cfg *config.Config) func() {
	tracingProvider, err := tracing.NewProvider(ctx, &cfg.Tracing, cfg.App.Name, cfg.App.Version)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to setup tracing, continuing without it")
		return func() {}
	}

	if tracingProvider == nil {
		return func() {}
	}

	return func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		if err := tracingProvider.Shutdown(shutdownCtx); err != nil {
			log.Warn().Err(err).Msg("Failed to shutdown tracing provider")
		}
	}
}

// setupDatabase creates a database connection.
func setupDatabase(cfg *config.Config) (*postgres.DB, error) {
	db, err := postgres.NewConnection(&cfg.Database)
	if err != nil {
		return nil, err
	}

	log.Info().
		Str("host", cfg.Database.Host).
		Int("port", cfg.Database.Port).
		Str("database", cfg.Database.Name).
		Msg("Database connection established")

	return db, nil
}

// closeDatabase closes the database connection.
func closeDatabase(db *postgres.DB) {
	if err := db.Close(); err != nil {
		log.Warn().Err(err).Msg("Failed to close database connection")
	}
}

// setupRedis creates a Redis connection (optional - graceful degradation).
func setupRedis(cfg *config.Config) (*redisinfra.Client, *redisinfra.UOMCache) {
	redisClient, err := redisinfra.NewClient(&cfg.Redis)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to connect to Redis, continuing without cache")
		return nil, nil
	}

	uomCache := redisinfra.NewUOMCache(redisClient)
	log.Info().
		Str("host", cfg.Redis.Host).
		Int("port", cfg.Redis.Port).
		Msg("Redis connection established")

	return redisClient, uomCache
}

// closeRedis closes the Redis connection.
func closeRedis(client *redisinfra.Client) {
	if err := client.Close(); err != nil {
		log.Warn().Err(err).Msg("Failed to close Redis connection")
	}
}

// setupAuthRedis creates a Redis connection to IAM's shared blacklist (optional).
func setupAuthRedis(cfg *config.Config) *redisinfra.TokenBlacklist {
	blacklist, err := redisinfra.NewTokenBlacklist(&cfg.AuthRedis)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to connect to auth Redis, continuing without token blacklist")
		return nil
	}
	return blacklist
}

// closeAuthRedis closes the auth Redis connection.
func closeAuthRedis(bl *redisinfra.TokenBlacklist) {
	if err := bl.Close(); err != nil {
		log.Warn().Err(err).Msg("Failed to close auth Redis connection")
	}
}

// startServers starts the gRPC and HTTP servers and handles graceful shutdown.
func startServers(ctx context.Context, cfg *config.Config,
	uomHandler *grpcdelivery.UOMHandler,
	rmCategoryHandler *grpcdelivery.RMCategoryHandler,
	parameterHandler *grpcdelivery.ParameterHandler,
	formulaHandler *grpcdelivery.FormulaHandler,
	uomCategoryHandler *grpcdelivery.UOMCategoryHandler,
	boxBobbinCostHandler *grpcdelivery.BoxBobbinCostHandler,
	mbHeadHandler *grpcdelivery.MBHeadHandler,
	mbSpinHandler *grpcdelivery.MBSpinHandler,
	mbCompositionHandler *grpcdelivery.MBCompositionHandler,
	mbParamHandler *grpcdelivery.MBParamHandler,
	mbLustureHandler *grpcdelivery.MBLustureHandler,
	mbWorkflowLogHandler *grpcdelivery.MBWorkflowLogHandler,
	mbPushHandler *grpcdelivery.MBPushHandler,
	mbCrossSectionHandler *grpcdelivery.MBCrossSectionHandler,
	mbCrossSectionFactorHandler *grpcdelivery.MBCrossSectionFactorHandler,
	mbDozingHandler *grpcdelivery.MBDozingHandler,
	mbBatchHandler *grpcdelivery.MBBatchHandler,
	machineHandler *grpcdelivery.MachineHandler,
	interminglingHandler *grpcdelivery.InterminglingHandler,
	spinFixedCostHandler *grpcdelivery.SpinFixedCostHandler,
	yarnTxWeightHandler *grpcdelivery.YarnTxWeightHandler,
	yarnTxWeightGroupHandler *grpcdelivery.YarnTxWeightGroupHandler,
	productGradeHandler *grpcdelivery.ProductGradeHandler,
	lookupMasterHandler *grpcdelivery.LookupMasterHandler,
	yarnLookupFillHandler *grpcdelivery.YarnLookupFillHandler,
	shadeHandler *grpcdelivery.ShadeHandler,
	customerHandler *grpcdelivery.CustomerHandler,
	tqmMasterHandler *grpcdelivery.TqmSampleMasterHandler,
	tqmRequestHandler *grpcdelivery.TqmSampleRequestHandler,
	tqmLabHandler *grpcdelivery.TqmSampleLabHandler,
	tqmShipmentHandler *grpcdelivery.TqmSampleShipmentHandler,
	tqmAttachmentHandler *grpcdelivery.TqmSampleAttachmentHandler,
	kypMasterHandler *grpcdelivery.KypMasterHandler,
	kypHandler *grpcdelivery.KypHandler,
	superbaCostSpHandler *grpcdelivery.SuperbaCostSpHandler,
	oracleSyncHandler *grpcdelivery.OracleSyncHandler,
	rmGroupHandler *grpcdelivery.RMGroupHandler,
	rmCostHandler *grpcdelivery.RMCostHandler,
	costProductTypeHandler *grpcdelivery.CostProductTypeHandler,
	costRmTypeHandler *grpcdelivery.CostRmTypeHandler,
	costErpHandler *grpcdelivery.CostErpHandler,
	costProductMasterHandler *grpcdelivery.CostProductMasterHandler,
	costRouteHandler *grpcdelivery.CostRouteHandler,
	costMasterLookupHandler *grpcdelivery.CostMasterLookupHandler,
	costRequestTypeHandler *grpcdelivery.CostRequestTypeHandler,
	costPaperTubeTypeHandler *grpcdelivery.CostPaperTubeTypeHandler,
	costProductRequestHandler *grpcdelivery.CostProductRequestHandler,
	costRequestCommentHandler *grpcdelivery.CostRequestCommentHandler,
	costAttachmentHandler *grpcdelivery.CostAttachmentHandler,
	costRoutingRuleHandler *grpcdelivery.CostRoutingRuleHandler,
	costAuditLogHandler *grpcdelivery.CostAuditLogHandler,
	costNotificationHandler *grpcdelivery.CostNotificationHandler,
	costProductParameterHandler *grpcdelivery.CostProductParameterHandler,
	costProductParamBulkHandler *grpcdelivery.CostProductParamBulkHandler,
	costProductLookupSyncHandler *grpcdelivery.CostProductLookupSyncHandler,
	costDataImportHandler *grpcdelivery.CostDataImportHandler,
	costCalcHandler *grpcdelivery.CostCalcHandler,
	costFillConfigHandler *grpcdelivery.CostFillConfigHandler,
	costFillTaskHandler *grpcdelivery.CostFillTaskHandler,
	biDashboardHandler *grpcdelivery.BIDashboardHandler,
	biChartDataHandler *grpcdelivery.BIChartDataHandler,
	biDataSourceHandler *grpcdelivery.BIDataSourceHandler,
	biJobHandler *grpcdelivery.BIJobHandler,
	erpIntegrationHandler *grpcdelivery.ErpIntegrationHandler,
	erpRuleHandler *grpcdelivery.ErpRuleHandler,
	biUploadHandler *grpcdelivery.BIUploadHandler,
	tokenBlacklist *redisinfra.TokenBlacklist,
) error {
	// Setup gRPC server with JWT auth and token blacklist
	grpcServer, err := grpcdelivery.NewServer(&cfg.Server, nil, &cfg.JWT, tokenBlacklist, tokenBlacklist)
	if err != nil {
		return err
	}

	// Register services
	financev1.RegisterUOMServiceServer(grpcServer.GRPCServer(), uomHandler)
	financev1.RegisterRMCategoryServiceServer(grpcServer.GRPCServer(), rmCategoryHandler)
	financev1.RegisterParameterServiceServer(grpcServer.GRPCServer(), parameterHandler)
	financev1.RegisterFormulaServiceServer(grpcServer.GRPCServer(), formulaHandler)
	financev1.RegisterUOMCategoryServiceServer(grpcServer.GRPCServer(), uomCategoryHandler)
	financev1.RegisterBoxBobbinCostServiceServer(grpcServer.GRPCServer(), boxBobbinCostHandler)
	financev1.RegisterMBHeadServiceServer(grpcServer.GRPCServer(), mbHeadHandler)
	financev1.RegisterMBSpinServiceServer(grpcServer.GRPCServer(), mbSpinHandler)
	financev1.RegisterMbCompositionServiceServer(grpcServer.GRPCServer(), mbCompositionHandler)
	financev1.RegisterMbParamServiceServer(grpcServer.GRPCServer(), mbParamHandler)
	financev1.RegisterMbLustureServiceServer(grpcServer.GRPCServer(), mbLustureHandler)
	financev1.RegisterMbCrossSectionServiceServer(grpcServer.GRPCServer(), mbCrossSectionHandler)
	financev1.RegisterMbCrossSectionFactorServiceServer(grpcServer.GRPCServer(), mbCrossSectionFactorHandler)
	financev1.RegisterMBDozingServiceServer(grpcServer.GRPCServer(), mbDozingHandler)
	financev1.RegisterMbWorkflowLogServiceServer(grpcServer.GRPCServer(), mbWorkflowLogHandler)
	financev1.RegisterMbPushServiceServer(grpcServer.GRPCServer(), mbPushHandler)
	financev1.RegisterMbBatchServiceServer(grpcServer.GRPCServer(), mbBatchHandler)
	// Yarn master services.
	financev1.RegisterMachineServiceServer(grpcServer.GRPCServer(), machineHandler)
	financev1.RegisterInterminglingServiceServer(grpcServer.GRPCServer(), interminglingHandler)
	financev1.RegisterSpinFixedCostServiceServer(grpcServer.GRPCServer(), spinFixedCostHandler)
	financev1.RegisterYarnTxWeightServiceServer(grpcServer.GRPCServer(), yarnTxWeightHandler)
	financev1.RegisterYarnTxWeightGroupServiceServer(grpcServer.GRPCServer(), yarnTxWeightGroupHandler)
	financev1.RegisterProductGradeServiceServer(grpcServer.GRPCServer(), productGradeHandler)
	financev1.RegisterLookupMasterServiceServer(grpcServer.GRPCServer(), lookupMasterHandler)
	financev1.RegisterYarnLookupFillServiceServer(grpcServer.GRPCServer(), yarnLookupFillHandler)
	financev1.RegisterShadeServiceServer(grpcServer.GRPCServer(), shadeHandler)
	financev1.RegisterCustomerServiceServer(grpcServer.GRPCServer(), customerHandler)
	financev1.RegisterTqmSampleMasterServiceServer(grpcServer.GRPCServer(), tqmMasterHandler)
	financev1.RegisterTqmSampleRequestServiceServer(grpcServer.GRPCServer(), tqmRequestHandler)
	financev1.RegisterTqmSampleLabServiceServer(grpcServer.GRPCServer(), tqmLabHandler)
	financev1.RegisterTqmSampleShipmentServiceServer(grpcServer.GRPCServer(), tqmShipmentHandler)
	financev1.RegisterTqmSampleAttachmentServiceServer(grpcServer.GRPCServer(), tqmAttachmentHandler)
	financev1.RegisterKypMasterServiceServer(grpcServer.GRPCServer(), kypMasterHandler)
	financev1.RegisterKypServiceServer(grpcServer.GRPCServer(), kypHandler)
	financev1.RegisterSuperbaCostSpServiceServer(grpcServer.GRPCServer(), superbaCostSpHandler)
	financev1.RegisterOracleSyncServiceServer(grpcServer.GRPCServer(), oracleSyncHandler)
	financev1.RegisterRMGroupServiceServer(grpcServer.GRPCServer(), rmGroupHandler)
	financev1.RegisterRMCostServiceServer(grpcServer.GRPCServer(), rmCostHandler)
	// Canonical Phase B services (PRD §7.2-§7.3).
	financev1.RegisterCostProductTypeServiceServer(grpcServer.GRPCServer(), costProductTypeHandler)
	financev1.RegisterCostRmTypeServiceServer(grpcServer.GRPCServer(), costRmTypeHandler)
	financev1.RegisterCostErpLookupServiceServer(grpcServer.GRPCServer(), costErpHandler)
	financev1.RegisterCostProductMasterServiceServer(grpcServer.GRPCServer(), costProductMasterHandler)
	financev1.RegisterCostRouteServiceServer(grpcServer.GRPCServer(), costRouteHandler)
	// Read-only master lookups consumed by the PPC service.
	financev1.RegisterCostMasterLookupServiceServer(grpcServer.GRPCServer(), costMasterLookupHandler)
	// Canonical Phase A services (PRD §7.1).
	financev1.RegisterCostRequestTypeServiceServer(grpcServer.GRPCServer(), costRequestTypeHandler)
	financev1.RegisterCostPaperTubeTypeServiceServer(grpcServer.GRPCServer(), costPaperTubeTypeHandler)
	financev1.RegisterCostProductRequestServiceServer(grpcServer.GRPCServer(), costProductRequestHandler)
	financev1.RegisterCostRequestCommentServiceServer(grpcServer.GRPCServer(), costRequestCommentHandler)
	financev1.RegisterCostAttachmentServiceServer(grpcServer.GRPCServer(), costAttachmentHandler)
	financev1.RegisterCostRoutingRuleServiceServer(grpcServer.GRPCServer(), costRoutingRuleHandler)
	financev1.RegisterCostAuditLogServiceServer(grpcServer.GRPCServer(), costAuditLogHandler)
	financev1.RegisterCostNotificationServiceServer(grpcServer.GRPCServer(), costNotificationHandler)
	financev1.RegisterCostProductParameterServiceServer(grpcServer.GRPCServer(), costProductParameterHandler)
	// F4 (B4): Bulk Edit Product Params — a separate proto service from
	// CostProductParameterService (own Unimplemented embed, own auth_interceptor
	// permission mappings).
	financev1.RegisterCostProductParamBulkServiceServer(grpcServer.GRPCServer(), costProductParamBulkHandler)
	financev1.RegisterCostProductLookupSyncServiceServer(grpcServer.GRPCServer(), costProductLookupSyncHandler)
	// Costing data import/export service.
	financev1.RegisterCostDataImportServiceServer(grpcServer.GRPCServer(), costDataImportHandler)
	// S8a foundation: CostCalcService stub.
	financev1.RegisterCostCalcServiceServer(grpcServer.GRPCServer(), costCalcHandler)

	// Fill-assignment services.
	financev1.RegisterCostLevelAssignmentConfigServiceServer(grpcServer.GRPCServer(), costFillConfigHandler)
	financev1.RegisterCostFillTaskServiceServer(grpcServer.GRPCServer(), costFillTaskHandler)

	// BI services
	financev1.RegisterDashboardServiceServer(grpcServer.GRPCServer(), biDashboardHandler)
	financev1.RegisterChartDataServiceServer(grpcServer.GRPCServer(), biChartDataHandler)
	financev1.RegisterDataSourceServiceServer(grpcServer.GRPCServer(), biDataSourceHandler)
	financev1.RegisterBiJobServiceServer(grpcServer.GRPCServer(), biJobHandler)
	financev1.RegisterErpIntegrationServiceServer(grpcServer.GRPCServer(), erpIntegrationHandler)
	financev1.RegisterErpRuleServiceServer(grpcServer.GRPCServer(), erpRuleHandler)
	financev1.RegisterBiUploadServiceServer(grpcServer.GRPCServer(), biUploadHandler)

	// Start gRPC server
	go func() {
		if err := grpcServer.Start(); err != nil {
			log.Error().Err(err).Msg("gRPC server failed")
		}
	}()

	// Start HTTP gateway with CORS config
	httpServer := httpdelivery.NewServer(&cfg.Server,
		httpdelivery.WithCORS(cfg.CORS.AllowedOrigins, cfg.CORS.MaxAge),
	)
	go func() {
		if err := httpServer.Start(ctx); err != nil {
			log.Warn().Err(err).Msg("HTTP server stopped")
		}
	}()

	// Wait for shutdown signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Info().Msg("Shutting down servers...")

	// Graceful shutdown
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	// Stop HTTP server
	if err := httpServer.Stop(shutdownCtx); err != nil {
		log.Error().Err(err).Msg("HTTP server shutdown error")
	}

	// Stop gRPC server
	grpcServer.Stop()

	log.Info().Msg("Server shutdown complete")
	return nil
}

// setupRabbitMQ creates a RabbitMQ connection and publishers (optional -
// graceful degradation). Returns the job-publisher adapter (oracle sync / RM
// cost), the cost-calc job-trigger publisher (orchestrator hand-off), and a
// close function for graceful shutdown.
func setupRabbitMQ(ctx context.Context, cfg *config.Config) (*rabbitmq.JobPublisherAdapter, *rabbitmq.CostJobPublisher, func()) {
	const connectAttempts = 3

	rmqConn, err := rabbitmq.NewConnectionWithRetry(cfg.RabbitMQ, log.Logger, connectAttempts)
	if err != nil {
		log.Warn().
			Err(err).
			Str("url", rabbitmq.SanitizeURL(cfg.RabbitMQ.URL)).
			Int("attempts", connectAttempts).
			Msg("Failed to connect to RabbitMQ after all attempts; the service will still start, " +
				"but RM cost recalculate/export, cost sheet export, oracle sync trigger and " +
				"multi-product calc scopes will fail until RabbitMQ is reachable and finance is restarted")
		return nil, nil, func() {}
	}

	// Supervise redials on connection loss and swaps the live channel in place,
	// so publishers recover mid-life instead of staying broken for the pod's
	// whole lifetime. Bound to the root ctx: cancelled on shutdown.
	superviseCtx, stopSupervisor := context.WithCancel(ctx)
	go rmqConn.Supervise(superviseCtx)

	publisher := rabbitmq.NewPublisher(rmqConn, log.Logger)
	adapter := rabbitmq.NewJobPublisherAdapter(publisher, log.Logger)

	costPub, costErr := rabbitmq.NewCostJobPublisher(rmqConn, log.Logger)
	if costErr != nil {
		log.Warn().Err(costErr).Msg("Failed to init cost job publisher; multi-product calc scopes will fail")
		costPub = nil
	}

	closeFunc := func() {
		stopSupervisor()
		if closeErr := rmqConn.Close(); closeErr != nil {
			log.Warn().Err(closeErr).Msg("Failed to close RabbitMQ connection")
		}
	}
	return adapter, costPub, closeFunc
}

// biMVRefresherAdapter implements jobapp.MVRefresher using a raw DB connection.
// It calls the bi_refresh_dashboard_mvs() PostgreSQL function which refreshes
// all BI materialized views (mv_bi_metric_g1, mv_bi_metric_g2) concurrently.
type biMVRefresherAdapter struct{ db *postgres.DB }

func (a *biMVRefresherAdapter) RefreshMVs(ctx context.Context) error {
	if _, err := a.db.ExecContext(ctx, "SELECT bi_refresh_dashboard_mvs()"); err != nil {
		return fmt.Errorf("bi_refresh_dashboard_mvs: %w", err)
	}
	return nil
}

// =============================================================================
// Fill-assignment completion adapters
// =============================================================================

// cprCompleterAdapter wraps CostProductRequestHandler to implement
// fillapp.CPRCompleter, allowing the CompletionGateHandler (application layer)
// to trigger the PARAMETER_COMPLETE state transition without importing the
// delivery package (the adapter lives in main.go, which bridges both).
type cprCompleterAdapter struct {
	handler *grpcdelivery.CostProductRequestHandler
}

func (a *cprCompleterAdapter) MarkParameterComplete(ctx context.Context, requestID int64, actor string) (string, string, error) {
	return a.handler.MarkParameterCompleteForGate(ctx, requestID, actor)
}

// completionNotifierAdapter wraps costnotifapp.Emitter to implement
// fillapp.CompletionNotifier for the L100-102 completion chain notifications.
type completionNotifierAdapter struct {
	emitter *costnotifapp.Emitter
}

func (a *completionNotifierAdapter) NotifyFiller(ctx context.Context, taskID int64, recipientUserID, requestNo string) error {
	payload := fmt.Sprintf(`{"taskId":%d,"requestNo":%q}`, taskID, requestNo)
	_, err := a.emitter.Emit(ctx, notifDomain.NewInput{
		RecipientUserID: recipientUserID,
		TriggerType:     notifDomain.TriggerPendingFill,
		Payload:         payload,
	})
	return err
}

func (a *completionNotifierAdapter) NotifyComplete(ctx context.Context, requestID int64, requesterUserID, requestNo string) error {
	payload := fmt.Sprintf(`{"status":"PARAMETER_COMPLETE","requestNo":%q}`, requestNo)
	_, err := a.emitter.Emit(ctx, notifDomain.NewInput{
		RecipientUserID: requesterUserID,
		TriggerType:     notifDomain.TriggerStatusChange,
		RequestID:       requestID,
		Payload:         payload,
	})
	return err
}

// cprNotifEmitterAdapter wraps costnotifapp.Emitter to implement
// costproductrequest.NotificationEmitter, enabling the TransitionHandler to
// send in-app notifications without importing the costnotification package.
type cprNotifEmitterAdapter struct {
	emitter *costnotifapp.Emitter
}

func (a *cprNotifEmitterAdapter) Emit(ctx context.Context, in cprapp.NotificationInput) error {
	_, err := a.emitter.Emit(ctx, notifDomain.NewInput{
		RecipientUserID: in.RecipientUserID,
		TriggerType:     in.TriggerType,
		RequestID:       in.RequestID,
		Payload:         in.Payload,
	})
	return err
}

// cprRequestNoAdapter implements fillapp.RequestNoProvider by delegating to the
// CostProductRequestRepository. Used by SubmitFillHandler to resolve request_no
// for the NotifyApprovalPending notification.
type cprRequestNoAdapter struct {
	repo *postgres.CostProductRequestRepository
}

func (a *cprRequestNoAdapter) GetRequestNo(ctx context.Context, requestID int64) (string, error) {
	req, err := a.repo.GetByID(ctx, requestID)
	if err != nil {
		return "", fmt.Errorf("cprRequestNoAdapter.GetRequestNo: %w", err)
	}
	return req.RequestNo(), nil
}

// setupHRISClient opens the optional HRIS Oracle connection (HD-02). It returns nil when
// ORACLE_HRIS_* is not configured or the connection fails; HRIS ETL jobs then fail gracefully
// through bietl.Router while the service keeps running.
func setupHRISClient(cfg config.OracleConfig) *oracleinfra.Client {
	if !cfg.Configured() {
		log.Info().Msg("Oracle HRIS not configured (ORACLE_HRIS_*); HRIS ETL runner not installed")
		return nil
	}
	client, err := oracleinfra.NewClient(cfg, log.Logger)
	if err != nil {
		log.Warn().Err(err).Msg("Oracle HRIS unavailable; HRIS ETL jobs will fail gracefully")
		return nil
	}
	return client
}
