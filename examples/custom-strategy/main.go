// Backtest of an own strategy, in a project outside of the at repository.
package main

import (
	"context"
	"iter"
	"log/slog"
	"os"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/broker/backtest"
	"github.com/sklinkert/at/pkg/histdatacom"
	"github.com/sklinkert/at/pkg/paperwallet"
	"github.com/sklinkert/at/pkg/tick"
	"github.com/sklinkert/at/pkg/trader"
)

const (
	instrument = "EURUSD"
	priceFile  = "../sample-data/EURUSD-2021-01.csv"
)

func main() {
	tr := newBacktest(priceFile)
	if err := tr.Start(); err != nil { // returns after the last price
		slog.Error("backtest failed", "error", err)
		os.Exit(1)
	}
	tr.Summary()
}

func newBacktest(file string) *trader.Trader {
	wallet := paperwallet.New(
		paperwallet.WithInitialBalance(decimal.NewFromInt(1000)),
		paperwallet.WithTradingFeePercent(decimal.NewFromFloat(0.01)),
	)
	prices := backtest.New(instrument, time.Time{}, time.Time{}, wallet, backtest.WithRecordedTicks(readPrices(file)))

	return trader.New(context.Background(), instrument, "",
		trader.WithBroker(prices), // replace it with a live broker to trade
		trader.WithStrategy(NewDip(instrument, time.Minute)),
	)
}

func readPrices(file string) iter.Seq2[tick.Tick, error] {
	return func(yield func(tick.Tick, error) bool) {
		prices := make(chan tick.Tick)
		go histdatacom.ImportFromCSV(instrument, []string{file}, prices)
		for price := range prices {
			if !yield(price, nil) {
				return
			}
		}
	}
}
