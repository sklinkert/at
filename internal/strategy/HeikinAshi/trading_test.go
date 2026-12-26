package heikinashi

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
)

// trade feeds one candle per step that moves the price by that amount and returns the last result.
func trade(ha *HeikinAshi, scale float64, steps ...int) (toOpen []broker.Order, toClose []broker.Position, price decimal.Decimal) {
	var candles []*ohlc.OHLC
	var last = 100.0
	for i, step := range steps {
		at := time.Date(2024, 1, 2, i, 0, 0, 0, time.UTC)
		c := ohlc.New("TEST", at, time.Hour, false)
		c.NewPrice(decimal.NewFromFloat(last*scale), at)
		last += float64(step)
		c.NewPrice(decimal.NewFromFloat(last*scale), at)
		c.ForceClose()
		candles = append(candles, c)

		price = c.Close
		ha.OnTick(tick.New("TEST", at, price, price))
		toOpen, _, toClose = ha.OnCandle(candles)
	}
	return toOpen, toClose, price
}

var (
	turnUp   = []int{-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, 3, 1}
	turnDown = []int{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, -3, -1}
)

func TestHeikinAshi_OpensThreePositionsWhenTheTrendTurns(t *testing.T) {
	for direction, steps := range map[broker.BuyDirection][]int{
		broker.BuyDirectionLong:  turnUp,
		broker.BuyDirectionShort: turnDown,
	} {
		toOpen, toClose, price := trade(New("TEST"), 1, steps...)
		assert.EqualInt(t.Fatalf, 3, len(toOpen))
		assert.EqualInt(t, 0, len(toClose))
		for _, order := range toOpen {
			assert.True(t, order.Direction == direction)
			isLong := direction == broker.BuyDirectionLong
			assert.True(t, isLong == order.TargetPrice.GreaterThan(price))
			assert.True(t, isLong == order.StopLossPrice.LessThan(price))
		}
	}
}

func TestHeikinAshi_StopLossIsAPercentageOfThePrice(t *testing.T) {
	for _, steps := range [][]int{turnUp, turnDown} {
		small, _, smallPrice := trade(New("TEST"), 1, steps...)
		big, _, bigPrice := trade(New("TEST"), 400, steps...)
		assert.EqualInt(t.Fatalf, 3, len(small))
		assert.EqualInt(t.Fatalf, 3, len(big))

		want := small[0].StopLossPrice.Div(smallPrice).InexactFloat64()
		assert.EqualFloat64Tol(t, want, big[0].StopLossPrice.Div(bigPrice).InexactFloat64(), 1e-6)
	}
}

func TestHeikinAshi_WaitsForAClearTurn(t *testing.T) {
	for name, steps := range map[string][]int{
		"already running trend": {1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1},
		"turn not confirmed":    {-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, 3},
		"previous trend short":  {1, 1, 1, 1, 1, 1, 1, 1, 1, -3, -1, 3, 1},
		"too few candles":       {-1, -1, -1, 3, 1},
	} {
		t.Run(name, func(t *testing.T) {
			toOpen, _, _ := trade(New("TEST"), 1, steps...)
			assert.EqualInt(t, 0, len(toOpen))
		})
	}
}

func TestHeikinAshi_OpenPositions(t *testing.T) {
	ha := New("TEST")
	ha.OnPosition([]broker.Position{{Reference: "old", BuyDirection: broker.BuyDirectionShort}}, nil)
	toOpen, toClose, _ := trade(ha, 1, turnUp...)
	assert.EqualInt(t, 3, len(toOpen))
	assert.EqualInt(t.Fatalf, 1, len(toClose))
	assert.EqualStrings(t, "old", toClose[0].Reference)

	ha = New("TEST")
	ha.OnPosition([]broker.Position{{BuyDirection: broker.BuyDirectionLong}}, nil)
	toOpen, toClose, _ = trade(ha, 1, turnUp...)
	assert.EqualInt(t, 0, len(toOpen)+len(toClose))
}
