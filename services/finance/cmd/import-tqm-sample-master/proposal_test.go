package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/oracle"
)

func TestProposeCode(t *testing.T) {
	assert.Equal(t, "POM_POM", ProposeCode("Pom-Pom"))
	assert.Equal(t, "2_STRIP_S", ProposeCode(" 2 strip(s) "))
	assert.Equal(t, "", ProposeCode(" -- "))
}

func TestGroupKey(t *testing.T) {
	assert.Equal(t, "POMPOM", groupKey("POMPOM"))
	assert.Equal(t, groupKey("POMPOM"), groupKey("Pom-Pom"))
	assert.Equal(t, groupKey("Strip"), groupKey("STRIPS"))
	assert.Equal(t, "2STRIP", groupKey("2 STRIP(S)"))
	assert.Equal(t, "2STRIP", groupKey("2 Strips"))
	assert.Equal(t, "2S", groupKey("2S"), "S after a digit is kept")
}

func rv(col, cat, raw string, n int64) oracle.TqmRawValue {
	return oracle.TqmRawValue{Source: oracle.TqmFreeTextSource{Table: "MGT_CDM", Column: col, Category: cat}, Raw: raw, Count: n}
}

func TestBuildProposal_MergesToMostUsedSpelling(t *testing.T) {
	rows := BuildProposal([]oracle.TqmRawValue{
		rv("CDM_MGT_TYPE", "SAMPLE_FORM", "Pom-Pom", 3),
		rv("CDM_MGT_TYPE", "SAMPLE_FORM", "POMPOM", 10),
		rv("CDM_MGT_TYPE", "SAMPLE_FORM", "POM-POM", 2),
		rv("CDM_MGT_TYPE", "SAMPLE_FORM", "   ", 99),
		rv("CDM_MGT_TYPE", "SAMPLE_FORM", "", 5),
	})
	require.Len(t, rows, 3, "blank raw values are dropped")
	for _, r := range rows {
		assert.Equal(t, "POMPOM", r.ProposedCode)
		assert.Equal(t, "POMPOM", r.ProposedName, "higher-usage spelling wins")
		assert.Equal(t, "SAMPLE_FORM", r.ProposedCategory)
	}
}

func TestBuildProposal_CategoriesStayApart(t *testing.T) {
	rows := BuildProposal([]oracle.TqmRawValue{
		rv("CDM_MGT_LUSTER", "LUSTER", "Bright", 1),
		rv("CDM_MGT_POLYMER", "POLYMER", "BRIGHT", 5),
	})
	require.Len(t, rows, 2)
	names := map[string]string{}
	for _, r := range rows {
		names[r.ProposedCategory] = r.ProposedName
	}
	assert.Equal(t, "Bright", names["LUSTER"])
	assert.Equal(t, "BRIGHT", names["POLYMER"])
}

func TestWriteProposalCSV_Header(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, WriteProposalCSV(&b, BuildProposal([]oracle.TqmRawValue{rv("CDM_MGT_TYPE", "SAMPLE_FORM", "Strip", 2)})))
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	assert.Equal(t, "source_table,source_column,raw_value,usage_count,proposed_category,proposed_code,proposed_name,approved", lines[0])
	assert.Equal(t, "MGT_CDM,CDM_MGT_TYPE,Strip,2,SAMPLE_FORM,STRIP,Strip,", lines[1])
}

func TestLoadMapping_RefusesUnapproved(t *testing.T) {
	in := "source_table,source_column,raw_value,usage_count,proposed_category,proposed_code,proposed_name,approved\n" +
		"MGT_CDM,CDM_MGT_TYPE,Strip,2,SAMPLE_FORM,STRIP,Strip,Y\n" +
		"MGT_CDM,CDM_MGT_TYPE,Strips,1,SAMPLE_FORM,STRIP,Strip,Y\n" +
		"MGT_CDM,CDM_MGT_TYPE,Odd,1,SAMPLE_FORM,ODD,Odd,N\n" +
		"MGT_CDM,CDM_MGT_TYPE,Blank,1,SAMPLE_FORM,BLANK,Blank,\n"
	ls, skipped, err := ParseApprovedMapping(strings.NewReader(in))
	require.NoError(t, err)
	assert.Equal(t, 2, skipped, "rows with approved != Y are refused")
	require.Len(t, ls, 1, "approved rows sharing (category, code) collapse to one lookup")
	assert.Equal(t, "STRIP", ls[0].Code)

	_, _, err = ParseApprovedMapping(strings.NewReader("a,b\n1,2\n"))
	assert.Error(t, err, "missing columns")

	bad := "source_table,source_column,raw_value,usage_count,proposed_category,proposed_code,proposed_name,approved\n" +
		"T,C,x,1,NOPE,X,X,Y\n"
	_, _, err = ParseApprovedMapping(strings.NewReader(bad))
	assert.Error(t, err, "invalid category")
}
