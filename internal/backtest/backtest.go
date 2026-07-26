// Package backtest replays the break-glass evaluator over historical weekly
// signals and measures whether the policy would have caught the major bears
// (frequency + drawdown avoided) without crying wolf.
//
// It reuses the exact evaluator.Evaluate the live service runs, so the backtest
// can never diverge from production. Classification of raw series into policy
// levels mirrors context-service's thresholds (VIX / curve / term structure);
// credit uses Moody's Baa−10Y as a long-history proxy for the HY OAS the live
// service consumes (FRED's ICE BofA history is licensing-restricted). Breadth
// and capital-temperature are omitted — they are not required for RED/BLACK.
package backtest

import (
	"encoding/csv"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/trogers1052/break-glass/internal/evaluator"
	"github.com/trogers1052/break-glass/internal/policy"
)

// equityByAllocation is the approximate equity-beta of each ladder (from the
// break-glass spec). The defensive sleeve is modelled as cash (0% return) — a
// conservative assumption, since bonds returned positively in 2008/2020.
var equityByAllocation = map[string]float64{
	"green": 0.78,
	"red_1": 0.49,
	"red_2": 0.25,
}

// Row is one weekly historical observation.
type Row struct {
	Date                             time.Time
	Close, SMA50, SMA200             float64
	VIX, VIX3M, T10Y2Y, Sahm, BAA10Y float64
	HasVIX3M                         bool
}

// Transition records a state change.
type Transition struct {
	Date     time.Time
	From, To string
}

// Episode is one defensive spell (entry into RED/BLACK until return to GREEN).
type Episode struct {
	Enter, Exit time.Time
	Peak        string // deepest state reached (RED or BLACK)
}

// Result is the outcome of a backtest run.
type Result struct {
	Weeks         int
	Start, End    time.Time
	Transitions   []Transition
	Episodes      []Episode
	BuyHoldReturn float64
	LadderReturn  float64
	BuyHoldMaxDD  float64
	LadderMaxDD   float64
}

// EpisodesPerDecade normalises the defensive-spell count to a per-decade rate.
func (r Result) EpisodesPerDecade() float64 {
	years := r.End.Sub(r.Start).Hours() / 24 / 365.25
	if years <= 0 {
		return 0
	}
	return float64(len(r.Episodes)) / years * 10
}

// LoadCSV reads the weekly signals CSV produced by cmd/gen-backtest-data.
func LoadCSV(path string) ([]Row, error) {
	fp, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fp.Close()

	r := csv.NewReader(fp)
	recs, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	var rows []Row
	for i, rec := range recs {
		if i == 0 || len(rec) < 9 {
			continue // header / short
		}
		d, err := time.Parse("2006-01-02", rec[0])
		if err != nil {
			return nil, fmt.Errorf("row %d date: %w", i, err)
		}
		row := Row{
			Date:   d,
			Close:  mustF(rec[1]),
			SMA50:  mustF(rec[2]),
			SMA200: mustF(rec[3]),
			VIX:    mustF(rec[4]),
			T10Y2Y: mustF(rec[6]),
			Sahm:   mustF(rec[7]),
			BAA10Y: mustF(rec[8]),
		}
		if strings.TrimSpace(rec[5]) != "" {
			row.VIX3M = mustF(rec[5])
			row.HasVIX3M = true
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Date.Before(rows[j].Date) })
	return rows, nil
}

// Run replays the evaluator over rows using pol and returns the result.
func Run(rows []Row, pol *policy.Policy) Result {
	res := Result{Weeks: len(rows)}
	if len(rows) == 0 {
		return res
	}
	res.Start, res.End = rows[0].Date, rows[len(rows)-1].Date

	prior := evaluator.State{Name: evaluator.StateGreen}
	held := equityByAllocation["green"]

	bh, ld := 1.0, 1.0
	bhPeak, ldPeak := 1.0, 1.0
	var episode *Episode

	for i, row := range rows {
		if i > 0 {
			r := row.Close/rows[i-1].Close - 1
			bh *= 1 + r
			ld *= 1 + held*r
			if bh > bhPeak {
				bhPeak = bh
			}
			if dd := 1 - bh/bhPeak; dd > res.BuyHoldMaxDD {
				res.BuyHoldMaxDD = dd
			}
			if ld > ldPeak {
				ldPeak = ld
			}
			if dd := 1 - ld/ldPeak; dd > res.LadderMaxDD {
				res.LadderMaxDD = dd
			}
		}

		dec, next := evaluator.Evaluate(buildContext(row), pol, prior)

		if dec.State != prior.Name {
			res.Transitions = append(res.Transitions, Transition{row.Date, prior.Name, dec.State})
			defensive := dec.State == evaluator.StateRed || dec.State == evaluator.StateBlack
			wasDefensive := prior.Name == evaluator.StateRed || prior.Name == evaluator.StateBlack
			switch {
			case defensive && !wasDefensive:
				episode = &Episode{Enter: row.Date, Peak: dec.State}
			case defensive && episode != nil && dec.State == evaluator.StateBlack:
				episode.Peak = evaluator.StateBlack
			case !defensive && wasDefensive && episode != nil:
				episode.Exit = row.Date
				res.Episodes = append(res.Episodes, *episode)
				episode = nil
			}
		}

		held = equityByAllocation[dec.AllocationName]
		prior = next
	}
	if episode != nil {
		res.Episodes = append(res.Episodes, *episode) // still defensive at the end
	}

	res.BuyHoldReturn = bh - 1
	res.LadderReturn = ld - 1
	return res
}

