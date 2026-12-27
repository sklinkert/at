package paperwallet

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
)

func TestCosts(t *testing.T) {
	const long, short = broker.BuyDirectionLong, broker.BuyDirectionShort
	for name, tc := range map[string]struct {
		direction           broker.BuyDirection
		nextBid, nextAsk    float64
		wantBuy, wantSell   string
		wantFee, wantProfit string
	}{
		// Bid 99, ask 100, fee 1%, slippage 0.5, size 2
		"long sold by the trader":  {long, 105, 106, "101.5", "103.45", "4.1", "3.9"},
		"long target":              {long, 110, 111, "101.5", "108.9", "4.2", "14.8"},
		"long stop loss":           {long, 90, 91, "101.5", "88.6", "3.8", "-25.8"},
		"short sold by the trader": {short, 94, 95, "97.51", "96.45", "3.88", "2.12"},
		"short target":             {short, 89, 90, "97.51", "90.9", "3.78", "13.22"},
		"short stop loss":          {short, 109, 110, "97.51", "111.6", "4.18", "-28.18"},
	} {
		t.Run(name, func(t *testing.T) {
			pw := New(WithInitialBalance(decimal.Zero), WithTradingFeePercent(decimal.NewFromInt(1)), WithSlippage(decimal.NewFromFloat(0.5)))
			quote := func(bid, ask float64) {
				pw.SetCurrenctPrice(tick.New("", time.Now(), decimal.NewFromFloat(bid), decimal.NewFromFloat(ask)))
			}
			target, stopLoss := decimal.NewFromInt(110), decimal.NewFromInt(90)
			if tc.direction == short {
				target, stopLoss = stopLoss, decimal.NewFromInt(110)
			}

			quote(99, 100)
			_, err := pw.Buy(broker.NewMarketOrder(tc.direction, 2, "", target, stopLoss))
			assert.NoError(t.Fatalf, err)
			quote(tc.nextBid, tc.nextAsk)
			pw.CloseAllOpenPositions()

			closed, err := pw.GetClosedPositions()
			assert.NoError(t.Fatalf, err)
			assert.EqualInt(t.Fatalf, 1, len(closed))
			assert.EqualStrings(t, tc.wantBuy, closed[0].BuyPrice.String())
			assert.EqualStrings(t, tc.wantSell, closed[0].SellPrice.String())
			assert.EqualStrings(t, tc.wantFee, pw.totalTradingFee.String())
			assert.EqualStrings(t, tc.wantProfit, pw.GetBalance().String())
		})
	}
}
