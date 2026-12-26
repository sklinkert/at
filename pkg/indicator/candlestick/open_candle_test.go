package candlestick

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/ohlc"
)

func TestInsert_IgnoresOpenCandles(t *testing.T) {
	v := NewEngulfing()
	for i := int64(1); i <= 100; i++ {
		candle := ohlc.New("TEST", time.Now(), time.Hour, false)
		candle.NewPrice(decimal.NewFromInt(i), candle.Start)
		v.Insert(candle)
	}
	_, err := v.Value()
	assert.EqualErrors(t, indicator.ErrNotEnoughData, err)
}
