package tqmsample

import "fmt"

// DocKind is the tqm_sample_doc_counter kind of a request type.
func DocKind(t Type) string {
	if t == TypeColor {
		return "MGT_PD"
	}
	return "SMA"
}

// tqm_sample_doc_counter kinds of the TQM/NNN/<month>/YYYY numbers (Decision 3),
// each with its own yearly sequence.
const (
	DocKindSupp = "TQM_SUPP" // letter to supplier, issued on send to lab
	DocKindRecv = "TQM_RECV" // lab receipt, issued on complete
	DocKindMkt  = "TQM_MKT"  // COLOR result sent to marketing
)

var romanMonths = [...]string{"", "I", "II", "III", "IV", "V", "VI", "VII", "VIII", "IX", "X", "XI", "XII"}

// FormatTqmNo renders a TQM document number: TQM/007/XII/2026. month is 1..12;
// the sequence is zero-padded to 3 digits and grows past 999.
func FormatTqmNo(seq, month, year int) string {
	return fmt.Sprintf("TQM/%03d/%s/%d", seq, romanMonths[month], year)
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
