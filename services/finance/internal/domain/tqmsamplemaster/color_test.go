package tqmsamplemaster

import (
	"errors"
	"testing"
)

func TestFormatColorCode(t *testing.T) {
	tests := []struct {
		base string
		seq  int
		want string
		err  error
	}{
		{"1", 1, "1001", nil},
		{"1", 42, "1042", nil},
		{"RED", 999, "RED999", nil},
		{"1", 1000, "", ErrColorSeqExhausted},
		{"1", 0, "", ErrColorSeqExhausted},
	}
	for _, tc := range tests {
		got, err := FormatColorCode(tc.base, tc.seq)
		if !errors.Is(err, tc.err) || got != tc.want {
			t.Errorf("FormatColorCode(%q,%d) = %q,%v; want %q,%v", tc.base, tc.seq, got, err, tc.want, tc.err)
		}
	}
}

func TestLegacySeq(t *testing.T) {
	tests := []struct {
		base, code string
		want       int
		ok         bool
	}{
		{"1", "1057", 57, true},
		{"1", "1X", 0, false},
		{"1", "10057", 0, false},
		{"1", "1000", 0, false},
		{"R.D", "R.D010", 10, true},
		{"R.D", "RxD010", 0, false},
	}
	for _, tc := range tests {
		got, ok := LegacySeq(tc.base, tc.code)
		if got != tc.want || ok != tc.ok {
			t.Errorf("LegacySeq(%q,%q) = %d,%v; want %d,%v", tc.base, tc.code, got, ok, tc.want, tc.ok)
		}
	}
}
