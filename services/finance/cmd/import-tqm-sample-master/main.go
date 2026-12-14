// Command import-tqm-sample-master imports TQM master data from Oracle (SELECT only) into the
// finance DB (tqm_sample_*), and writes the lookup proposal CSV for TQM to approve (Q011).
//
//	(no flag)               dry-run: read Oracle, print counts and anomalies, write nothing
//	--apply                 upsert base colors, suppliers, colors (one tx), FB status, commercialized, currencies
//	--proposal-csv FILE     profile the free-text columns and write the proposal CSV (Oracle only)
//	--load-mapping FILE     load the TQM-approved CSV into tqm_sample_lookup (dry-run unless --apply)
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func main() {
	o, err := parseFlagsTo(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		log.Fatalf("%s: %v", cmdName, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err = run(ctx, o)
	stop()
	if err != nil {
		log.Fatalf("%s: %v", cmdName, err)
	}
}

func run(ctx context.Context, o options) error {
	switch {
	case o.loadMapping != "":
		return runLoadMapping(ctx, o)
	case o.proposalCSV != "":
		return runProposal(ctx, o)
	}
	return runImport(ctx, o)
}
