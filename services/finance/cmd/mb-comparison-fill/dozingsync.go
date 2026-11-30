package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strconv"
	"strings"

	"github.com/google/uuid"

	fill "github.com/mutugading/goapps-backend/services/finance/internal/application/mbcomparisonfill"
)

func runDozing(ctx context.Context, o options, pg fill.DozingStore) error {
	switch o.mode {
	case modePlan:
		return runDozingPlan(ctx, o, pg)
	case modeApply:
		return runDozingApply(ctx, o, pg)
	}
	return runDozingRevert(ctx, o, pg)
}

// dozingFilterFor rejects the filter flags outside dozing-sync, else parses them.
func dozingFilterFor(dozing bool, pids, sids string) (fill.DozingFilter, error) {
	if pids == "" && sids == "" {
		return fill.DozingFilter{}, nil
	}
	if !dozing {
		return fill.DozingFilter{}, errors.New("--product-sysids / --spin-ids are dozing-sync only")
	}
	return parseDozingFilter(pids, sids)
}

// parseDozingFilter parses --product-sysids / --spin-ids (comma lists, empty = all).
func parseDozingFilter(pids, sids string) (f fill.DozingFilter, err error) {
	for _, s := range strings.Split(pids, ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		id, perr := strconv.ParseInt(s, 10, 64)
		if perr != nil || id <= 0 {
			return f, fmt.Errorf("--product-sysids: bad sysid %q", s)
		}
		f.ProductIDs = append(f.ProductIDs, id)
	}
	for _, s := range strings.Split(sids, ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if _, perr := uuid.Parse(s); perr != nil {
			return f, fmt.Errorf("--spin-ids: bad uuid %q", s)
		}
		f.SpinIDs = append(f.SpinIDs, s)
	}
	return f, nil
}

func runDozingPlan(ctx context.Context, o options, pg fill.DozingStore) error {
	cand, err := pg.Candidates(ctx, o.dozFilter)
	if err != nil {
		return err
	}
	plan := fill.PlanDozing(cand)
	counts := map[string]int{}
	for _, r := range plan {
		counts[string(r.Decision)+" "+r.Reason]++
	}
	log.Printf("dozing-sync plan: %d products, decisions=%v", len(plan), counts)
	p, err := outPath(o.outDir, "dozing-sync-plan")
	if err != nil {
		return err
	}
	return writeFile(p, func(w io.Writer) error { return fill.WriteDozingPlanCSV(w, plan) })
}

func runDozingApply(ctx context.Context, o options, pg fill.DozingStore) error {
	rows, err := fill.ReadDozingCSV(o.planFile)
	if err != nil {
		return err
	}
	res, aerr := fill.ApplyDozing(ctx, pg, o.actor, rows, o.limit, o.batch, o.commit)
	kind := "dozing-sync-apply-result"
	if !o.commit {
		kind = "dozing-sync-apply-dryrun"
		log.Printf("DRY-RUN: nothing was written (use --commit to write)")
	}
	counts := map[string]int{}
	for _, r := range res {
		counts[r.Result]++
	}
	log.Printf("dozing-sync apply: %v", counts)
	p, perr := outPath(o.outDir, kind)
	if perr == nil {
		perr = writeFile(p, func(w io.Writer) error { return fill.WriteDozingResultCSV(w, res) })
	}
	if aerr == nil && counts[fill.ResultFailed] > 0 {
		aerr = fmt.Errorf("%d row(s) FAILED", counts[fill.ResultFailed])
	}
	return errors.Join(aerr, perr)
}

func runDozingRevert(ctx context.Context, o options, pg fill.DozingStore) error {
	items, err := fill.ReadDozingResultCSVs(o.results)
	if err != nil {
		return err
	}
	res, rerr := fill.RevertDozing(ctx, pg, o.actor, items)
	counts := map[string]int{}
	for _, r := range res {
		counts[r.Result]++
	}
	log.Printf("dozing-sync revert: %v", counts)
	p, perr := outPath(o.outDir, "dozing-sync-revert-result")
	if perr == nil {
		perr = writeFile(p, func(w io.Writer) error { return fill.WriteDozingResultCSV(w, res) })
	}
	if counts[fill.ResultFailed] > 0 {
		rerr = errors.Join(rerr, fmt.Errorf("%d revert item(s) FAILED", counts[fill.ResultFailed]))
	}
	return errors.Join(rerr, perr)
}
