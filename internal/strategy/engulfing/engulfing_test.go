package engulfing

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
)

func TestOnCandle_OpensOnEngulfing(t *testing.T) {
	var tests = []struct {
		name                      string
		open1, close1, open2, cl2 float64
		orders                    int
		direction                 broker.BuyDirection
	}{
		{"bullish engulfing", 99, 98, 97, 100, 1, broker.BuyDirectionShort},
		{"bearish engulfing", 102, 103, 104, 101, 1, broker.BuyDirectionLong},
		{"inside the previous body, closing up", 100, 97, 98, 99, 0, 0},
		{"inside the previous body, closing down", 100, 103, 102, 101, 0, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var strategy = New("test", time.Hour)
			var candles []*ohlc.OHLC
			for i := 0; i < smaCandles; i++ {
				candles = append(candles, generateCandle(100, 100))
				strategy.OnWarmUpCandle(candles[i])
			}

			candles = append(candles, generateCandle(test.open1, test.close1))
			toOpen, _, _ := strategy.OnCandle(candles)
			assert.EqualInt(t, 0, len(toOpen))

			candles = append(candles, generateCandle(test.open2, test.cl2))
			toOpen, _, _ = strategy.OnCandle(candles)
			assert.EqualInt(t, test.orders, len(toOpen))
			if len(toOpen) == 1 {
				assert.True(t, toOpen[0].Direction == test.direction)
			}
		})
	}
}

func generateCandle(openPrice, closePrice float64) *ohlc.OHLC {
	var wednesday = time.Date(2021, 1, 6, 12, 0, 0, 0, time.UTC)
	var o = ohlc.New("test", wednesday, time.Hour, false)
	o.NewPrice(decimal.NewFromFloat(openPrice), o.Start)
	o.NewPrice(decimal.NewFromFloat(closePrice), o.Start)
	o.ForceClose()
	return o
}
