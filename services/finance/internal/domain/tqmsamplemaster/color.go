package tqmsamplemaster

import (
	"fmt"
	"strconv"
	"strings"
)

// MaxColorSeq is the highest sequence a base color can issue.
const MaxColorSeq = 999

// FormatColorCode returns baseCode + 3-digit sequence (legacy TQMCDM05).
func FormatColorCode(baseCode string, seq int) (string, error) {
	if seq < 1 || seq > MaxColorSeq {
		return "", ErrColorSeqExhausted
	}
	return baseCode + fmt.Sprintf("%03d", seq), nil
}

// LegacySeq extracts the sequence from a code of the form <base>\d{3}; ok is
// false when the code does not match (such codes never move last_seq).
func LegacySeq(baseCode, code string) (int, bool) {
	rest, found := strings.CutPrefix(code, baseCode)
	if !found || len(rest) != 3 {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 1 || rest[0] == '+' || rest[0] == '-' {
		return 0, false
	}
	return n, true
}

// BaseColor is a color family; its code prefixes generated color codes.
type BaseColor struct {
	ID       int64
	Code     string
	Name     string
	LastSeq  int32
	IsActive bool
	Audit
}

// Color is one row of the color master.
type Color struct {
	ID            int64
	BaseColorID   int64
	BaseColorCode string
	BaseColorName string
	ColorCode     string
	Name          string
	IsActive      bool
	Audit
}

// Supplier is a lab trial partner.
type Supplier struct {
	ID         int64
	Code       string
	Name       string
	IsInternal bool
	IsActive   bool
	Audit
}
