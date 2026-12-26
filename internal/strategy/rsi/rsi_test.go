package rsi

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

func candle(price float64) *ohlc.OHLC {
	c := ohlc.New("TEST", noon, time.Hour, false)
	c.NewPrice(decimal.NewFromFloat(price), noon)
	c.ForceClose()
	return c
}

// withRSI returns a strategy whose RSI is at the given value after a candle at 1000.
func withRSI(value float64) *RSI {
	s := New("TEST", time.Hour)
	gains, losses := value, 100-value
	price := 1000 - gains + losses
	for i := 0; i <= rsiSize-2; i++ {
		s.OnWarmUpCandle(candle(price))
	}
	s.OnWarmUpCandle(candle(price + gains))
	return s
}

func TestRSI_Entry(t *testing.T) {
	for name, tc := range map[string]struct {
		rsi       float64
		want      int
		direction broker.BuyDirection
	}{
		"low":         {24.9, 1, long},
		"lower limit": {25, 1, long},
		"above low":   {25.1, 0, long},
		"below high":  {74.9, 0, short},
		"upper limit": {75, 1, short},
		"high":        {75.1, 1, short},
	} {
		t.Run(name, func(t *testing.T) {
			toOpen, _, toClose := withRSI(tc.rsi).OnCandle([]*ohlc.OHLC{candle(1000)})
			assert.EqualInt(t.Fatalf, tc.want, len(toOpen))
			assert.EqualInt(t, 0, len(toClose))
			if tc.want == 1 {
				assertOrder(t, toOpen[0], tc.direction)
			}
		})
	}
}

func assertOrder(t *testing.T, order broker.Order, direction broker.BuyDirection) {
	t.Helper()
	target, stopLoss := "1002", "994"
	if direction == short {
		target, stopLoss = "998", "1006"
	}
	assert.True(t, order.Direction == direction)
	assert.EqualStrings(t, target, order.TargetPrice.String())
	assert.EqualStrings(t, stopLoss, order.StopLossPrice.String())
	assert.EqualFloat64(t, 1, order.Size)
}

func TestRSI_NeedsWarmUp(t *testing.T) {
	toOpen, _, toClose := New("TEST", time.Hour).OnCandle([]*ohlc.OHLC{candle(1000)})
	assert.EqualInt(t, 0, len(toOpen)+len(toClose))
}

func TestRSI_OpenPosition(t *testing.T) {
	for name, tc := range map[string]struct {
		direction           broker.BuyDirection
		rsi, buyPrice       float64
		age                 time.Duration
		wantClose, wantOpen int
	}{
		"long turns short":        {long, 80, 1100, time.Hour, 1, 1},
		"long stays":              {long, 20, 1100, time.Hour, 0, 0},
		"short turns long":        {short, 20, 900, time.Hour, 1, 1},
		"short stays":             {short, 80, 900, time.Hour, 0, 0},
		"old with profit":         {long, 50, 999, 3 * time.Hour, 1, 0},
		"old without profit":      {long, 50, 1000, 3 * time.Hour, 0, 0},
		"2 hours are not old yet": {long, 50, 999, 2 * time.Hour, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := withRSI(tc.rsi)
			s.OnPosition([]broker.Position{{
				BuyDirection: tc.direction, BuyPrice: decimal.NewFromFloat(tc.buyPrice), BuyTime: noon.Add(-tc.age), Size: 1,
			}}, nil)
			toOpen, _, toClose := s.OnCandle([]*ohlc.OHLC{candle(1000)})
			assert.EqualInt(t, tc.wantClose, len(toClose))
			assert.EqualInt(t.Fatalf, tc.wantOpen, len(toOpen))
			if tc.wantOpen == 1 && tc.direction == long {
				assertOrder(t, toOpen[0], short)
			} else if tc.wantOpen == 1 {
				assertOrder(t, toOpen[0], long)
			}
		})
	}
}
