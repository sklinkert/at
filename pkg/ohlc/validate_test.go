package ohlc

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
)

func newCandle(open, high, low, close int64) *OHLC {
	start := time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)
	candle := New("TEST", start, time.Hour, false)
	for i, price := range []int64{open, high, low, close} {
		candle.NewPrice(decimal.NewFromInt(price), start.Add(time.Duration(i)*time.Second))
	}
	return candle
}

func TestValidate(t *testing.T) {
	assert.NoError(t, newCandle(100, 110, 90, 105).Validate())
	assert.NoError(t, newCandle(100, 100, 100, 100).Validate())
	assert.ErrorIncludesMessage(t, "no data", New("TEST", time.Now(), time.Hour, false).Validate())

	for want, change := range map[string]func(*OHLC){
		"low is higher":           func(o *OHLC) { o.Low = decimal.NewFromInt(111) },
		"open is higher":          func(o *OHLC) { o.Open = decimal.NewFromInt(111) },
		"open is lower":           func(o *OHLC) { o.Open = decimal.NewFromInt(89) },
		"close is higher":         func(o *OHLC) { o.Close = decimal.NewFromInt(111) },
		"close is lower":          func(o *OHLC) { o.Close = decimal.NewFromInt(89) },
		"end is before start":     func(o *OHLC) { o.End = o.Start.Add(-1) },
		"instrument name is miss": func(o *OHLC) { o.Instrument = "" },
	} {
		candle := newCandle(100, 110, 90, 105)
		change(candle)
		assert.ErrorIncludesMessage(t, want, candle.Validate())
	}
}

func TestPerformance(t *testing.T) {
	candle := newCandle(100, 120, 90, 114)
	for want, got := range map[string]decimal.Decimal{
		"20":  candle.PerformanceFromOpenToHighAbsolute(),
		"-10": candle.PerformanceFromOpenToLowAbsolute(),
		"-5":  candle.ReversionPerformanceFromHighAbsolute(),
		"14":  candle.PerformanceInPercentage(),
		"30":  candle.VolatilityInPercentage(),
	} {
		assert.EqualStrings(t, want, got.String())
	}
	assert.EqualStrings(t, "1h30m0s", candle.Age(candle.Start.Add(90*time.Minute)).String())
}

func TestPerformance_PanicsWithoutPrices(t *testing.T) {
	empty := &OHLC{}
	for _, calculate := range []func() decimal.Decimal{
		empty.PerformanceFromOpenToHighAbsolute, empty.PerformanceFromOpenToLowAbsolute, empty.ReversionPerformanceFromHighAbsolute,
		empty.PerformanceInPercentage, empty.VolatilityInPercentage,
	} {
		func() {
			defer func() { assert.True(t, recover() != nil) }()
			calculate()
		}()
	}
}
