package stochrsi

import (
	"math/rand"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/indicator/stochrsi"
	"github.com/sklinkert/at/pkg/ohlc"
)

// run feeds random prices and compares every decision with the rules of the strategy.
func run(t *testing.T, hour int, openPositions []broker.Position) (longs, shorts int) {
	s, indicator := New("test"), stochrsi.New(5, 2, 14)
	random := rand.New(rand.NewSource(1))
	at := time.Date(2021, 1, 4, hour, 0, 0, 0, time.UTC)
	price := 10000.0
	s.OnPosition(openPositions, nil)

	for i := 0; i < 1000; i++ {
		price += random.Float64()*40 - 20
		o := ohlc.New("test", at, time.Hour, false)
		o.NewPrice(decimal.NewFromFloat(price), at)
		o.ForceClose()

		toOpen, _, _ := s.OnCandle([]*ohlc.OHLC{o})
		indicator.Insert(o)
		value, err := indicator.Value()
		if err != nil {
			assert.EqualInt(t, 0, len(toOpen))
			continue
		}
		k, d := value[stochrsi.ValueK], value[stochrsi.ValueD]
		if len(toOpen) == 0 {
			continue
		}
		if toOpen[0].Direction == broker.BuyDirectionLong {
			longs++
			assert.True(t, k < 10 && d < 10)
			assert.EqualFloat64Tol(t, price*1.04, toOpen[0].TargetPrice.InexactFloat64(), 0.01)
			assert.EqualFloat64Tol(t, price*0.995, toOpen[0].StopLossPrice.InexactFloat64(), 0.01)
		} else {
			shorts++
			assert.True(t, k > 90 && d > 90)
			assert.EqualFloat64Tol(t, price*0.96, toOpen[0].TargetPrice.InexactFloat64(), 0.01)
			assert.EqualFloat64Tol(t, price*1.005, toOpen[0].StopLossPrice.InexactFloat64(), 0.01)
		}
	}
	return longs, shorts
}

func TestStochRSI_TradesAtTheExtremesDuringTheDay(t *testing.T) {
	for hour, wantTrades := range map[int]bool{9: false, 10: true, 20: true, 21: false} {
		longs, shorts := run(t, hour, nil)
		assert.True(t, wantTrades == (longs > 0))
		assert.True(t, wantTrades == (shorts > 0))
	}
}

func TestStochRSI_OnePositionAtATime(t *testing.T) {
	longs, shorts := run(t, 12, []broker.Position{{}})
	assert.EqualInt(t, 0, longs+shorts)
}
