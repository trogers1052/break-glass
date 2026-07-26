// Command backtest replays the break-glass policy over the historical weekly
// signals and prints the result (defensive episodes, frequency, drawdown avoided).
package main

import (
	"flag"
	"fmt"
	"log"

	"github.com/trogers1052/break-glass/internal/backtest"
	"github.com/trogers1052/break-glass/internal/policy"
)

func main() {
	data := flag.String("data", "internal/backtest/testdata/weekly_signals.csv", "weekly signals CSV")
	polPath := flag.String("policy", "config/policy.yaml", "policy YAML")
	flag.Parse()

	p, err := policy.Load(*polPath)
	if err != nil {
		log.Fatalf("load policy: %v", err)
	}
	res, err := backtest.LoadAndRun(*data, p)
	if err != nil {
		log.Fatalf("backtest: %v", err)
	}
	fmt.Print(res.Report())
}
