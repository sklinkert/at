package strategy_test

import (
	"math/rand"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/internal/strategy"
	heikinashi "github.com/sklinkert/at/internal/strategy/HeikinAshi"
	"github.com/sklinkert/at/internal/strategy/engulfing"
	"github.com/sklinkert/at/internal/strategy/harami"
	"github.com/sklinkert/at/internal/strategy/lowcandle"
	"github.com/sklinkert/at/internal/strategy/rsi"
	"github.com/sklinkert/at/internal/strategy/rsiadx"
	"github.com/sklinkert/at/internal/strategy/scalper"
	"github.com/sklinkert/at/internal/strategy/sma10"
	"github.com/sklinkert/at/internal/strategy/stochrsi"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
)

const instrument = "TEST"

func strategies() map[string]strategy.Strategy {
	return map[string]strategy.Strategy{
		strategy.NameHeikinAshi: heikinashi.New(instrument),
		strategy.NameScalper:    scalper.New(instrument),
		strategy.NameStochRSI:   stochrsi.New(instrument),
		strategy.NameLowCandle:  lowcandle.New(instrument, time.Hour),
		strategy.NameHarami:     harami.New(instrument, time.Hour),
		strategy.NameSMA10:      sma10.New(instrument, time.Hour),
		strategy.NameEngulfing:  engulfing.New(instrument, time.Hour),
		strategy.NameRSI:        rsi.New(instrument, time.Hour),
		strategy.NameRSIADX:     rsiadx.New(instrument, time.Hour),
	}
}

// randomCandles always returns the same candles, with trends in both directions.
func randomCandles(count int, duration time.Duration) (candles []*ohlc.OHLC) {
	random := rand.New(rand.NewSource(1))
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	price, trend := 10_000.0, 0.0
	for i := range count {
		if i%25 == 0 {
			trend = random.Float64()*20 - 10
		}
		candle := ohlc.New(instrument, start.Add(time.Duration(i)*duration), duration, false)
		for step := range 6 {
			price += trend + random.Float64()*60 - 30
			candle.NewPrice(decimal.NewFromFloat(price).Round(2), candle.Start.Add(time.Duration(step)*duration/6))
		}
		candle.ForceClose()
		candles = append(candles, candle)
	}
	return candles
}

// play sends the candles like the trader does. Each strategy sees its last 100 candles.
func play(s strategy.Strategy, open []broker.Position, onOrder func(broker.Order, []broker.Position, tick.Tick)) {
	candles := randomCandles(3000, s.GetCandleDuration())
	for i, candle := range candles {
		currentTick := candle.CloseTick()
		s.OnTick(currentTick)
		s.OnOrder(nil)
		s.OnPosition(open, nil)
		toOpen, _, toClose := s.OnCandle(candles[max(0, i-99) : i+1])
		for _, order := range toOpen {
			onOrder(order, toClose, currentTick)
		}
	}
}

func TestStrategies_PlaceSensibleOrders(t *testing.T) {
	for name, s := range strategies() {
		t.Run(name, func(t *testing.T) {
			assert.EqualStrings(t, name, s.Name())
			assert.True(t, s.String() != "")

			orders := 0
			play(s, nil, func(order broker.Order, _ []broker.Position, currentTick tick.Tick) {
				orders++
				assert.NoError(t, order.Valid())
				assert.EqualStrings(t, instrument, order.Instrument)
				below, above := order.StopLossPrice, order.TargetPrice
				if order.Direction == broker.BuyDirectionShort {
					below, above = above, below
				}
				if (!below.IsZero() && !below.LessThan(currentTick.Price())) || (!above.IsZero() && !above.GreaterThan(currentTick.Price())) {
					t.Errorf("target or stop loss on the wrong side of %s: %s", currentTick.Price(), order.String())
				}
			})
			assert.True(t, orders > 0)
		})
	}
}

func TestStrategies_NeverAddToAPosition(t *testing.T) {
	for _, direction := range []broker.BuyDirection{broker.BuyDirectionLong, broker.BuyDirectionShort} {
		for name, s := range strategies() {
			t.Run(name+" "+direction.String(), func(t *testing.T) {
				open := []broker.Position{{Reference: "1", Instrument: instrument, Size: 1, BuyDirection: direction, BuyPrice: decimal.NewFromInt(10_000)}}
				play(s, open, func(order broker.Order, toClose []broker.Position, _ tick.Tick) {
					if order.Direction == direction || len(toClose) != 1 {
						t.Fatalf("a position is still open: %s", order.String())
					}
				})
			})
		}
	}
}

func TestStrategies_CloseNothingAfterWarmUp(t *testing.T) {
	for name, s := range strategies() {
		t.Run(name, func(t *testing.T) {
			candles := randomCandles(int(s.GetWarmUpCandleAmount())+1, s.GetCandleDuration())
			for _, candle := range candles[1:] {
				s.OnWarmUpCandle(candle)
			}
			_, toClose, toClosePositions := s.OnCandle(candles[:1])
			assert.EqualInt(t, 0, len(toClose)+len(toClosePositions))
		})
	}
}
