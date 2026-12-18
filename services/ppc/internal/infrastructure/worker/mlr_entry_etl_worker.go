package worker

import (
	"time"

	"github.com/mutugading/goapps-backend/services/ppc/internal/application/etl"
)

// etlSourceMlrEntry is the metric source label for the MLR entry ETL (PL004).
const etlSourceMlrEntry = "mlr_entry"

// NewMlrEntryETLWorker builds the incremental MLR entry ETL worker. A
// non-positive interval defaults to 15 minutes.
func NewMlrEntryETLWorker(usecase *etl.MlrEntryETL, interval time.Duration) *ProductionETLWorker {
	return NewProductionETLWorker(usecase, interval, etlSourceMlrEntry)
}
