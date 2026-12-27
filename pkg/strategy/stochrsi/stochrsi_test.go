package stochrsi

import (
	"math/rand"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/indicator/stochrsi"
	"github.com/sklinkert/at/pkg/ohlc"
)

func TestOnCandle_NoOrderWhenDIsZero(t *testing.T) {
	var strategy = New("test")
	var indicator = stochrsi.New(5, 2, 14)
	var random = rand.New(rand.NewSource(1))
	var noon = time.Date(2021, 1, 4, 12, 0, 0, 0, time.UTC)
	var price, previousK, zeros = 10000, 100.0, 0

	for i := 0; i < 500; i++ {
		price += random.Intn(41) - 20
		o := ohlc.New("test", noon, time.Hour, false)
		o.NewPrice(decimal.NewFromInt(int64(price)), o.Start)
		o.ForceClose()

		toOpen, _, _ := strategy.OnCandle([]*ohlc.OHLC{o})
		indicator.Insert(o)
		value, err := indicator.Value()
		if err != nil {
			continue
		}
		if value[stochrsi.ValueK] == 0 && previousK == 0 {
			zeros++
			assert.EqualInt(t, 0, len(toOpen))
		}
		previousK = value[stochrsi.ValueK]
	}
	assert.True(t, zeros > 0)
}
