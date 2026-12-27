package backtest

import (
	"iter"
	"sync"
	"time"

	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/internal/paperwallet"
	"github.com/sklinkert/at/pkg/tick"
)

// Backtest contains all required data for running a backtesting.
type Backtest struct {
	instrument    string
	periodFrom    time.Time
	periodTo      time.Time
	quotesSource  QuotesSource
	candlePeriod  time.Duration
	paperwallet   *paperwallet.Paperwallet
	recordedTicks iter.Seq2[tick.Tick, error]

	// Price data sqlite file
	priceDBFile           string
	priceDBCandleDuration time.Duration

	sync.RWMutex
}

type Option func(backtest *Backtest)

func WithPriceDBFile(dbFile string, candleDuration time.Duration) Option {
	return func(backtest *Backtest) {
		backtest.priceDBFile = dbFile
		backtest.priceDBCandleDuration = candleDuration
	}
}

func WithQuotesSource(quotesSource QuotesSource) Option {
	return func(backtest *Backtest) {
		backtest.quotesSource = quotesSource
	}
}

// WithRecordedTicks replays prices that were recorded from a live broker.
func WithRecordedTicks(ticks iter.Seq2[tick.Tick, error]) Option {
	return func(backtest *Backtest) {
		backtest.recordedTicks = ticks
	}
}

func WithCandlePeriod(period time.Duration) Option {
	return func(backtest *Backtest) {
		backtest.candlePeriod = period
	}
}

// New creates new backtesting instance
func New(instrument string, periodFrom, periodTo time.Time, paperwallet *paperwallet.Paperwallet, options ...Option) *Backtest {
	var b = &Backtest{
		instrument:  instrument,
		periodFrom:  periodFrom,
		periodTo:    periodTo,
		paperwallet: paperwallet,
	}

	for _, option := range options {
		option(b)
	}

	return b
}

// Buy open new position with target and stop loss
func (b *Backtest) Buy(order broker.Order) (string, error) {
	b.Lock()
	defer b.Unlock()

	orderID, err := b.paperwallet.Buy(order)
	return orderID, err
}

// Sell closes the given open position
func (b *Backtest) Sell(position broker.Position) error {
	b.Lock()
	defer b.Unlock()

	return b.paperwallet.Sell(position)
}

func (b *Backtest) GetOpenOrders() ([]broker.Order, error) {
	return b.paperwallet.GetOpenOrders(), nil
}

func (b *Backtest) CancelOrder(orderID string) error {
	return b.paperwallet.CancelOrder(orderID)
}
