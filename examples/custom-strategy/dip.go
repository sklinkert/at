package main

import (
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/broker"
	"github.com/sklinkert/at/pkg/indicator/sma"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/strategy"
	"github.com/sklinkert/at/pkg/tick"
)

const smaCandles = 20

var _ strategy.Strategy = (*Dip)(nil)

// Dip buys when the price falls below its average.
type Dip struct {
	instrument     string
	candleDuration time.Duration
	sma            *sma.SMA
	openPositions  []broker.Position
}

func NewDip(instrument string, candleDuration time.Duration) *Dip {
	return &Dip{instrument: instrument, candleDuration: candleDuration, sma: sma.New(smaCandles)}
}

func (s *Dip) OnCandle(closedCandles []*ohlc.OHLC) (toOpen, toClose []broker.Order, toClosePositions []broker.Position) {
	candle := closedCandles[len(closedCandles)-1]
	s.sma.Insert(candle)

	average, err := s.sma.Value()
	if err != nil || len(s.openPositions) > 0 {
		return // not enough candles yet, or already invested
	}

	// Buy if the price is 0.1% below its average. Take profit at +0.2%, stop at -0.1%.
	if candle.Close.InexactFloat64() < average[sma.Value]*0.999 {
		target := candle.Close.Mul(decimal.NewFromFloat(1.002))
		stopLoss := candle.Close.Mul(decimal.NewFromFloat(0.999))
		toOpen = append(toOpen, broker.NewMarketOrder(broker.BuyDirectionLong, 1, s.instrument, target, stopLoss))
	}
	return
}

func (s *Dip) OnPosition(openPositions, _ []broker.Position) { s.openPositions = openPositions }
func (s *Dip) OnWarmUpCandle(candle *ohlc.OHLC)              { s.sma.Insert(candle) }
func (s *Dip) GetWarmUpCandleAmount() uint                   { return smaCandles }
func (s *Dip) GetCandleDuration() time.Duration              { return s.candleDuration }
func (s *Dip) OnTick(tick.Tick)                              {}
func (s *Dip) OnOrder([]broker.Order)                        {}
func (s *Dip) Name() string                                  { return "dip" }
func (s *Dip) String() string                                { return "dip: buy 0.1% below the average" }
