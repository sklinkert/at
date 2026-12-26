package stochrsi

import (
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/indicator/rsi"
	"github.com/sklinkert/at/pkg/ohlc"
	"math"
	"math/rand"
	"testing"
	"time"
)

func TestStochRSI_Value(t *testing.T) {
	var rsi20 = New(5, 2, 14)

	total := 0
	prices := 0
	now := time.Now()
	// One fall first: without any, RSI is 100 on every candle and StochRSI has no range to measure.
	first := ohlc.New("test", now, time.Minute, false)
	first.NewPrice(decimal.NewFromFloat(2), first.Start)
	first.ForceClose()
	rsi20.Insert(first)
	for i := 1; i < 100; i++ {
		o := ohlc.New("test", now, time.Minute, false)
		total += i
		prices++
		o.NewPrice(decimal.NewFromFloat(float64(i)), o.Start)
		o.ForceClose()
		rsi20.Insert(o)
	}

	rsi20Value, err := rsi20.Value()
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64(t, 100, rsi20Value[ValueK])

	assert.EqualFloat64(t, 100, rsi20Value[ValueD])
}

func TestStochRSI_Value_Down(t *testing.T) {
	var rsi20 = New(5, 2, 14)

	total := 0
	prices := 0
	now := time.Now()
	for i := 100; i > 0; i-- {
		o := ohlc.New("test", now, time.Minute, false)
		total += i
		prices++
		o.NewPrice(decimal.NewFromFloat(float64(i)), o.Start)
		o.ForceClose()
		rsi20.Insert(o)
	}

	rsi20Value, err := rsi20.Value()
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64(t, 0, rsi20Value[ValueK])
}

func TestStochRSI_FollowsNewestCandle(t *testing.T) {
	const fastK, fastD, size = 5, 2, 14
	var stochRSI = New(fastK, fastD, size)
	var rsi14 = rsi.New(size)
	var random = rand.New(rand.NewSource(1))
	var rsis, ks []float64

	for i := 1; i <= 200; i++ {
		o := ohlc.New("test", time.Now(), time.Minute, false)
		o.NewPrice(decimal.NewFromInt(int64(1000+random.Intn(100))), o.Start)
		o.ForceClose()
		stochRSI.Insert(o)
		rsi14.Insert(o)

		if rsiValue, err := rsi14.Value(); err == nil {
			rsis = append(rsis, rsiValue[rsi.Value])
		}
		if len(rsis) >= fastK {
			low, high := window(rsis, fastK)
			ks = append(ks, 100*(rsis[len(rsis)-1]-low)/(high-low))
		}

		value, err := stochRSI.Value()
		if len(ks) < fastD {
			assert.EqualErrors(t.Fatalf, indicator.ErrNotEnoughData, err)
			continue
		}
		assert.NoError(t.Fatalf, err)
		assert.True(t.Fatalf, math.Abs(value[ValueK]-ks[len(ks)-1]) < 1e-9)
		assert.True(t.Fatalf, math.Abs(value[ValueD]-(ks[len(ks)-1]+ks[len(ks)-2])/fastD) < 1e-9)
	}
}

// window returns the lowest and the highest of the last n values.
func window(values []float64, n int) (low, high float64) {
	low, high = math.Inf(1), math.Inf(-1)
	for _, value := range values[len(values)-n:] {
		low, high = math.Min(low, value), math.Max(high, value)
	}
	return low, high
}
