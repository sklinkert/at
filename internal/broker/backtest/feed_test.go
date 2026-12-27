package backtest_test

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/internal/broker/backtest"
	"github.com/sklinkert/at/internal/paperwallet"
	"github.com/sklinkert/at/internal/storage"
	"github.com/sklinkert/at/internal/strategy"
	"github.com/sklinkert/at/internal/strategy/rsi"
	"github.com/sklinkert/at/internal/trader"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

var periodFrom = time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)

// slowStrategy gives the price feed time to run ahead before an order is executed.
type slowStrategy struct {
	strategy.Strategy
	currentTick tick.Tick
	orderTimes  []time.Time
}

func (s *slowStrategy) OnTick(currentTick tick.Tick) {
	s.currentTick = currentTick
	s.Strategy.OnTick(currentTick)
}

func (s *slowStrategy) OnCandle(closedCandles []*ohlc.OHLC) (toOpen, toClose []broker.Order, toClosePositions []broker.Position) {
	toOpen, toClose, toClosePositions = s.Strategy.OnCandle(closedCandles)
	for range toOpen {
		s.orderTimes = append(s.orderTimes, s.currentTick.Datetime)
	}
	if len(toOpen) > 0 {
		time.Sleep(time.Millisecond)
	}
	return
}

func TestBacktest_ExecutesOrdersAtTheTickTheStrategySaw(t *testing.T) {
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Chdir(t.TempDir()) // the backtest writes its result file into the working directory
	storeRandomCandles(t, "prices.db", 3000)

	slow := &slowStrategy{Strategy: rsi.New("TEST", time.Minute)}
	positions := runBacktest(t, slow)
	assert.True(t.Fatalf, len(positions) > 10)
	assert.EqualInt(t.Fatalf, len(slow.orderTimes), len(positions))
	for i, position := range positions {
		assert.EqualStrings(t.Fatalf, slow.orderTimes[i].UTC().String(), position.BuyTime.UTC().String())
	}

	again := runBacktest(t, rsi.New("TEST", time.Minute))
	assert.EqualInt(t.Fatalf, len(positions), len(again))
	for i := range positions {
		assert.EqualStrings(t.Fatalf, trade(positions[i]), trade(again[i]))
	}
}

func trade(p broker.Position) string {
	return fmt.Sprintf("%s %s@%s -> %s@%s", p.BuyDirection, p.BuyPrice, p.BuyTime, p.SellPrice, p.SellTime)
}

func runBacktest(t *testing.T, s strategy.Strategy) []broker.Position {
	brokerBackend := backtest.New("TEST", periodFrom, periodFrom.AddDate(0, 0, 3), paperwallet.New(),
		backtest.WithPriceDBFile("prices.db", time.Minute),
		backtest.WithQuotesSource(backtest.QuotesSourceSqlite),
	)
	tr := trader.New(context.Background(), "TEST", "", trader.WithBroker(brokerBackend), trader.WithStrategy(s))
	assert.NoError(t.Fatalf, tr.Start())

	record, err := tr.GetPerformanceRecord("")
	assert.NoError(t.Fatalf, err)
	assert.True(t, record.MaxDrawdown > 0 && *record.MaxDrawdownInPercent > 0)

	positions, err := tr.GetClosedPositions()
	assert.NoError(t.Fatalf, err)
	return positions
}

func storeRandomCandles(t *testing.T, file string, count int) {
	db, err := gorm.Open(sqlite.Open(file), &gorm.Config{})
	assert.NoError(t.Fatalf, err)
	assert.NoError(t.Fatalf, storage.Migrate(db))

	var random = rand.New(rand.NewSource(1))
	var price = 10000
	var candles = make([]ohlc.OHLC, 0, count)
	for i := 0; i < count; i++ {
		candle := ohlc.New("TEST", periodFrom.Add(time.Duration(i)*time.Minute), time.Minute, false)
		for second := 0; second < 60; second += 10 {
			price += random.Intn(41) - 20
			candle.NewPrice(decimal.NewFromInt(int64(price)), candle.Start.Add(time.Duration(second)*time.Second))
		}
		candle.ForceClose()
		candles = append(candles, *candle)
	}
	assert.NoError(t.Fatalf, db.CreateInBatches(candles, 100).Error)

	sqlDB, err := db.DB()
	assert.NoError(t.Fatalf, err)
	assert.NoError(t.Fatalf, sqlDB.Close())
}
