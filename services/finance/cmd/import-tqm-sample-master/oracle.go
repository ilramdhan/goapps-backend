package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/rs/zerolog"

	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/config"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/oracle"
)

// oracleData is everything read from Oracle for one run.
type oracleData struct {
	colors        []oracle.TqmColorRow
	baseColors    []oracle.TqmCodeName
	suppliers     []oracle.TqmCodeName
	fbStatuses    []string
	commercialize []string
	currencies    []oracle.TqmCurrencyRow
}

func openSource() (*oracle.TqmSampleMasterSource, func(), error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, fmt.Errorf("load config: %w", err)
	}
	if !cfg.Oracle.Configured() {
		return nil, nil, fmt.Errorf("oracle is not configured (ORACLE_HOST/SERVICE/USER/PASSWORD)")
	}
	c, err := oracle.NewClient(cfg.Oracle, zerolog.New(os.Stderr).Level(zerolog.WarnLevel))
	if err != nil {
		return nil, nil, fmt.Errorf("connect oracle: %w", err)
	}
	return oracle.NewTqmSampleMasterSource(c.ReadOnly()), func() {
		if err := c.Close(); err != nil {
			log.Printf("WARN: close oracle: %v", err)
		}
	}, nil
}

func readAll(ctx context.Context, s *oracle.TqmSampleMasterSource) (d oracleData, err error) {
	if d.baseColors, err = s.BaseColors(ctx); err != nil {
		return d, err
	}
	if d.colors, err = s.Colors(ctx); err != nil {
		return d, err
	}
	if d.suppliers, err = s.Suppliers(ctx); err != nil {
		return d, err
	}
	if d.fbStatuses, err = s.FBStatuses(ctx); err != nil {
		return d, err
	}
	if d.commercialize, err = s.Commercialized(ctx); err != nil {
		return d, err
	}
	d.currencies, err = s.Currencies(ctx)
	return d, err
}

func runProposal(ctx context.Context, o options) error {
	s, closeFn, err := openSource()
	if err != nil {
		return err
	}
	defer closeFn()
	var raw []oracle.TqmRawValue
	for _, src := range oracle.TqmFreeTextSources {
		vals, err := s.FreeText(ctx, src)
		if err != nil {
			return err
		}
		raw = append(raw, vals...)
	}
	rows := BuildProposal(raw)
	f, err := os.Create(o.proposalCSV) //nolint:gosec // operator-supplied output path for a one-shot CLI
	if err != nil {
		return fmt.Errorf("create %s: %w", o.proposalCSV, err)
	}
	if err := WriteProposalCSV(f, rows); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Close(); err != nil {
		return err
	}
	printProposalStats(rows)
	log.Printf("wrote %s", o.proposalCSV)
	return nil
}

func printProposalStats(rows []ProposalRow) {
	codes := map[string]map[string]bool{}
	raws := map[string]int{}
	for _, r := range rows {
		if codes[r.ProposedCategory] == nil {
			codes[r.ProposedCategory] = map[string]bool{}
		}
		codes[r.ProposedCategory][r.ProposedCode] = true
		raws[r.ProposedCategory]++
	}
	log.Printf("proposal: %d rows", len(rows))
	for cat, m := range codes {
		log.Printf("  %-14s rows=%d distinct_codes=%d", cat, raws[cat], len(m))
	}
}
