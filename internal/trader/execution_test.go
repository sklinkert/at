package trader

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
)

var errBroker = errors.New("broker is down")

type tradingBroker struct {
	fakeBroker
	openPositions                             []broker.Position
	bought                                    []broker.Order
	sold, cancelled                           []string
	ordersErr, openErr, closedErr, executeErr error
}

func (b *tradingBroker) GetOpenOrders() ([]broker.Order, error) {
	return []broker.Order{{ID: "open-order"}}, b.ordersErr
}
func (b *tradingBroker) GetOpenPositions() ([]broker.Position, error) {
	return b.openPositions, b.openErr
}
func (b *tradingBroker) GetClosedPositions() ([]broker.Position, error) {
	return b.closedPositions, b.closedErr
}
func (b *tradingBroker) Buy(order broker.Order) (string, error) {
	b.bought = append(b.bought, order)
	return "id", b.executeErr
}
func (b *tradingBroker) Sell(position broker.Position) error {
	b.sold = append(b.sold, position.Reference)
	return b.executeErr
}
func (b *tradingBroker) CancelOrder(id string) error {
	b.cancelled = append(b.cancelled, id)
	return b.executeErr
}

type tradingStrategy struct {
	fakeStrategy
	duration      time.Duration
	candles       int
	lastCandles   []*ohlc.OHLC
	openOrders    []broker.Order
	openPositions []broker.Position
}

func (s *tradingStrategy) GetCandleDuration() time.Duration { return s.duration }
func (s *tradingStrategy) OnOrder(orders []broker.Order)    { s.openOrders = orders }
func (s *tradingStrategy) OnPosition(open, _ []broker.Position) {
	s.openPositions = append([]broker.Position{}, open...)
}
func (s *tradingStrategy) OnCandle(candles []*ohlc.OHLC) (toOpen, toClose []broker.Order, toClosePositions []broker.Position) {
	s.candles++
	s.lastCandles = candles
	return []broker.Order{{Size: 1}, {Size: 2}}, []broker.Order{{ID: "a"}, {ID: "b"}}, []broker.Position{{Reference: "x"}, {Reference: "y"}}
}

type subscriber struct {
	candles   []ohlc.OHLC
	positions []string
}

func (s *subscriber) OnCandle(candle ohlc.OHLC) { s.candles = append(s.candles, candle) }
func (s *subscriber) OnPosition(position broker.Position) {
	s.positions = append(s.positions, position.Reference)
}

var noon = time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)

func priceAt(at time.Time) tick.Tick {
	price := decimal.NewFromInt(100)
	return tick.New("BTC", at, price, price)
}

func newTradingTrader(b *tradingBroker, s *tradingStrategy, options ...Option) *Trader {
	return New(context.Background(), "BTC", "", append([]Option{WithBroker(b), WithStrategy(s)}, options...)...)
}

func TestTrader_ExecutesEverythingTheStrategyReturns(t *testing.T) {
	for _, executeErr := range []error{nil, errBroker} { // one failure must not stop the rest
		b, s := &tradingBroker{executeErr: executeErr}, &tradingStrategy{duration: time.Minute}
		tr := newTradingTrader(b, s, WithCurrencyCode("EUR"))

		tr.processTick(priceAt(noon))
		assert.EqualInt(t, 0, len(b.bought))
		tr.processTick(priceAt(noon.Add(time.Minute)))

		assert.EqualInt(t.Fatalf, 2, len(b.bought))
		assert.EqualStrings(t, "EUR", b.bought[0].CurrencyCode)
		assert.EqualFloat64(t, 2, b.bought[1].Size)
		assert.EqualInt(t.Fatalf, 2, len(b.sold))
		assert.EqualStrings(t, "xy", b.sold[0]+b.sold[1])
		assert.EqualInt(t.Fatalf, 2, len(b.cancelled))
		assert.EqualStrings(t, "ab", b.cancelled[0]+b.cancelled[1])
		assert.EqualStrings(t, "open-order", s.openOrders[0].ID)
	}
}

func TestTrader_DoesNotTradeWithoutBrokerState(t *testing.T) {
	for name, b := range map[string]*tradingBroker{
		"orders":           {ordersErr: errBroker},
		"open positions":   {openErr: errBroker},
		"closed positions": {closedErr: errBroker},
	} {
		t.Run(name, func(t *testing.T) {
			s := &tradingStrategy{duration: time.Minute}
			tr := newTradingTrader(b, s)
			tr.processTick(priceAt(noon))
			tr.processTick(priceAt(noon.Add(time.Minute)))

			assert.EqualInt(t, 1, len(tr.closedCandles))
			assert.EqualInt(t, 0, s.candles)
			assert.EqualInt(t, 0, len(b.bought)+len(b.sold)+len(b.cancelled))
		})
	}
}

