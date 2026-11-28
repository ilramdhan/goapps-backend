package mbhead

import (
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func i64(v int64) *int64 { return &v }

func TestPick(t *testing.T) {
	tests := []struct {
		name  string
		cands []Cand
		pc    PickCtx
		want  int
		err   error
	}{
		{"none", nil, PickCtx{}, -1, ErrNotFound},
		{"single inactive is returned", []Cand{{}}, PickCtx{}, 0, nil},
		{"FG context wins over active", []Cand{{FGProductID: i64(7)}, {Active: true}}, PickCtx{FGProductID: i64(7)}, 0, nil},
		{"FG ambiguous falls to active", []Cand{{FGProductID: i64(7)}, {FGProductID: i64(7), Active: true}}, PickCtx{FGProductID: i64(7)}, 1, nil},
		{"shade match", []Cand{{ShadeCode: "A", ShadeName: "x"}, {ShadeCode: "B", ShadeName: "x"}}, PickCtx{ShadeCode: "b", ShadeName: "X"}, 1, nil},
		{"shade ambiguous falls to active", []Cand{{ShadeCode: "A", Active: true}, {ShadeCode: "A"}}, PickCtx{ShadeCode: "A"}, 0, nil},
		{"single active", []Cand{{}, {Active: true}}, PickCtx{}, 1, nil},
		{"two actives ambiguous", []Cand{{Active: true}, {Active: true}}, PickCtx{}, -1, ErrMBCostingAmbiguous},
		{"no active ambiguous", []Cand{{}, {}}, PickCtx{}, -1, ErrMBCostingAmbiguous},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Pick(tc.cands, tc.pc)
			if !errors.Is(err, tc.err) || got != tc.want {
				t.Fatalf("got (%d,%v) want (%d,%v)", got, err, tc.want, tc.err)
			}
		})
	}
}

// TestPick_RealPairs replays the 13 real ambiguous pairs (prod = stg, 2026-11-29).
func TestPick_RealPairs(t *testing.T) {
	raw, err := os.ReadFile("testdata/real_pairs.txt")
	if err != nil {
		t.Fatal("fixture missing: ", err)
	}
	row := regexp.MustCompile(`^\s*(.+?)\s+\|\s+[0-9a-f-]{36}\s+\|\s*(.*?)\s*\|\s*(.*?)\s*\|\s*(\d*)\s*\|\s*\d+\s*\|\s*([tf])\s*\|`)
	pairs := map[string][]Cand{}
	for _, l := range strings.Split(string(raw), "\n") {
		m := row.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		c := Cand{ShadeCode: m[2], ShadeName: m[3], Active: m[5] == "t"}
		if m[4] != "" {
			v, _ := strconv.ParseInt(m[4], 10, 64)
			c.FGProductID = &v
		}
		pairs[m[1]] = append(pairs[m[1]], c)
	}
	if len(pairs) != 13 {
		t.Fatalf("want 13 pairs, parsed %d", len(pairs))
	}
	two := []Cand{{Active: true}, {Active: true}}
	if _, err := Pick(two, PickCtx{}); !errors.Is(err, ErrMBCostingAmbiguous) {
		t.Fatal("two actives must be ambiguous")
	}
	for name, p := range pairs {
		i, err := Pick(p, PickCtx{})
		if err != nil || !p[i].Active {
			t.Errorf("%s: active rule got (%d,%v)", name, i, err)
		}
		for j, c := range p {
			if c.FGProductID == nil {
				continue
			}
			if i, err := Pick(p, PickCtx{FGProductID: c.FGProductID}); err != nil || i != j {
				t.Errorf("%s: FG ctx got (%d,%v) want %d", name, i, err, j)
			}
		}
	}
}
