package etl

import (
	"errors"
	"strings"
	"testing"
)

const p74 = "komponen POTONGAN 74 (JAKARTA) tanpa peta sysid di pyr_component_legacy_map"

func excs(msgs ...string) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = TableGlSetup + " baris " + string(rune('2'+i)) + "0: " + m
	}
	return out
}

// T028i2c / D-114 (3a): only exactly N exceptions with exactly the approved text pass.
func TestGlSetupExceptionGuard(t *testing.T) {
	g := ExceptionGuard{Count: 4, Message: p74}
	cases := []struct {
		name string
		g    ExceptionGuard
		in   []string
		ok   bool
	}{
		{"tepat 4 P74", g, excs(p74, p74, p74, p74), true},
		{"3 P74", g, excs(p74, p74, p74), false},
		{"5 P74", g, excs(p74, p74, p74, p74, p74), false},
		{"4 dengan 1 akun kosong", g, excs(p74, p74, p74, "akun tidak terurai (MPS_AKUN=\"\", MPS_MAIN=\"\")"), false},
		{"P74 SOLO", g, excs(p74, p74, p74, strings.Replace(p74, "JAKARTA", "SOLO", 1)), false},
		{"tunjangan 74", g, excs(p74, p74, p74, strings.Replace(p74, "POTONGAN", "TUNJANGAN", 1)), false},
		{"teks lebih panjang (substring)", g, excs(p74, p74, p74, p74+" x"), false},
		{"tanpa prefix baris", g, []string{p74, p74, p74, p74}, true},
		{"0 exception (cabang b dengan flag)", g, nil, false},
		{"guard kosong", ExceptionGuard{}, excs(p74), false},
		{"guard tanpa pesan", ExceptionGuard{Count: 1, Message: " "}, excs(" "), false},
	}
	for _, c := range cases {
		err := c.g.Check(c.in)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v, mau ok=%v", c.name, err, c.ok)
		}
	}
}

func TestGlSetupAcceptExceptions(t *testing.T) {
	if err := acceptGlExceptions(nil, nil); err != nil {
		t.Fatalf("tanpa exception harus lolos: %v", err)
	}
	if err := acceptGlExceptions(excs(p74), nil); !errors.Is(err, ErrGlSetupExceptions) {
		t.Fatalf("exception tanpa guard harus ErrGlSetupExceptions, got %v", err)
	}
	g := ExceptionGuard{Count: 1, Message: p74}.Check
	if err := acceptGlExceptions(excs(p74), g); err != nil {
		t.Fatalf("exception cocok guard harus lolos: %v", err)
	}
	if err := acceptGlExceptions(nil, g); !errors.Is(err, ErrGlSetupExceptions) {
		t.Fatalf("guard dengan 0 exception (cabang b) harus ditolak, got %v", err)
	}
	if err := acceptGlExceptions(excs("akun tidak terurai"), g); !errors.Is(err, ErrGlSetupExceptions) {
		t.Fatalf("exception lain harus ErrGlSetupExceptions, got %v", err)
	}
}
