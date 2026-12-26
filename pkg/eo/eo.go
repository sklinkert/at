package eo

import (
	"fmt"
	"sort"

	ring "github.com/falzm/golang-ring"
	"github.com/sklinkert/at/pkg/ohlc"
)

// Environment Overlays
// Adapt strategy setup towards market current momentum

type EnvironmentOverlay struct {
	candles             ring.Ring
	priceChangesPercent ring.Ring
}

type RiskLevel int

const (
	minCandles = 50

	RLow RiskLevel = iota
	RModerate
	RHigh
	RExtreme

	DefaultRisk = RModerate
)

func New() *EnvironmentOverlay {
	candles := ring.Ring{}
	candles.SetCapacity(minCandles)

	priceChangesPercent := ring.Ring{}
	priceChangesPercent.SetCapacity(minCandles)

	return &EnvironmentOverlay{
		candles:             candles,
		priceChangesPercent: priceChangesPercent,
	}
}

func (eo *EnvironmentOverlay) AddCandle(candle *ohlc.OHLC) {
	closePrice, _ := candle.Close.Float64()
	eo.candles.Enqueue(closePrice)

	perfPercent, _ := candle.PerformanceInPercentage().Float64()
	eo.priceChangesPercent.Enqueue(perfPercent)
}

func (eo *EnvironmentOverlay) riskLevel() RiskLevel {
	var prices = eo.candles.Values()
	var priceChangesPercent = eo.priceChangesPercent.Values()
	if len(prices) < minCandles || len(priceChangesPercent) < minCandles {
		return DefaultRisk
	}

	var lastPriceChange = priceChangesPercent[len(prices)-1]
	var sortedPriceChanges = priceChangesPercent
	sort.Float64s(sortedPriceChanges)

	var (
		priceChangeQ1 = percentile(sortedPriceChanges, 25)
		priceChangeQ2 = percentile(sortedPriceChanges, 50)
		priceChangeQ3 = percentile(sortedPriceChanges, 75)
	)

	if lastPriceChange < priceChangeQ1 {
		return RLow
	} else if lastPriceChange < priceChangeQ2 {
		return RModerate
	} else if lastPriceChange < priceChangeQ3 {
		return RHigh
	} else {
		return RExtreme
	}
}

func (eo *EnvironmentOverlay) RSI() (upperThreshold, lowerThreshold float64) {
	var riskLevel = eo.riskLevel()

	switch riskLevel {
	case RLow:
		return 80, 20
	case RModerate:
		return 85, 15
	case RHigh:
		return 90, 10
	case RExtreme:
		return 95, 5
	default:
		panic(fmt.Sprintf("Unsupported risk level %d", int(riskLevel)))
	}
}

// percentile returns the value at the given percentile of an ascending list.
func percentile(sorted []float64, percent int) float64 {
	var pos = int(float64(len(sorted)) / float64(100) * float64(percent))
	if pos < 1 {
		pos = 1
	}
	return sorted[pos-1]
}