// buildContext turns a Row into a market:context-shaped map for the evaluator.
func buildContext(row Row) map[string]any {
	macro := map[string]any{
		"hy_level":       creditLevel(row.BAA10Y),
		"vix_level":      vixLevel(row.VIX),
		"curve_state":    curveState(row.T10Y2Y),
		"sahm_triggered": row.Sahm >= 0.5,
	}
	if row.HasVIX3M && row.VIX3M > 0 {
		macro["vix_term_state"] = termState(row.VIX, row.VIX3M)
	}
	return map[string]any{
		"sp500_trend": map[string]any{
			"above_200":   row.Close > row.SMA200,
			"cross_state": crossState(row.SMA50, row.SMA200),
			"vs_sma_200":  (row.Close - row.SMA200) / row.SMA200 * 100,
		},
		"macro_signals": macro,
	}
}

// --- classification (VIX/curve/term mirror context-service; credit is a proxy) ---

func vixLevel(v float64) string {
	switch {
	case v >= 35:
		return "CRISIS"
	case v >= 25:
		return "ELEVATED"
	case v < 15:
		return "LOW"
	default:
		return "NORMAL"
	}
}

func curveState(spread float64) string {
	switch {
	case spread < 0:
		return "INVERTED"
	case spread < 0.5:
		return "FLAT"
	case spread >= 1.5:
		return "STEEP"
	default:
		return "NORMAL"
	}
}

func termState(vix, vix3m float64) string {
	ratio := vix / vix3m
	switch {
	case ratio >= 1.0:
		return "BACKWARDATION"
	case ratio <= 0.95:
		return "CONTANGO"
	default:
		return "FLAT"
	}
}

// creditLevel maps Moody's Baa−10Y (percentage points) to the HY level labels
// the policy checks. Thresholds are proxy-calibrated: ~1.4 calm, ~2.3 (2022)
// wide, ~4.3 (2020) / ~5.9 (2008) crisis.
func creditLevel(baa10y float64) string {
	switch {
	case baa10y >= 3.5:
		return "CRISIS"
	case baa10y >= 2.3:
		return "WIDE"
	case baa10y < 1.5:
		return "TIGHT"
	default:
		return "NORMAL"
	}
}

func crossState(sma50, sma200 float64) string {
	switch {
	case sma50 > sma200:
		return "GOLDEN"
	case sma50 < sma200:
		return "DEATH"
	default:
		return "NEUTRAL"
	}
}

func mustF(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

// Report renders a human-readable summary.
func (r Result) Report() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Break-glass backtest — %s to %s (%d weeks)\n",
		r.Start.Format("2006-01-02"), r.End.Format("2006-01-02"), r.Weeks)
	fmt.Fprintf(&b, "Defensive episodes: %d  (%.1f per decade)\n", len(r.Episodes), r.EpisodesPerDecade())
	for _, e := range r.Episodes {
		exit := "open"
		if !e.Exit.IsZero() {
			exit = e.Exit.Format("2006-01-02")
		}
		fmt.Fprintf(&b, "  %s → %s  (peak %s)\n", e.Enter.Format("2006-01-02"), exit, e.Peak)
	}
	fmt.Fprintf(&b, "Total return   buy&hold %+.0f%%   ladder %+.0f%%\n", r.BuyHoldReturn*100, r.LadderReturn*100)
	fmt.Fprintf(&b, "Max drawdown   buy&hold %.0f%%    ladder %.0f%%   (avoided %.0f pts)\n",
		r.BuyHoldMaxDD*100, r.LadderMaxDD*100, (r.BuyHoldMaxDD-r.LadderMaxDD)*100)
	return b.String()
}

// LoadAndRun is a convenience for the CLI and tests.
func LoadAndRun(csvPath string, pol *policy.Policy) (Result, error) {
	rows, err := LoadCSV(csvPath)
	if err != nil {
		return Result{}, err
	}
	return Run(rows, pol), nil
}
