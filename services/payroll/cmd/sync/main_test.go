package main

import (
	"strings"
	"testing"
)

func TestDummyRejectedInProduction(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	for name, run := range map[string]func([]string) error{"dummy-period": dummyPeriod, "dummy-janbase": dummyJanBase} {
		err := run([]string{"-dsn", "postgres://invalid.invalid/none", "-from", "202610", "-to", "202611", "-division", "SOLO", "-yymm", "202701"})
		if err == nil || !strings.Contains(err.Error(), "D-68") {
			t.Fatalf("%s: want D-68 rejection in production, got %v", name, err)
		}
	}
}

func TestDummyAllowedInDevelopment(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	// No -dsn/-to/-yymm: the guard passes and the handler stops on its own argument check (no DB needed).
	for name, run := range map[string]func([]string) error{"dummy-period": dummyPeriod, "dummy-janbase": dummyJanBase} {
		err := run([]string{"-dsn", ""})
		if err == nil || strings.Contains(err.Error(), "D-68") {
			t.Fatalf("%s: want argument error (not D-68) in development, got %v", name, err)
		}
	}
}

// T033a review: the env check is a whitelist, so spelling variants of production and unknown values are refused too.
func TestDummyRejectedForEnvVariants(t *testing.T) {
	for _, env := range []string{"Production", "PRODUCTION", "prod", "production ", "prd", "live"} {
		t.Setenv("APP_ENV", env)
		for name, run := range map[string]func([]string) error{"dummy-period": dummyPeriod, "dummy-janbase": dummyJanBase} {
			if err := run([]string{"-dsn", ""}); err == nil || !strings.Contains(err.Error(), "D-68") {
				t.Errorf("APP_ENV=%q %s: want D-68 rejection, got %v", env, name, err)
			}
		}
	}
	for _, env := range []string{"staging", "Staging", "local", "test"} {
		t.Setenv("APP_ENV", env)
		if err := dummyPeriod([]string{"-dsn", ""}); err == nil || strings.Contains(err.Error(), "D-68") {
			t.Errorf("APP_ENV=%q: want argument error (guard passes), got %v", env, err)
		}
	}
}

// T028i2c / D-114 (3): -allow-exceptions only together with count, exact text and -expect-rows.
func TestGlSetupGuardFlags(t *testing.T) {
	const m = "komponen POTONGAN 74 (JAKARTA) tanpa peta sysid di pyr_component_legacy_map"
	cases := []struct {
		name    string
		allow   bool
		count   int
		match   string
		rows    int
		wantErr bool
		wantFn  bool
	}{
		{"tanpa flag", false, 0, "", 1338, false, false},
		{"allow saja", true, 0, "", 1338, true, false},
		{"allow tanpa match", true, 4, "", 1338, true, false},
		{"allow tanpa count", true, 0, m, 1338, true, false},
		{"allow tanpa expect-rows", true, 4, m, 0, true, false},
		{"guard tanpa allow", false, 4, m, 1338, true, false},
		{"lengkap", true, 4, m, 1338, false, true},
	}
	for _, c := range cases {
		fn, err := glSetupGuard(c.allow, c.count, c.match, c.rows)
		if (err != nil) != c.wantErr || (fn != nil) != c.wantFn {
			t.Errorf("%s: err=%v fn=%v", c.name, err, fn != nil)
		}
	}
	fn, _ := glSetupGuard(true, 4, m, 1338)
	if fn([]string{m, m, m, m}) != nil || fn([]string{m, m, m, "akun tidak terurai"}) == nil {
		t.Error("guard lengkap tidak menegakkan pola")
	}
}

// The flag check runs before any DB access: -allow-exceptions alone fails without a reachable DSN.
func TestGlSetupRejectsBareAllowExceptions(t *testing.T) {
	err := glSetup([]string{"-dir", t.TempDir(), "-dsn", "postgres://invalid.invalid/none", "-expect-rows", "1338", "-allow-exceptions"})
	if err == nil || !strings.Contains(err.Error(), "D-114") {
		t.Fatalf("want D-114 refusal, got %v", err)
	}
}
