package main

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/oracle"
)

const (
	maxLookupCode = 30  // tqm_sample_lookup.code VARCHAR(30)
	maxLookupName = 100 // tqm_sample_lookup.name VARCHAR(100)
	approvedYes   = "Y"
)

var proposalHeader = []string{"source_table", "source_column", "raw_value", "usage_count", "proposed_category", "proposed_code", "proposed_name", "approved"}

// ProposalRow is one raw legacy value with the lookup TQM is asked to approve for it.
type ProposalRow struct {
	SourceTable, SourceColumn, RawValue string
	UsageCount                          int64
	ProposedCategory                    string
	ProposedCode, ProposedName          string
	Approved                            string // left empty for TQM to fill (Y/N)
}

// ProposeCode upper-cases raw, maps runs of non-alphanumerics to "_" and trims "_".
func ProposeCode(raw string) string {
	var b strings.Builder
	sep := false
	for _, r := range strings.ToUpper(raw) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			if sep && b.Len() > 0 {
				b.WriteByte('_')
			}
			sep = false
			b.WriteRune(r)
			continue
		}
		sep = true
	}
	return b.String()
}

// groupKey collapses spelling variants (L6): ProposeCode without "_", then one trailing
// "S" dropped when it follows a letter other than S ("STRIPS" -> "STRIP", "2S" and "BRASS" stay).
func groupKey(raw string) string {
	k := strings.ReplaceAll(ProposeCode(raw), "_", "")
	n := len(k)
	if n >= 2 && k[n-1] == 'S' && k[n-2] >= 'A' && k[n-2] <= 'Z' && k[n-2] != 'S' {
		k = k[:n-1]
	}
	return k
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

type gkey struct{ category, key string }

// bestSpellings returns, per (category, groupKey), the most-used spelling (ties: alphabetical).
func bestSpellings(raw []oracle.TqmRawValue) map[gkey]string {
	counts := map[gkey]map[string]int64{}
	for _, r := range raw {
		text := strings.TrimSpace(r.Raw)
		k := groupKey(text)
		if k == "" {
			continue
		}
		g := gkey{r.Source.Category, k}
		if counts[g] == nil {
			counts[g] = map[string]int64{}
		}
		counts[g][text] += r.Count
	}
	best := map[gkey]string{}
	for g, m := range counts {
		var bt string
		var bc int64
		for t, c := range m {
			if c > bc || (c == bc && t < bt) {
				bt, bc = t, c
			}
		}
		best[g] = bt
	}
	return best
}

func sortProposal(rows []ProposalRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch {
		case a.ProposedCategory != b.ProposedCategory:
			return a.ProposedCategory < b.ProposedCategory
		case a.ProposedCode != b.ProposedCode:
			return a.ProposedCode < b.ProposedCode
		case a.UsageCount != b.UsageCount:
			return a.UsageCount > b.UsageCount
		}
		return a.RawValue < b.RawValue
	})
}

// BuildProposal groups raw values per category by groupKey; every row of a group shares the
// code and name of its most-used spelling. Blank raw values are dropped.
func BuildProposal(raw []oracle.TqmRawValue) []ProposalRow {
	best := bestSpellings(raw)
	var rows []ProposalRow
	for _, r := range raw {
		k := groupKey(strings.TrimSpace(r.Raw))
		if k == "" {
			continue
		}
		name := best[gkey{r.Source.Category, k}]
		rows = append(rows, ProposalRow{
			SourceTable: r.Source.Table, SourceColumn: r.Source.Column, RawValue: r.Raw, UsageCount: r.Count,
			ProposedCategory: r.Source.Category,
			ProposedCode:     truncate(ProposeCode(name), maxLookupCode), ProposedName: truncate(name, maxLookupName),
		})
	}
	sortProposal(rows)
	return rows
}

// WriteProposalCSV writes the proposal in the documented column order.
func WriteProposalCSV(w io.Writer, rows []ProposalRow) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(proposalHeader); err != nil {
		return err
	}
	for _, r := range rows {
		if err := cw.Write([]string{r.SourceTable, r.SourceColumn, r.RawValue, strconv.FormatInt(r.UsageCount, 10),
			r.ProposedCategory, r.ProposedCode, r.ProposedName, r.Approved}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// mappingColumns reads the header and returns column name -> index.
func mappingColumns(cr *csv.Reader) (map[string]int, error) {
	head, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}
	idx := map[string]int{}
	for i, h := range head {
		idx[strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))] = i
	}
	for _, c := range proposalHeader {
		if _, ok := idx[c]; !ok {
			return nil, fmt.Errorf("missing column %q", c)
		}
	}
	return idx, nil
}

func lookupFromRecord(idx map[string]int, rec []string) (*tqm.Lookup, error) {
	get := func(c string) string {
		if i := idx[c]; i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	l, err := tqm.NewLookup(get("proposed_category"), get("proposed_code"), get("proposed_name"), 0, actorName)
	if err != nil {
		return nil, err
	}
	if len(l.Code) > maxLookupCode || len([]rune(l.Name)) > maxLookupName {
		return nil, errors.New("code/name too long")
	}
	return l, nil
}

// ParseApprovedMapping reads a TQM-reviewed proposal CSV. Rows whose approved column is not
// "Y" are refused (counted in skipped). Approved rows sharing (category, code) collapse to one lookup.
func ParseApprovedMapping(r io.Reader) (lookups []*tqm.Lookup, skipped int, err error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	idx, err := mappingColumns(cr)
	if err != nil {
		return nil, 0, err
	}
	seen := map[string]bool{}
	for line := 2; ; line++ {
		rec, rerr := cr.Read()
		if errors.Is(rerr, io.EOF) {
			return lookups, skipped, nil
		}
		if rerr != nil {
			return nil, 0, fmt.Errorf("line %d: %w", line, rerr)
		}
		if i := idx["approved"]; i >= len(rec) || strings.TrimSpace(rec[i]) != approvedYes {
			skipped++
			continue
		}
		l, lerr := lookupFromRecord(idx, rec)
		if lerr != nil {
			return nil, 0, fmt.Errorf("line %d: %w", line, lerr)
		}
		if k := string(l.Category) + "/" + l.Code; !seen[k] {
			seen[k] = true
			lookups = append(lookups, l)
		}
	}
}
