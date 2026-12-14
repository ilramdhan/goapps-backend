package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/config"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

// counts tallies upsert outcomes for one entity.
type counts struct{ inserted, updated, skipped int }

func (c *counts) add(o tqm.UpsertOutcome) {
	switch o {
	case tqm.OutcomeInserted:
		c.inserted++
	case tqm.OutcomeUpdated:
		c.updated++
	case tqm.OutcomeSkipped:
		c.skipped++
	}
}

func (c counts) String() string {
	return fmt.Sprintf("inserted=%d updated=%d unchanged=%d", c.inserted, c.updated, c.skipped)
}

func openDB() (*postgres.DB, func(), error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, fmt.Errorf("load config: %w", err)
	}
	db, err := postgres.NewConnection(&cfg.Database)
	if err != nil {
		return nil, nil, fmt.Errorf("connect db: %w", err)
	}
	return db, func() {
		if err := db.Close(); err != nil {
			log.Printf("WARN: close database: %v", err)
		}
	}, nil
}

// legacyColor is a color row that passed validation.
type legacyColor struct{ base, code, name string }

// validate returns the clean colors plus the anomaly lists (never silently dropped).
func validateColors(d oracleData) (ok []legacyColor, nonMatching, rejected []string) {
	bases := map[string]bool{}
	for _, b := range d.baseColors {
		bases[b.Code] = true
	}
	seen := map[string]bool{}
	for _, c := range d.colors {
		switch {
		case c.ColorID == "" || c.Name == "":
			rejected = append(rejected, fmt.Sprintf("%q: empty code or name", c.ColorID))
		case !bases[c.BaseColor]:
			rejected = append(rejected, fmt.Sprintf("%s: unknown base color %q", c.ColorID, c.BaseColor))
		case seen[c.ColorID]:
			rejected = append(rejected, fmt.Sprintf("%s: duplicate code", c.ColorID))
		default:
			seen[c.ColorID] = true
			ok = append(ok, legacyColor{c.BaseColor, c.ColorID, c.Name})
			if _, m := tqm.LegacySeq(c.BaseColor, c.ColorID); !m {
				nonMatching = append(nonMatching, fmt.Sprintf("%s (base %s)", c.ColorID, c.BaseColor))
			}
		}
	}
	return ok, nonMatching, rejected
}

