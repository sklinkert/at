package sma

import (
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
	"testing"
	"time"
)

func TestSMA_Value(t *testing.T) {
	var sma20 = New(21)

	total := 0
	prices := 0
	now := time.Now()
	for i := 1; i < 22; i++ {
		o := ohlc.New("test", now, time.Minute, false)
		total += i
		prices++
		o.NewPrice(decimal.NewFromFloat(float64(i)), o.Start)
		o.ForceClose()
		sma20.Insert(o)
		if i < 20 {
			_, err := sma20.Value()
			assert.ErrorIncludesMessage(t, "not enough", err)
		}
	}

	sma20Value, err := sma20.Value()
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64(t, float64(total/prices), sma20Value[Value])
}

func TestSMA_AveragesLastCandles(t *testing.T) {
	var sma3 = New(3)
	for _, price := range []float64{50, 10, 20, 30} {
		o := ohlc.New("test", time.Now(), time.Minute, false)
		o.NewPrice(decimal.NewFromFloat(price), o.Start)
		o.ForceClose()
		sma3.Insert(o)
	}

	smaValue, err := sma3.Value()
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64(t, 20, smaValue[Value])
}
