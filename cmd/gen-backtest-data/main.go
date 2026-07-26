// Command gen-backtest-data fetches historical FRED series and writes the weekly
// signals CSV the break-glass backtest (B7) replays. Run with network access:
//
//	go run ./cmd/gen-backtest-data -o internal/backtest/testdata/weekly_signals.csv
//
// All sources are free FRED graph-CSV downloads (no API key):
//
//	NASDAQCOM     broad-market index (trend proxy; long free history — SPY on FRED
//	              is licensed to ~10y). The live service uses SPY via context-service.
//	VIXCLS        VIX
//	VXVCLS        VIX3M (from 2007; absent earlier → term structure just doesn't fire)
//	T10Y2Y        10Y−2Y yield curve
//	SAHMREALTIME  Sahm Rule (monthly)
//	BAA10Y        Moody's Baa − 10Y credit spread. Long-history credit-stress proxy;
//	              FRED's ICE BofA HY/IG OAS history is licensing-restricted to ~2y.
//
// The output has one row per week (the last trading day, ~Friday), emitted once
// the 200-day average is available. Classification into policy levels happens in
// the backtest, not here, so the CSV stays raw and reviewable.
package main

import (
	"bufio"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"time"
)

const fredCSV = "https://fred.stlouisfed.org/graph/fredgraph.csv?id=%s&cosd=2000-01-01&coed=2024-12-31"

type point struct {
	date time.Time
	val  float64
}

func main() {
	out := flag.String("o", "", "output CSV path (default stdout)")
	flag.Parse()

	// Fetch every series as a date-sorted slice.
	ids := []string{"NASDAQCOM", "VIXCLS", "VXVCLS", "T10Y2Y", "SAHMREALTIME", "BAA10Y"}
	series := map[string][]point{}
	for _, id := range ids {
		pts, err := fetch(id)
		if err != nil {
			log.Fatalf("fetch %s: %v", id, err)
		}
		series[id] = pts
		log.Printf("%-14s %d points (%s .. %s)", id, len(pts), pts[0].date.Format("2006-01-02"), pts[len(pts)-1].date.Format("2006-01-02"))
	}

	index := series["NASDAQCOM"] // the trading calendar + trend series
	closes := make([]float64, len(index))
	for i, p := range index {
		closes[i] = p.val
	}

	w := csv.NewWriter(stdoutOr(*out))
	defer w.Flush()
	_ = w.Write([]string{"date", "close", "sma50", "sma200", "vix", "vix3m", "t10y2y", "sahm", "baa10y"})

	rows := 0
	for i, p := range index {
		if i < 199 {
			continue // need 200 closes for the 200-day average
		}
		// Emit on the last trading day of each week (next day is a new ISO week).
		if i+1 < len(index) && sameISOWeek(index[i+1].date, p.date) {
			continue
		}
		sma50 := mean(closes[i-49 : i+1])
		sma200 := mean(closes[i-199 : i+1])
		_ = w.Write([]string{
			p.date.Format("2006-01-02"),
			f(p.val), f(sma50), f(sma200),
			fOpt(asOf(series["VIXCLS"], p.date)),
			fOpt(asOf(series["VXVCLS"], p.date)),
			fOpt(asOf(series["T10Y2Y"], p.date)),
			fOpt(asOf(series["SAHMREALTIME"], p.date)),
			fOpt(asOf(series["BAA10Y"], p.date)),
		})
		rows++
	}
	log.Printf("wrote %d weekly rows", rows)
}

func fetch(id string) ([]point, error) {
	resp, err := http.Get(fmt.Sprintf(fredCSV, id))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	r := csv.NewReader(bufio.NewReader(resp.Body))
	var pts []point
	first := true
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if first {
			first = false // header (observation_date,ID)
			continue
		}
		if len(rec) < 2 || rec[1] == "." || rec[1] == "" {
			continue
		}
		d, err := time.Parse("2006-01-02", rec[0])
		if err != nil {
			continue
		}
		v, err := strconv.ParseFloat(rec[1], 64)
		if err != nil {
			continue
		}
		pts = append(pts, point{d, v})
	}
	if len(pts) == 0 {
		return nil, fmt.Errorf("no data")
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].date.Before(pts[j].date) })
	return pts, nil
}

// asOf returns the latest value at or before date, and whether one exists.
func asOf(pts []point, date time.Time) (float64, bool) {
	i := sort.Search(len(pts), func(i int) bool { return pts[i].date.After(date) })
	if i == 0 {
		return 0, false
	}
	return pts[i-1].val, true
}

func sameISOWeek(a, b time.Time) bool {
	ay, aw := a.ISOWeek()
	by, bw := b.ISOWeek()
	return ay == by && aw == bw
}

func mean(xs []float64) float64 {
	var s float64
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

func f(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

func fOpt(v float64, ok bool) string {
	if !ok {
		return ""
	}
	return f(v)
}

func stdoutOr(path string) io.Writer {
	if path == "" {
		return os.Stdout
	}
	fp, err := os.Create(path)
	if err != nil {
		log.Fatalf("create %s: %v", path, err)
	}
	return fp
}
