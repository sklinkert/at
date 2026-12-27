package rsiadx

import (
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
)

func TestWarmUp_MatchesUninterruptedRun(t *testing.T) {
	const candleCount, candlesBetweenRestarts = 2000, 25
	var candles = randomCandles(candleCount)
	var uninterrupted = New("test", time.Hour)
	var warmUp = int(uninterrupted.GetWarmUpCandleAmount())

	for i, candle := range candles {
		uninterrupted.OnWarmUpCandle(candle)
		if i < 500 || i%candlesBetweenRestarts != 0 {
			continue
		}

		restarted := New("test", time.Hour)
		for _, warmUpCandle := range candles[i-warmUp+1 : i+1] {
			restarted.OnWarmUpCandle(warmUpCandle)
		}

		want, err := uninterrupted.getADX()
		assert.NoError(t.Fatalf, err)
		got, err := restarted.getADX()
		assert.NoError(t.Fatalf, err)
		if math.Abs(want-got) > 0.1 {
			t.Fatalf("candle %d: ADX is %f after a restart, want %f", i, got, want)
		}
	}
}

func randomCandles(count int) []*ohlc.OHLC {
	var random = rand.New(rand.NewSource(1))
	var start = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	var price = 30000.0
	var candles = make([]*ohlc.OHLC, 0, count)

	for i := 0; i < count; i++ {
		o := ohlc.New("test", start.Add(time.Duration(i)*time.Hour), time.Hour, false)
		for tick := 0; tick < 8; tick++ {
			price *= math.Exp(random.NormFloat64() * 0.002)
			o.NewPrice(decimal.NewFromFloat(price), o.Start)
		}
		o.ForceClose()
		candles = append(candles, o)
	}
	return candles
}
