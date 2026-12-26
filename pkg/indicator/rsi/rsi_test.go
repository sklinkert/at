package rsi

import (
	"errors"
	"fmt"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/ohlc"
	"math/rand"
	"testing"
	"time"
)

func TestRSI_Value(t *testing.T) {
	var prices = []float64{14.5, 18.45, 12.75, 15.35, 13.05, 16.10, 12.20, 11.65, 13.25, 15.30, 14.85, 16.15, 19.05, 21.45, 17.55}
	var rsi14 = New(14)

	for i := len(prices) - 1; i >= 0; i-- {
		rsi14.Insert(generateCandle(prices[i]))
	}

	rsiValue, err := rsi14.Value()
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64(t, 45.83901773533423, rsiValue[Value])
}

func TestRSI_Value_Shift(t *testing.T) {
	var prices1 = []float64{15947.1, 15952.1, 15953.6, 15952.1, 15953.6, 15955.6, 15952.6, 15954.1, 15952.1, 15962.1, 15960.1, 15960, 15959.8, 15959, 15959.9}
	var prices2 = []float64{15948, 15947.1, 15952.1, 15953.6, 15952.1, 15953.6, 15955.6, 15952.6, 15954.1, 15952.1, 15962.1, 15960.1, 15960, 15959.8, 15959, 15959.9}

	var rsi1 = New(14)
	for _, price := range prices1 {
		rsi1.Insert(generateCandle(price))
	}
	rsiValue, err := rsi1.Value()
	fmt.Printf("rsi1 -> %f\n", rsiValue[Value])
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64Tol(t, 69.99999999999888, rsiValue[Value], 1e-12)

	var rsi2 = New(14)
	for _, price := range prices2 {
		rsi2.Insert(generateCandle(price))
	}
	rsiValue, err = rsi2.Value()
	fmt.Printf("rsi2 -> %f\n", rsiValue[Value])
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64Tol(t, 68.15212319178684, rsiValue[Value], 1e-12)
}

func TestRSI_OlderCandlesStopMattering(t *testing.T) {
	var random = rand.New(rand.NewSource(1))
	var short, long = New(14), New(14)

	for i := 0; i < 140; i++ {
		long.Insert(generateCandle(10 + random.Float64()*90))
	}
	for i := 0; i < 280; i++ {
		candle := generateCandle(10 + random.Float64()*90)
		short.Insert(candle)
		long.Insert(candle)
	}

	shortValue, err := short.Value()
	assert.NoError(t.Fatalf, err)
	longValue, err := long.Value()
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64Tol(t, longValue[Value], shortValue[Value], 1e-3)
}

func TestRSI_NotEnoughCandles(t *testing.T) {
	var rsiIndicator = New(14)
	rsiIndicator.Insert(generateCandle(1))
	rsiIndicator.Insert(generateCandle(2))
	_, err := rsiIndicator.Value()
	assert.EqualErrors(t, err, indicator.ErrNotEnoughData)
}

func generateCandle(price float64) *ohlc.OHLC {
	var o = ohlc.New("test", time.Now(), time.Minute, false)
	o.NewPrice(decimal.NewFromFloat(price), o.Start)
	o.ForceClose()
	return o
}

func TestRSI_FlatPrice(t *testing.T) {
	var rsiIndicator = New(14)
	for i := 0; i < 30; i++ {
		rsiIndicator.Insert(generateCandle(100))
	}

	rsiValue, err := rsiIndicator.Value()
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64(t, 50, rsiValue[Value])
}

func TestRSI_InvalidSize(t *testing.T) {
	var rsiIndicator = New(1)
	for i := 0; i < 30; i++ {
		rsiIndicator.Insert(generateCandle(float64(i)))
	}

	_, err := rsiIndicator.Value()
	assert.True(t, err != nil && !errors.Is(err, indicator.ErrNotEnoughData))
}
