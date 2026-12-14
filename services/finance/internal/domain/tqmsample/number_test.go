package tqmsample

import "testing"

func TestFormatRequestNo(t *testing.T) {
	cases := []struct {
		t    Type
		seq  int
		year int
		want string
	}{
		{TypeColor, 7, 2026, "MGT-PD-007/2026"},
		{TypeSample, 1000, 2026, "SMA-1000/2026"},
		{TypeSample, 1, 2027, "SMA-001/2027"},
	}
	for _, c := range cases {
		if got := FormatRequestNo(c.t, c.seq, c.year); got != c.want {
			t.Errorf("FormatRequestNo(%s,%d,%d)=%q, want %q", c.t, c.seq, c.year, got, c.want)
		}
	}
	if DocKind(TypeColor) != "MGT_PD" || DocKind(TypeSample) != "SMA" {
		t.Errorf("DocKind: %q %q", DocKind(TypeColor), DocKind(TypeSample))
	}
}
