package stoch

import (
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/indicator"
	"github.com/sklinkert/at/pkg/ohlc"
	"math"
	"math/rand"
	"testing"
	"time"
)

func TestStoch_Value(t *testing.T) {
	var stoch20 = New(14, 3)

	total := 0
	prices := 0
	now := time.Now()
	for i := 1; i < 100; i++ {
		o := ohlc.New("test", now, time.Minute, false)
		total += i
		prices++
		o.NewPrice(decimal.NewFromFloat(float64(i)), o.Start)
		o.ForceClose()
		stoch20.Insert(o)
	}

	stoch20Value, err := stoch20.Value()
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64(t, 100, stoch20Value[ValueK])

	assert.EqualFloat64(t, 100, stoch20Value[ValueD])
}

func TestStoch_Value_Down(t *testing.T) {
	var stoch20 = New(14, 3)

	total := 0
	prices := 0
	now := time.Now()
	for i := 100; i > 0; i-- {
		o := ohlc.New("test", now, time.Minute, false)
		total += i
		prices++
		o.NewPrice(decimal.NewFromFloat(float64(i)), o.Start)
		o.ForceClose()
		stoch20.Insert(o)
	}

	stoch20Value, err := stoch20.Value()
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64(t, 0, stoch20Value[ValueK])
}

func TestStoch_FollowsNewestCandle(t *testing.T) {
	const fastK, fastD = 14, 3
	var stochIndicator = New(fastK, fastD)
	var random = rand.New(rand.NewSource(1))
	var highs, lows, ks []float64

	for i := 1; i <= 200; i++ {
		o := ohlc.New("test", time.Now(), time.Hour, false)
		for tick := 0; tick < 4; tick++ {
			o.NewPrice(decimal.NewFromInt(int64(1000+random.Intn(100))), o.Start)
		}
		o.ForceClose()
		stochIndicator.Insert(o)

		highs = append(highs, o.High.InexactFloat64())
		lows = append(lows, o.Low.InexactFloat64())
		if i >= fastK {
			low, _ := window(lows, fastK)
			_, high := window(highs, fastK)
			ks = append(ks, 100*(o.Close.InexactFloat64()-low)/(high-low))
		}

		value, err := stochIndicator.Value()
		if i < fastK+fastD-1 {
			assert.EqualErrors(t.Fatalf, indicator.ErrNotEnoughData, err)
			continue
		}
		assert.NoError(t.Fatalf, err)
		k, d := ks[len(ks)-1], (ks[len(ks)-1]+ks[len(ks)-2]+ks[len(ks)-3])/fastD
		assert.True(t.Fatalf, math.Abs(value[ValueK]-k) < 1e-9)
		assert.True(t.Fatalf, math.Abs(value[ValueD]-d) < 1e-9)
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
