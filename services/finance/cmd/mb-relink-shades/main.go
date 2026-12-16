// Command mb-relink-shades bulk-relinks MB_SP_CODE spin pointers (auto-relink rule D1).
//
//	mb-relink-shades plan   --out-dir DIR [--shades A,B]
//	mb-relink-shades apply  --plan-file F --actor NAME [--limit N] [--commit] [--out-dir DIR]
//	mb-relink-shades revert --results F[,F2] --actor NAME [--commit] [--out-dir DIR]
//
// apply/revert are DRY-RUN unless --commit is given. See README.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbsourceautofill"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbsource"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/config"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

const (
	modePlan   = "plan"
	modeApply  = "apply"
	modeRevert = "revert"
)

type options struct {
	mode, outDir, planFile, actor string
	results                       []string
	shades                        []string
	limit                         int
	commit                        bool
}

func parseArgs(args []string, usage io.Writer) (o options, err error) {
	if len(args) == 0 {
		return o, errors.New("mode required: plan | apply | revert")
	}
	o.mode = args[0]
	fs := flag.NewFlagSet("mb-relink-shades "+o.mode, flag.ContinueOnError)
	fs.SetOutput(usage)
	var shades, results string
	fs.StringVar(&o.outDir, "out-dir", ".", "output directory")
	switch o.mode {
	case modePlan:
		fs.StringVar(&shades, "shades", "", "only these shades (comma list); default all eligible")
	case modeApply:
		fs.StringVar(&o.planFile, "plan-file", "", "reviewed plan CSV")
		fs.StringVar(&o.actor, "actor", "", "actor, e.g. relink-<env>")
		fs.IntVar(&o.limit, "limit", 0, "apply at most N RELINK rows (0 = all)")
		fs.BoolVar(&o.commit, "commit", false, "really write (default: dry-run)")
	case modeRevert:
		fs.StringVar(&results, "results", "", "apply result CSV(s), comma separated")
		fs.StringVar(&o.actor, "actor", "", "actor, e.g. relink-<env>")
		fs.BoolVar(&o.commit, "commit", false, "really write (default: dry-run)")
	default:
		return o, fmt.Errorf("unknown mode %q (plan | apply | revert)", o.mode)
	}
	if err := fs.Parse(args[1:]); err != nil {
		return o, err
	}
	o.shades, o.results = splitList(shades), splitList(results)
	switch {
	case o.mode == modeApply && (o.planFile == "" || o.actor == ""):
		return o, errors.New("apply needs --plan-file and --actor")
	case o.mode == modeRevert && (len(o.results) == 0 || o.actor == ""):
		return o, errors.New("revert needs --results and --actor")
	}
	return o, nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func main() {
	o, err := parseArgs(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		log.Fatalf("mb-relink-shades: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err = run(ctx, o)
	stop()
	if err != nil {
		log.Fatalf("mb-relink-shades: %v", err)
	}
}

func run(ctx context.Context, o options) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	db, err := postgres.NewConnection(&cfg.Database)
	if err != nil {
		return fmt.Errorf("connect db: %w", err)
	}
	defer func() {
		if cerr := db.Close(); cerr != nil {
			log.Printf("WARN: close db: %v", cerr)
		}
	}()
	st := postgres.NewMBSourceAutoFillStore(db)
	// Same resolver chain as cmd/server/main.go.
	spins := postgres.NewMBSpinRepository(db)
	params := postgres.NewParameterRepository(db)
	rs := mbsource.NewResolver(
		mbsource.NewMBSpinFgProvider(postgres.NewFgCandidateReader(db), spins, params),
		mbsource.NewMBSpinProvider(spins, params),
		mbsource.NewSuperbaProvider(postgres.NewSuperbaCostSpRepository(db)),
	)
	switch o.mode {
	case modePlan:
		return runPlan(ctx, o, st, rs)
	case modeApply:
		svc := mbsourceautofill.New(st, rs, params)
		return runApply(ctx, o, st, rs, svc.LoadParamSet)
	}
	return runRevert(ctx, o, st)
}

func runPlan(ctx context.Context, o options, st store, rs resolver) error {
	rows, err := buildPlan(ctx, st, rs, o.shades)
	if err != nil {
		return err
	}
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.Action]++
	}
	log.Printf("plan: %d rows %v", len(rows), counts)
	return writeOut(o.outDir, "plan", func(w io.Writer) error { return writePlanCSV(w, rows) })
}

func runApply(ctx context.Context, o options, st store, rs resolver, loadPS func(context.Context) (mbsourceautofill.ParamSet, error)) error {
	f, err := os.Open(o.planFile) // #nosec G304 -- operator-supplied path
	if err != nil {
		return err
	}
	rows, err := readPlanCSV(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	res, err := applyPlan(ctx, st, rs, loadPS, rows, o.actor, o.limit, o.commit)
	if err != nil {
		return err
	}
	kind := "apply-result"
	if !o.commit {
		kind = "apply-dryrun"
		log.Printf("DRY-RUN: nothing was written (use --commit to write)")
	}
	return finish(o, kind, res)
}

func runRevert(ctx context.Context, o options, st store) error {
	var all []resultRow
	for _, p := range o.results {
		f, err := os.Open(p) // #nosec G304 -- operator-supplied path
		if err != nil {
			return err
		}
		rows, err := readResultCSV(f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		all = append(all, rows...)
	}
	res := revertResults(ctx, st, all, o.actor, o.commit)
	if !o.commit {
		log.Printf("DRY-RUN: nothing was written (use --commit to write)")
	}
	return finish(o, "revert-result", res)
}

func finish(o options, kind string, res []resultRow) error {
	counts := map[string]int{}
	for _, r := range res {
		counts[r.Status]++
	}
	log.Printf("%s: %v", kind, counts)
	err := writeOut(o.outDir, kind, func(w io.Writer) error { return writeResultCSV(w, res) })
	if err == nil && counts[stFailed] > 0 {
		err = fmt.Errorf("%d row(s) FAILED", counts[stFailed])
	}
	return err
}

func writeOut(dir, kind string, fn func(io.Writer) error) (err error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	p := filepath.Join(dir, fmt.Sprintf("mb-relink-shades-%s-%s.csv", kind, time.Now().Format("20060102-150405")))
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // #nosec G304 -- operator path
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	log.Printf("wrote %s", p)
	return fn(f)
}
