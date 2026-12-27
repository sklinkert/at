package backtest_test

import (
	"context"
	"errors"
	"iter"
	"log/slog"
	"math/rand"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker/backtest"
	"github.com/sklinkert/at/internal/paperwallet"
	"github.com/sklinkert/at/internal/storage"
	"github.com/sklinkert/at/internal/strategy/rsi"
	"github.com/sklinkert/at/internal/trader"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// livePrices have a spread and irregular times, several can share the same time.
func livePrices(count int) iter.Seq2[tick.Tick, error] {
	return func(yield func(tick.Tick, error) bool) {
		random := rand.New(rand.NewSource(1))
		now, price := periodFrom.Add(10*time.Hour), 121000
		for range count {
			now = now.Add(time.Duration(random.Intn(4)) * 1234567 * time.Microsecond)
			price += random.Intn(41) - 20
			bid := decimal.New(int64(price), -5)
			if !yield(tick.New("TEST", now, bid, bid.Add(decimal.New(int64(random.Intn(5)), -5))), nil) {
				return
			}
		}
	}
}

// countingTicks knows how many ticks are stored.
type countingTicks struct {
	*storage.TickRepository
	stored atomic.Int64
}

func (r *countingTicks) Create(ctx context.Context, ticks []tick.Tick) error {
	defer r.stored.Add(int64(len(ticks)))
	return r.TickRepository.Create(ctx, ticks)
}

// atTheSpeedOf waits for the database, because the recorder drops prices that come too fast.
func atTheSpeedOf(r *countingTicks, ticks iter.Seq2[tick.Tick, error]) iter.Seq2[tick.Tick, error] {
	return func(yield func(tick.Tick, error) bool) {
		var sent int64
		for currentTick, err := range ticks {
			for sent-r.stored.Load() > 5000 {
				time.Sleep(time.Millisecond)
			}
			if !yield(currentTick, err) {
				return
			}
			sent++
		}
	}
}

func tradesOf(t *testing.T, ticks iter.Seq2[tick.Tick, error], candles *storage.CandleRepository, options ...trader.Option) (trades []string) {
	t.Helper()
	strategy := rsi.New("TEST", time.Minute)
	b := backtest.New("TEST", time.Time{}, time.Time{}, paperwallet.New(), backtest.WithRecordedTicks(ticks))
	options = append(options, trader.WithBroker(b), trader.WithStrategy(strategy), trader.WithFeedStoredCandles(strategy, candles))
	tr := trader.New(t.Context(), "TEST", "", options...)
	assert.NoError(t.Fatalf, tr.Start())
	positions, err := tr.GetClosedPositions()
	assert.NoError(t.Fatalf, err)
	for _, position := range positions {
		trades = append(trades, trade(position))
	}
	return trades
}

func TestReplay_MakesTheSameTradesAsTheRecordedSession(t *testing.T) {
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Chdir(t.TempDir())
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "live.db")), &gorm.Config{})
	assert.NoError(t.Fatalf, err)
	assert.NoError(t.Fatalf, storage.Migrate(db))
	candles, ticks := storage.NewCandleRepository(db), &countingTicks{TickRepository: storage.NewTickRepository(db)}
	storeCandles := func(from time.Time, price int64) {
		for i := range 50 {
			candle := ohlc.New("TEST", from.Add(time.Duration(i)*time.Minute), time.Minute, false)
			candle.NewPrice(decimal.New(price+int64(i%7)*10, -5), candle.Start)
			candle.ForceClose()
			assert.NoError(t.Fatalf, candles.Create(t.Context(), *candle))
		}
	}
	storeCandles(periodFrom.Add(9*time.Hour), 121000)

	live := tradesOf(t, atTheSpeedOf(ticks, livePrices(60_000)), candles, trader.WithPersistTickData(ticks))
	assert.True(t.Fatalf, len(live) > 10)
	storeCandles(periodFrom.AddDate(0, 0, 5), 90000) // the live bot did not know these yet

	recorded := ticks.Find(t.Context(), "TEST", periodFrom, periodFrom.AddDate(0, 0, 3))
	for first, err := range recorded {
		assert.NoError(t.Fatalf, err)
		candles = candles.Before(first.Datetime)
		break
	}
	replayed := tradesOf(t, recorded, candles)
	assert.EqualInt(t.Fatalf, len(live), len(replayed))
	for i := range live {
		assert.EqualStrings(t.Fatalf, live[i], replayed[i])
	}
}

func TestReplay_StopsAfterAnError(t *testing.T) {
	t.Chdir(t.TempDir())
	price := decimal.NewFromInt(100)
	broken := func(yield func(tick.Tick, error) bool) {
		if yield(tick.New("TEST", periodFrom, price, price), nil) && yield(tick.Tick{}, errors.New("disk error")) {
			t.Error("the replay continued")
		}
	}
	var processed int
	b := backtest.New("TEST", time.Time{}, time.Time{}, paperwallet.New(), backtest.WithRecordedTicks(broken))
	b.ListenToPriceFeed(func(tick.Tick) { processed++ })
	assert.EqualInt(t, 1, processed)
}
