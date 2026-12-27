package backtest

import (
	"fmt"
	"log/slog"

	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type QuotesSource int

const (
	QuotesSourceSqlite = iota + 1
	QuotesSourceCoinbase
)

func (b *Backtest) retrieveCandlesFromSQLite(receiver chan ohlc.OHLC) {
	defer close(receiver)

	db, err := gorm.Open(sqlite.Open(b.priceDBFile), &gorm.Config{})
	if err != nil {
		panic(fmt.Sprintf("failed to connect database %q: %v", b.priceDBFile, err))
	}

	// Speed up read performance
	db.Exec("PRAGMA locking_mode = EXCLUSIVE;")

	const pageSize = 80000
	var offset int
	for {
		var candles []ohlc.OHLC
		if err := db.
			Offset(offset).
			Limit(pageSize).
			Order("start").
			Where("duration = ? AND start BETWEEN ? AND ?", b.priceDBCandleDuration, b.periodFrom, b.periodTo).
			Find(&candles).Error; err != nil {
			slog.Error("db.Find(&candles) failed", "error", err)
			return
		}
		if len(candles) == 0 {
			slog.Info("No more candles fetched")
			return
		}
		for _, candle := range candles {
			receiver <- candle
		}
		offset += pageSize
	}
}

func (b *Backtest) ListenToPriceFeed(onTick func(tick.Tick)) {
	process := func(currentTick tick.Tick) {
		b.paperwallet.SetCurrenctPrice(currentTick)
		onTick(currentTick)
	}
	if b.recordedTicks != nil {
		b.replayTicks(process)
	} else {
		b.replayCandles(process)
	}
	b.paperwallet.CloseAllOpenPositions()
	b.writeCSV()
	b.paperwallet.PrintSummary()
}

func (b *Backtest) replayTicks(process func(tick.Tick)) {
	for currentTick, err := range b.recordedTicks {
		if err != nil {
			slog.Error("Cannot read recorded prices, the backtest is incomplete", "error", err)
			return
		}
		process(currentTick)
	}
}

func (b *Backtest) replayCandles(process func(tick.Tick)) {
	var c = make(chan ohlc.OHLC)

	switch b.quotesSource {
	case QuotesSourceSqlite:
		go b.retrieveCandlesFromSQLite(c)
	case QuotesSourceCoinbase:
		go b.retrieveCandlesFromCoinbase(c)
	default:
		panic(fmt.Sprintf("Unknown quotes source: %d", b.quotesSource))
	}

	for candle := range c {
		for _, currentTick := range candle.ToTicks() {
			process(currentTick)
		}
	}
}