func TestTrader_RemembersTheCandleAPositionWasOpenedIn(t *testing.T) {
	b := &tradingBroker{openPositions: []broker.Position{{Reference: "p"}}}
	s := &tradingStrategy{duration: time.Minute}
	tr := newTradingTrader(b, s)
	for i := 0; i < 4; i++ {
		tr.processTick(priceAt(noon.Add(time.Duration(i) * time.Minute)))
	}

	assert.EqualStrings(t, noon.String(), s.openPositions[0].CandleBuyTime.String())
	b.closedPositions = b.openPositions
	closed, err := tr.GetClosedPositions()
	assert.NoError(t.Fatalf, err)
	assert.EqualStrings(t, noon.String(), closed[0].CandleBuyTime.String())
}

func TestTrader_NotifiesSubscribers(t *testing.T) {
	b := &tradingBroker{fakeBroker: fakeBroker{closedPositions: []broker.Position{{Reference: "p"}, {Reference: "q"}}}}
	sub := &subscriber{}
	tr := newTradingTrader(b, &tradingStrategy{duration: time.Minute}, WithCandleSubscription(sub), WithPositionSubscription(sub))
	for i := 0; i < 4; i++ {
		tr.processTick(priceAt(noon.Add(time.Duration(i) * time.Minute)))
	}

	assert.EqualInt(t, 3, len(sub.candles))
	assert.EqualInt(t.Fatalf, 2, len(sub.positions)) // once per position, not once per candle
	assert.EqualStrings(t, "pq", sub.positions[0]+sub.positions[1])
}

func TestTrader_KeepsTheLast100Candles(t *testing.T) {
	s := &tradingStrategy{duration: time.Minute}
	tr := newTradingTrader(&tradingBroker{}, s)
	for i := 0; i <= 99; i++ {
		tr.processTick(priceAt(noon.Add(time.Duration(i) * time.Minute)))
	}
	assert.EqualInt(t, 99, len(s.lastCandles))
	for i := 100; i <= 105; i++ {
		tr.processTick(priceAt(noon.Add(time.Duration(i) * time.Minute)))
	}
	assert.EqualInt(t, 100, len(s.lastCandles))
	assert.EqualStrings(t, noon.Add(104*time.Minute).String(), s.lastCandles[99].Start.String())
}

func TestTrader_CandlesCloseOnTheClock(t *testing.T) {
	for name, tc := range map[string]struct {
		duration    time.Duration
		first, next time.Time
		wantClosed  int
	}{
		"same hour":           {time.Hour, noon.Add(10 * time.Minute), noon.Add(59 * time.Minute), 0},
		"next hour":           {time.Hour, noon.Add(50 * time.Minute), noon.Add(61 * time.Minute), 1},
		"same day":            {24 * time.Hour, noon, noon.Add(11 * time.Hour), 0},
		"next day, under 24h": {24 * time.Hour, noon, noon.Add(13 * time.Hour), 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := &tradingStrategy{duration: tc.duration}
			tr := newTradingTrader(&tradingBroker{}, s)
			tr.processTick(priceAt(tc.first))
			tr.processTick(priceAt(tc.next))
			assert.EqualInt(t, tc.wantClosed, s.candles)
		})
	}
}

func TestTrader_StoresADailyCandleOnlyOnce(t *testing.T) {
	for duration, wantOpen := range map[time.Duration]int{time.Minute: 2, 24 * time.Hour: 1} {
		tr := newTradingTrader(&tradingBroker{}, &tradingStrategy{duration: duration}, WithPersistCandleData(&fakeCandles{created: make(chan ohlc.OHLC, 10)}))
		tr.processTick(priceAt(noon))
		assert.EqualInt(t, wantOpen, len(tr.openCandles))
		assert.EqualStrings(t, (24 * time.Hour).String(), tr.openCandles[wantOpen-1].Duration.String())
	}
}

func TestTrader_SkipsInvalidTicks(t *testing.T) {
	b := &tradingBroker{fakeBroker: fakeBroker{ticks: []tick.Tick{tick.New("BTC", noon, decimal.Zero, decimal.Zero)}}}
	tr := newTradingTrader(b, &tradingStrategy{duration: time.Minute})
	assert.NoError(t.Fatalf, tr.Start())
	assert.EqualInt(t, 0, len(tr.openCandles))
}
