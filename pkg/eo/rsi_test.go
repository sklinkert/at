package eo

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
)

func addCandle(overlay *EnvironmentOverlay, changeInPercent int64) {
	candle := ohlc.New("TEST", time.Now(), time.Hour, false)
	candle.NewPrice(decimal.NewFromInt(100), candle.Start)
	candle.NewPrice(decimal.NewFromInt(100+changeInPercent), candle.Start)
	candle.ForceClose()
	overlay.AddCandle(candle)
}

func TestRSI_NeedsAStrongerSignalAfterABiggerRise(t *testing.T) {
	for lastChange, want := range map[int64][2]float64{
		1:  {80, 20},
		12: {85, 15}, // exactly a quarter of the changes is smaller or equal
		20: {85, 15},
		25: {90, 10}, // half
		30: {90, 10},
		37: {95, 5}, // three quarters
		60: {95, 5},
	} {
		overlay := New()
		for change := int64(1); change <= 49; change++ {
			addCandle(overlay, change)
		}
		upper, lower := overlay.RSI()
		assert.EqualFloat64(t, 85, upper) // default until there are 50 candles
		assert.EqualFloat64(t, 15, lower)

		addCandle(overlay, lastChange)
		upper, lower = overlay.RSI()
		assert.EqualFloat64(t, want[0], upper)
		assert.EqualFloat64(t, want[1], lower)
	}
}
