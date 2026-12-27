package candlestick

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/ohlc"
)

func TestEngulfing_Value(t *testing.T) {
	var tests = []struct {
		name                      string
		open1, close1, open2, cl2 float64
		expected                  float64
	}{
		{"bullish", 99, 98, 97, 100, 100},
		{"bullish, one end shared", 99, 98, 98, 100, 80},
		{"bearish", 98, 99, 100, 97, -100},
		{"bearish, one end shared", 98, 99, 99, 97, -80},
		{"inside the previous body, closing up", 100, 97, 98, 99, 0},
		{"inside the previous body, closing down", 97, 100, 99, 98, 0},
		{"same direction", 98, 99, 97, 100, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var engulfing = NewEngulfing()
			// once through the opening of the stream, once through its update
			for i := 0; i < 2; i++ {
				engulfing.Insert(generateCandle(98, 98))
				engulfing.Insert(generateCandle(test.open1, test.close1))
				engulfing.Insert(generateCandle(test.open2, test.cl2))

				value, err := engulfing.Value()
				assert.NoError(t.Fatalf, err)
				assert.EqualFloat64(t, test.expected, value[EngulfingValue])
			}
		})
	}
}

func TestEngulfing_NotEnoughCandles(t *testing.T) {
	var engulfing = NewEngulfing()
	engulfing.Insert(generateCandle(99, 98))
	engulfing.Insert(generateCandle(97, 100))
	_, err := engulfing.Value()
	assert.EqualErrors(t, err, indicator.ErrNotEnoughData)
}

func generateCandle(openPrice, closePrice float64) *ohlc.OHLC {
	var o = ohlc.New("test", time.Now(), time.Minute, false)
	o.NewPrice(decimal.NewFromFloat(openPrice), o.Start)
	o.NewPrice(decimal.NewFromFloat(closePrice), o.Start)
	o.ForceClose()
	return o
}
