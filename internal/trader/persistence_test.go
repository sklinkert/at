package trader

import (
	"context"
	"testing"
	"time"

	"github.com/AMekss/assert"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/internal/strategy"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
)

type fakeBroker struct {
	broker.Broker
	ticks           []tick.Tick
	closedPositions []broker.Position
}

func (b *fakeBroker) ListenToPriceFeed(onTick func(tick.Tick)) {
	for _, t := range b.ticks {
		onTick(t)
	}
}
func (b *fakeBroker) GetOpenOrders() ([]broker.Order, error)         { return nil, nil }
func (b *fakeBroker) GetOpenPositions() ([]broker.Position, error)   { return nil, nil }
func (b *fakeBroker) GetClosedPositions() ([]broker.Position, error) { return b.closedPositions, nil }

type fakeStrategy struct {
	strategy.Strategy
	warmUpCandles []ohlc.OHLC
}

func (s *fakeStrategy) Name() string                     { return "fake" }
func (s *fakeStrategy) String() string                   { return "fake" }
func (s *fakeStrategy) GetCandleDuration() time.Duration { return time.Minute }
func (s *fakeStrategy) GetWarmUpCandleAmount() uint      { return 3 }
func (s *fakeStrategy) OnWarmUpCandle(candle *ohlc.OHLC) {
	s.warmUpCandles = append(s.warmUpCandles, *candle)
}
func (s *fakeStrategy) OnOrder([]broker.Order)                          {}
func (s *fakeStrategy) OnPosition([]broker.Position, []broker.Position) {}
func (s *fakeStrategy) OnTick(tick.Tick) (toOpen, toClose []broker.Order, toClosePositions []broker.Position) {
	return
}
func (s *fakeStrategy) OnCandle([]*ohlc.OHLC) (toOpen, toClose []broker.Order, toClosePositions []broker.Position) {
	return
}

type fakeCandles struct {
	created    chan ohlc.OHLC
	latest     []ohlc.OHLC
	instrument string
	duration   time.Duration
	limit      int
}

func (r *fakeCandles) Create(_ context.Context, candle ohlc.OHLC) error {
	r.created <- candle
	return nil
}

func (r *fakeCandles) FindLatest(_ context.Context, instrument string, duration time.Duration, limit int) ([]ohlc.OHLC, error) {
	r.instrument, r.duration, r.limit = instrument, duration, limit
	return r.latest, nil
}

type fakeTicks struct{ created chan tick.Tick }

func (r *fakeTicks) Create(_ context.Context, t tick.Tick) error {
	r.created <- t
	return nil
}

type fakeRecords struct{ created []*PerformanceRecord }

func (r *fakeRecords) Create(_ context.Context, record *PerformanceRecord) error {
	r.created = append(r.created, record)
	return nil
}

func receive[T any](t *testing.T, c chan T) (value T) {
	t.Helper()
	select {
	case value = <-c:
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was persisted")
	}
	return
}

func TestTrader_PersistsTicksAndClosedCandles(t *testing.T) {
	var start = time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)
	var first = tick.New("BTC", start, decimal.NewFromInt(10), decimal.NewFromInt(10))
	var second = tick.New("BTC", start.Add(time.Minute), decimal.NewFromInt(20), decimal.NewFromInt(20))
	var candles = &fakeCandles{created: make(chan ohlc.OHLC, 10)}
	var ticks = &fakeTicks{created: make(chan tick.Tick, 10)}

	tr := New(context.Background(), "BTC", "",
		WithBroker(&fakeBroker{ticks: []tick.Tick{first, second}}),
		WithStrategy(&fakeStrategy{}),
		WithPersistCandleData(candles),
		WithPersistTickData(ticks),
	)
	assert.NoError(t.Fatalf, tr.Start())

	candle := receive(t, candles.created)
	assert.EqualStrings(t, "10", candle.Close.String())
	assert.EqualStrings(t, time.Minute.String(), candle.Duration.String())
	receive(t, ticks.created)
	receive(t, ticks.created)
	assert.NoError(t, tr.Stop())
}

func TestTrader_RunsWithoutRepositories(t *testing.T) {
	var start = time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)
	var price = decimal.NewFromInt(10)

	tr := New(context.Background(), "BTC", "",
		WithBroker(&fakeBroker{}),
		WithStrategy(&fakeStrategy{}),
	)
	tr.processTick(tick.New("BTC", start, price, price))
	tr.processTick(tick.New("BTC", start.Add(time.Minute), price, price))

	assert.EqualInt(t, 1, len(tr.closedCandles))
	assert.True(t, tr.SavePerformanceRecord("") != nil)
}

func TestWithFeedStoredCandles(t *testing.T) {
	var candles = &fakeCandles{latest: []ohlc.OHLC{
		{Close: decimal.NewFromInt(1)},
		{Close: decimal.NewFromInt(2)},
	}}
	var s = &fakeStrategy{}

	New(context.Background(), "BTC", "", WithFeedStoredCandles(s, candles))

	assert.EqualStrings(t, "BTC", candles.instrument)
	assert.EqualStrings(t, time.Minute.String(), candles.duration.String())
	assert.EqualInt(t, 3, candles.limit)
	assert.EqualInt(t.Fatalf, 2, len(s.warmUpCandles))
	assert.EqualStrings(t, "1", s.warmUpCandles[0].Close.String())
	assert.EqualStrings(t, "2", s.warmUpCandles[1].Close.String())
	assert.True(t, s.warmUpCandles[0].Closed())
}

func TestTrader_SavePerformanceRecord(t *testing.T) {
	var records = &fakeRecords{}
	tr := New(context.Background(), "BTC", "",
		WithBroker(&fakeBroker{closedPositions: []broker.Position{winPosition, lossPosition}}),
		WithStrategy(&fakeStrategy{}),
		WithPersistPerformance(records),
	)

	assert.NoError(t.Fatalf, tr.SavePerformanceRecord("<html>"))
	assert.EqualInt(t.Fatalf, 1, len(records.created))
	assert.EqualStrings(t, "<html>", records.created[0].ChartHTML)
	assert.EqualInt(t, 2, len(records.created[0].ClosedPositions))
}

func TestTrader_IgnoresTicksAfterStop(t *testing.T) {
	var ticks = &fakeTicks{created: make(chan tick.Tick, 10)}
	var price = decimal.NewFromInt(10)
	tr := New(context.Background(), "BTC", "",
		WithBroker(&fakeBroker{}),
		WithStrategy(&fakeStrategy{}),
		WithPersistTickData(ticks),
	)
	assert.NoError(t.Fatalf, tr.Start())
	assert.True(t, tr.Start() != nil)
	assert.NoError(t.Fatalf, tr.Stop())
	assert.True(t, tr.Stop() != nil)

	tr.receiveTick(tick.New("BTC", time.Now(), price, price))

	assert.EqualInt(t, 0, len(tr.openCandles))
}
