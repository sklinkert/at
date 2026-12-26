package paperwallet

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
)

func setPrice(pw *Paperwallet, price float64) {
	p := decimal.NewFromFloat(price)
	pw.SetCurrenctPrice(tick.New("", time.Now(), p, p))
}

func TestTargetAndStopLossAreOptional(t *testing.T) {
	const long, short = broker.BuyDirectionLong, broker.BuyDirectionShort
	for name, tc := range map[string]struct {
		direction        broker.BuyDirection
		target, stopLoss float64
		nextPrice        float64
		wantSellPrice    string // empty: position stays open
	}{
		"long without target, stop loss hit":   {long, 0, 90, 89, "90"},
		"short without target, stop loss hit":  {short, 0, 110, 111, "110"},
		"long without target, price rises":     {long, 0, 90, 200, ""},
		"short without target, price falls":    {short, 0, 110, 10, ""},
		"long without stop loss, target hit":   {long, 110, 0, 111, "110"},
		"short without stop loss, target hit":  {short, 90, 0, 89, "90"},
		"long without stop loss, price falls":  {long, 110, 0, 1, ""},
		"short without stop loss, price rises": {short, 90, 0, 200, ""},
		"long without target and stop loss":    {long, 0, 0, 1, ""},
		"short without target and stop loss":   {short, 0, 0, 200, ""},
		"long exactly at target":               {long, 110, 90, 110, "110"},
		"long exactly at stop loss":            {long, 110, 90, 90, "90"},
		"short exactly at target":              {short, 90, 110, 90, "90"},
		"short exactly at stop loss":           {short, 90, 110, 110, "110"},
		"long between stop loss and target":    {long, 110, 90, 109, ""},
		"short between target and stop loss":   {short, 90, 110, 109, ""},
	} {
		t.Run(name, func(t *testing.T) {
			pw := New()
			setPrice(pw, 100)
			_, err := pw.Buy(broker.NewMarketOrder(tc.direction, 1, "", decimal.NewFromFloat(tc.target), decimal.NewFromFloat(tc.stopLoss)))
			assert.NoError(t.Fatalf, err)

			setPrice(pw, tc.nextPrice)

			closed, err := pw.GetClosedPositions()
			assert.NoError(t.Fatalf, err)
			if tc.wantSellPrice == "" {
				assert.EqualInt(t, 0, len(closed))
				return
			}
			assert.EqualInt(t.Fatalf, 1, len(closed))
			assert.EqualStrings(t, tc.wantSellPrice, closed[0].SellPrice.String())
		})
	}
}
