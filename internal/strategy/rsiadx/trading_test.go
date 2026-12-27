package rsiadx

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
)

const long, short = broker.BuyDirectionLong, broker.BuyDirectionShort

var noon = time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)

// candle has a high and a low that are 1 away from the price.
func candle(price float64) *ohlc.OHLC {
	c := ohlc.New("TEST", noon, time.Hour, false)
	for _, p := range []float64{price, price + 1, price - 1, price} {
		c.NewPrice(decimal.NewFromFloat(p), noon)
	}
	c.ForceClose()
	return c
}

func afterTrend(step float64) (s *RSIADX, price float64) {
	s, price = New("TEST", time.Hour), 1000
	for i := 0; i < int(s.GetWarmUpCandleAmount()); i++ {
		price += step
		s.OnWarmUpCandle(candle(price))
	}
	return s, price
}

func TestRSIADX_TradesAgainstAStrongTrend(t *testing.T) {
	s, price := afterTrend(10)
	toOpen, _, _ := s.OnCandle([]*ohlc.OHLC{candle(price)})
	assert.EqualInt(t.Fatalf, 1, len(toOpen))
	assert.True(t, toOpen[0].Direction == short)
	assert.EqualStrings(t, "1900", toOpen[0].TargetPrice.String())
	assert.EqualStrings(t, "2050", toOpen[0].StopLossPrice.String())

	s, price = afterTrend(-5)
	toOpen, _, _ = s.OnCandle([]*ohlc.OHLC{candle(price)})
	assert.EqualInt(t.Fatalf, 1, len(toOpen))
	assert.True(t, toOpen[0].Direction == long)
	assert.EqualStrings(t, "525", toOpen[0].TargetPrice.String())
	assert.EqualStrings(t, "487.5", toOpen[0].StopLossPrice.String())
}

func TestRSIADX_NoOrder(t *testing.T) {
	s, price := afterTrend(0)
	toOpen, _, _ := s.OnCandle([]*ohlc.OHLC{candle(price + 5)})
	assert.EqualInt(t, 0, len(toOpen)) // RSI is high, but there is no trend

	s, price = afterTrend(10)
	toOpen, _, _ = s.OnCandle([]*ohlc.OHLC{candle(price - 10)})
	assert.EqualInt(t, 0, len(toOpen)) // strong trend, but RSI is in the middle

	toOpen, _, _ = New("TEST", time.Hour).OnCandle([]*ohlc.OHLC{candle(1000)})
	assert.EqualInt(t, 0, len(toOpen))
}

func TestRSIADX_Exit(t *testing.T) {
	for name, tc := range map[string]struct {
		direction       broker.BuyDirection
		buyPrice, close float64
		age             time.Duration
		wantClose       int
		afterRestart    bool
	}{
		"long above the previous high":      {long, 200, 101.5, time.Hour, 1, false},
		"long at the previous high":         {long, 200, 101, time.Hour, 0, false},
		"short below the previous low":      {short, 50, 98.5, time.Hour, 1, false},
		"short at the previous low":         {short, 50, 99, time.Hour, 0, false},
		"old with profit":                   {long, 99, 100, 3 * time.Hour, 1, false},
		"old without profit":                {long, 100, 100, 3 * time.Hour, 0, false},
		"2 hours are not old":               {long, 99, 100, 2 * time.Hour, 0, false},
		"first candle after a restart":      {long, 200, 150, time.Hour, 0, true},
		"first candle after a restart, old": {long, 99, 100, 3 * time.Hour, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			s := New("TEST", time.Hour)
			s.OnPosition([]broker.Position{{
				BuyDirection: tc.direction, BuyPrice: decimal.NewFromFloat(tc.buyPrice), BuyTime: noon.Add(-tc.age), Size: 1,
			}}, nil)
			candles := []*ohlc.OHLC{candle(100), candle(tc.close)}
			if tc.afterRestart {
				candles = candles[1:]
			}
			toOpen, _, toClose := s.OnCandle(candles)
			assert.EqualInt(t, tc.wantClose, len(toClose))
			assert.EqualInt(t, 0, len(toOpen))
		})
	}
}
