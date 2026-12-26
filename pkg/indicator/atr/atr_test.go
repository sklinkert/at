package atr

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/ohlc"
)

func TestATR_Value(t *testing.T) {
	var atrIndicator = New(3)
	var tests = []struct {
		high, low, close float64
		expected         float64 // 0: not enough candles yet
	}{
		{10, 8, 9, 0},
		{12, 9, 11, 0},  // range 3
		{12, 11, 12, 0}, // range 1
		{17, 14, 15, 3}, // gap up: 17 - 12 = 5, (3 + 1 + 5) / 3
		{15, 9, 10, 4},  // range 6, (2 * 3 + 6) / 3
		{8, 6, 7, 4},    // gap down: 10 - 6 = 4, (2 * 4 + 4) / 3
	}
	for _, test := range tests {
		atrIndicator.Insert(generateCandle(test.high, test.low, test.close))

		atrValue, err := atrIndicator.Value()
		if test.expected == 0 {
			assert.EqualErrors(t, err, indicator.ErrNotEnoughData)
			continue
		}
		assert.NoError(t.Fatalf, err)
		assert.EqualFloat64Tol(t, test.expected, atrValue[Value], 1e-12)
	}
}

func generateCandle(high, low, closePrice float64) *ohlc.OHLC {
	var o = ohlc.New("test", time.Now(), time.Minute, false)
	for _, price := range []float64{high, low, closePrice} {
		o.NewPrice(decimal.NewFromFloat(price), o.Start)
	}
	o.ForceClose()
	return o
}
