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

func TestFormatTqmNo(t *testing.T) {
	cases := []struct {
		seq, month, year int
		want             string
	}{
		{7, 12, 2026, "TQM/007/XII/2026"},
		{1000, 4, 2027, "TQM/1000/IV/2027"},
		{1, 1, 2027, "TQM/001/I/2027"},
		{12, 9, 2026, "TQM/012/IX/2026"},
	}
	for _, c := range cases {
		if got := FormatTqmNo(c.seq, c.month, c.year); got != c.want {
			t.Errorf("FormatTqmNo(%d,%d,%d)=%q, want %q", c.seq, c.month, c.year, got, c.want)
		}
	}
	if DocKindSupp != "TQM_SUPP" || DocKindRecv != "TQM_RECV" || DocKindMkt != "TQM_MKT" {
		t.Error("TQM doc kinds must match chk_tqm_sample_doc_counter_kind")
	}
}