// lookupsFrom builds the FB_STATUS / COMMERCIAL_STATUS / CURRENCY lookups.
func lookupsFrom(d oracleData) ([]tqm.Lookup, error) {
	var out []tqm.Lookup
	add := func(cat tqm.Category, code, name string, dp int32, order int32) error {
		if code == "" || len(code) > maxLookupCode || name == "" {
			return fmt.Errorf("%s: bad code/name %q/%q", cat, code, name)
		}
		out = append(out, tqm.Lookup{Category: cat, Code: code, Name: name, SortOrder: order, DecimalPlaces: dp, IsActive: true,
			Audit: tqm.Audit{CreatedBy: actorName}})
		return nil
	}
	for i, s := range d.fbStatuses {
		if err := add(tqm.CategoryFBStatus, ProposeCode(s), s, 0, int32(i+1)); err != nil { //nolint:gosec // tiny list
			return nil, err
		}
	}
	for i, s := range d.commercialize {
		if err := add(tqm.CategoryCommercialStatus, ProposeCode(s), s, 0, int32(i+1)); err != nil { //nolint:gosec // tiny list
			return nil, err
		}
	}
	for _, c := range d.currencies {
		if err := add(tqm.CategoryCurrency, strings.ToUpper(c.Code), c.Name, c.DecimalPlaces, 0); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func runImport(ctx context.Context, o options) error {
	s, closeSrc, err := openSource()
	if err != nil {
		return err
	}
	defer closeSrc()
	d, err := readAll(ctx, s)
	if err != nil {
		return err
	}
	colors, nonMatching, rejected := validateColors(d)
	lookups, err := lookupsFrom(d)
	if err != nil {
		return err
	}
	mode := "DRY-RUN"
	if o.apply {
		mode = "APPLY"
	}
	log.Printf("[%s] oracle: base_colors=%d suppliers=%d colors=%d (valid=%d rejected=%d) fb_status=%d commercialized=%d currencies=%d",
		mode, len(d.baseColors), len(d.suppliers), len(d.colors), len(colors), len(rejected),
		len(d.fbStatuses), len(d.commercialize), len(d.currencies))
	reportAnomalies(nonMatching, rejected)
	if !o.apply {
		log.Printf("dry-run: nothing written (use --apply)")
		return nil
	}
	if len(rejected) > 0 {
		return fmt.Errorf("%d rejected color rows; fix the source or review the list above before --apply", len(rejected))
	}
	db, closeDB, err := openDB()
	if err != nil {
		return err
	}
	defer closeDB()
	return applyAll(ctx, db, d, colors, lookups)
}

func reportAnomalies(nonMatching, rejected []string) {
	log.Printf("legacy color codes not matching ^<base>\\d{3}$: %d (kept verbatim, last_seq unaffected)", len(nonMatching))
	sort.Strings(nonMatching)
	for _, s := range nonMatching {
		log.Printf("  non-matching: %s", s)
	}
	for _, s := range rejected {
		log.Printf("  REJECTED: %s", s)
	}
}

func applyAll(ctx context.Context, db *postgres.DB, d oracleData, colors []legacyColor, lookups []tqm.Lookup) error {
	baseRepo := postgres.NewTqmSampleBaseColorRepository(db)
	var bc, sc, cc, lc counts
	for _, b := range d.baseColors {
		out, err := baseRepo.UpsertByCode(ctx, tqm.BaseColor{Code: b.Code, Name: b.Name, IsActive: true, Audit: tqm.Audit{CreatedBy: actorName}})
		if err != nil {
			return err
		}
		bc.add(out)
	}
	supRepo := postgres.NewTqmSampleSupplierRepository(db)
	for _, s := range d.suppliers {
		out, err := supRepo.UpsertByCode(ctx, tqm.Supplier{Code: s.Code, Name: s.Name, IsActive: true, Audit: tqm.Audit{CreatedBy: actorName}})
		if err != nil {
			return err
		}
		sc.add(out)
	}
	if err := upsertColors(ctx, db, baseRepo, colors, &cc); err != nil {
		return err
	}
	lookupRepo := postgres.NewTqmSampleLookupRepository(db)
	for _, l := range lookups {
		out, err := lookupRepo.UpsertByCode(ctx, l)
		if err != nil {
			return err
		}
		lc.add(out)
	}
	log.Printf("applied: base_colors %s", bc)
	log.Printf("applied: suppliers   %s", sc)
	log.Printf("applied: colors      %s", cc)
	log.Printf("applied: lookups     %s (FB_STATUS, COMMERCIAL_STATUS, CURRENCY)", lc)
	return nil
}

// upsertColors imports all colors in one tx: all or nothing.
func upsertColors(ctx context.Context, db *postgres.DB, baseRepo *postgres.TqmSampleBaseColorRepository, colors []legacyColor, cc *counts) error {
	ids := map[string]int64{}
	return postgres.NewTqmSampleColorRepository(db).InTx(ctx, func(r tqm.ColorRepository) error {
		for _, c := range colors {
			id, ok := ids[c.base]
			if !ok {
				b, err := baseRepo.GetByCode(ctx, c.base)
				if err != nil {
					return fmt.Errorf("base color %q: %w", c.base, err)
				}
				id = b.ID
				ids[c.base] = id
			}
			out, err := r.UpsertLegacy(ctx, id, c.code, c.name, true)
			if err != nil {
				return fmt.Errorf("color %s: %w", c.code, err)
			}
			cc.add(out)
		}
		return nil
	})
}

func runLoadMapping(ctx context.Context, o options) error {
	f, err := os.Open(o.loadMapping) //nolint:gosec // operator-supplied path for a one-shot CLI
	if err != nil {
		return fmt.Errorf("open mapping: %w", err)
	}
	defer func() {
		if cErr := f.Close(); cErr != nil {
			log.Printf("WARN: close mapping: %v", cErr)
		}
	}()
	lookups, skipped, err := ParseApprovedMapping(f)
	if err != nil {
		return err
	}
	log.Printf("mapping: %d lookups approved, %d rows refused (approved != Y)", len(lookups), skipped)
	if !o.apply {
		log.Printf("dry-run: nothing written (use --apply)")
		return nil
	}
	db, closeDB, err := openDB()
	if err != nil {
		return err
	}
	defer closeDB()
	repo := postgres.NewTqmSampleLookupRepository(db)
	var lc counts
	for i, l := range lookups {
		l.SortOrder = int32(i + 1) //nolint:gosec // file-sized list
		out, err := repo.UpsertByCode(ctx, *l)
		if err != nil {
			return err
		}
		lc.add(out)
	}
	log.Printf("applied: lookups %s", lc)
	return nil
}
