package main

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseArgs(t *testing.T) {
	o, err := parseArgs([]string{"plan", "--file", "d.csv", "--orion", "o.csv"}, io.Discard)
	require.NoError(t, err)
	assert.Equal(t, "plan", o.mode)

	o, err = parseArgs([]string{"apply", "--plan-file", "p.csv", "--actor", "mbcmp-local", "--limit", "5"}, io.Discard)
	require.NoError(t, err)
	assert.False(t, o.commit, "apply defaults to dry-run")

	o, err = parseArgs([]string{"revert", "--results", "a.csv, b.csv", "--actor", "mbcmp-local"}, io.Discard)
	require.NoError(t, err)
	assert.Equal(t, []string{"a.csv", "b.csv"}, o.results)

	o, err = parseArgs([]string{"spin-adj-clear", "plan"}, io.Discard)
	require.NoError(t, err)
	assert.True(t, o.adj)

	o, err = parseArgs([]string{"dozing-sync", "plan", "--product-sysids", "7, 9", "--spin-ids", "0b3f8a52-6c1e-4a51-9a0e-6c0d6f7b2a11"}, io.Discard)
	require.NoError(t, err)
	assert.True(t, o.dozing)
	assert.Equal(t, []int64{7, 9}, o.dozFilter.ProductIDs)
	assert.Equal(t, []string{"0b3f8a52-6c1e-4a51-9a0e-6c0d6f7b2a11"}, o.dozFilter.SpinIDs)

	o, err = parseArgs([]string{"dozing-sync", "apply", "--plan-file", "p.csv", "--actor", "mbcmp-local"}, io.Discard)
	require.NoError(t, err)
	assert.True(t, o.dozing)
	assert.False(t, o.commit)

	for _, args := range [][]string{
		{"dozing-sync"}, {"dozing-sync", "plan", "--product-sysids", "x"}, {"dozing-sync", "plan", "--spin-ids", "nope"},
		{"spin-adj-clear", "plan", "--product-sysids", "1"}, {"dozing-sync", "revert", "--results", "a", "--actor", "bob"},
		{"spin-adj-clear"}, {"spin-adj-clear", "apply", "--actor", "mbcmp-x"},
		nil, {"nope"}, {"plan"}, {"plan", "--file", "d"}, {"apply", "--actor", "mbcmp-x"},
		{"apply", "--plan-file", "p", "--actor", "bob"}, {"apply", "--plan-file", "p", "--actor", "mbcmp-x", "--limit", "-1"},
		{"revert", "--actor", "mbcmp-x"}, {"revert", "--results", "a"},
	} {
		_, err := parseArgs(args, io.Discard)
		assert.Error(t, err, "%v", args)
	}
}
