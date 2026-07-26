package backtest_test

import (
	"testing"
	"time"

	"github.com/trogers1052/break-glass/internal/backtest"
	"github.com/trogers1052/break-glass/internal/policy"
)

func TestBacktest_CatchesMajorBearsWithoutCryingWolf(t *testing.T) {
	p, err := policy.Load("../../config/policy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	res, err := backtest.LoadAndRun("testdata/weekly_signals.csv", p)
	if err != nil {
		t.Fatal(err)
	}

	if res.Weeks < 1000 {
		t.Fatalf("expected the full weekly series, got %d weeks", res.Weeks)
	}
	t.Logf("\n%s", res.Report())

	// 1) Frequency budget: ~2-4 defensive episodes per decade (allow slack).
	if epd := res.EpisodesPerDecade(); epd < 1 || epd > 8 {
		t.Errorf("episodes/decade = %.1f, want within [1,8] (budget ~2-4)", epd)
	}

	// 2) Must have gone defensive during the 2008 and 2020 bears.
	for _, w := range []struct{ from, to string }{
		{"2008-06-01", "2009-06-01"},
		{"2020-02-01", "2020-06-01"},
	} {
		if !defensiveDuring(res, w.from, w.to) {
			t.Errorf("expected a RED/BLACK episode overlapping %s..%s", w.from, w.to)
		}
	}

	// 3) The ladder must reduce max drawdown vs buy & hold — the whole point.
	if res.LadderMaxDD >= res.BuyHoldMaxDD {
		t.Errorf("ladder max DD %.1f%% should be < buy&hold %.1f%%",
			res.LadderMaxDD*100, res.BuyHoldMaxDD*100)
	}
}

func defensiveDuring(res backtest.Result, from, to string) bool {
	f, _ := time.Parse("2006-01-02", from)
	tt, _ := time.Parse("2006-01-02", to)
	for _, e := range res.Episodes {
		exit := e.Exit
		if exit.IsZero() {
			exit = res.End
		}
		if e.Enter.Before(tt) && exit.After(f) { // interval overlap
			return true
		}
	}
	return false
}
