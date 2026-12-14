package tqmsample

import "fmt"

// DocKind is the tqm_sample_doc_counter kind of a request type.
func DocKind(t Type) string {
	if t == TypeColor {
		return "MGT_PD"
	}
	return "SMA"
}

// FormatRequestNo renders a request number (K5): MGT-PD-007/2026, SMA-1000/2026.
// The sequence is zero-padded to 3 digits and grows past 999.
func FormatRequestNo(t Type, seq, year int) string {
	prefix := "SMA"
	if t == TypeColor {
		prefix = "MGT-PD"
	}
	return fmt.Sprintf("%s-%03d/%d", prefix, seq, year)
}
