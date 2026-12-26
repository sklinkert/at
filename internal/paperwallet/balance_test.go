package paperwallet

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
)

func marketOrder(direction broker.BuyDirection, size float64) broker.Order {
	return broker.NewMarketOrder(direction, size, "", decimal.Zero, decimal.Zero)
}

func limitOrder(size, limit float64) broker.Order {
	return broker.NewLimitOrder(broker.BuyDirectionLong, size, "", decimal.Zero, decimal.Zero, decimal.NewFromFloat(limit))
}

func walletWithBalanceCheck(options ...Option) *Paperwallet {
	pw := New(append([]Option{WithInitialBalance(decimal.NewFromInt(1000)), WithBalanceCheck()}, options...)...)
	setPrice(pw, 100)
	return pw
}

func assertAffordable(t *testing.T, pw *Paperwallet, order broker.Order, want bool) {
	t.Helper()
	_, err := pw.Buy(order)
	if want {
		assert.NoError(t.Fatalf, err)
	} else {
		assert.True(t.Fatalf, errors.Is(err, ErrInsufficientBalance))
	}
}

func TestBalanceCheck_IsOffByDefault(t *testing.T) {
	pw := New(WithInitialBalance(decimal.NewFromInt(1)))
	setPrice(pw, 100)
	assertAffordable(t, pw, marketOrder(broker.BuyDirectionLong, 1), true)
}

func TestBalanceCheck_CountsOpenPositions(t *testing.T) {
	for _, direction := range []broker.BuyDirection{broker.BuyDirectionLong, broker.BuyDirectionShort} {
		assertAffordable(t, walletWithBalanceCheck(), marketOrder(direction, 10.01), false)

		pw := walletWithBalanceCheck()
		position := buy(t, pw, direction, 4)
		assertAffordable(t, pw, marketOrder(direction, 6.01), false)
		assertAffordable(t, pw, marketOrder(direction, 6), true)
		assertAffordable(t, pw, marketOrder(direction, 0.01), false)

		assert.NoError(t.Fatalf, pw.Sell(position))
		assertAffordable(t, pw, marketOrder(direction, 4), true)
	}
}

func TestBalanceCheck_IncludesFeeAndSlippage(t *testing.T) {
	for _, option := range []Option{WithTradingFeePercent(decimal.NewFromInt(1)), WithSlippage(decimal.NewFromInt(1))} {
		pw := walletWithBalanceCheck(option)
		assertAffordable(t, pw, marketOrder(broker.BuyDirectionLong, 10), false)
		assert.EqualStrings(t, "0", pw.totalTradingFee.String()) // a rejected order costs nothing
		assertAffordable(t, pw, marketOrder(broker.BuyDirectionLong, 9.9), true)
	}
}

func TestBalanceCheck_LimitOrders(t *testing.T) {
	pw := walletWithBalanceCheck()
	assertAffordable(t, pw, limitOrder(20, 50.01), false)
	assertAffordable(t, pw, limitOrder(20, 50), true)

	buy(t, pw, broker.BuyDirectionLong, 1) // the limit order can no longer be paid
	setPrice(pw, 50)

	open, err := pw.GetOpenPositions()
	assert.NoError(t.Fatalf, err)
	assert.EqualInt(t, 1, len(open))
	assert.EqualInt(t, 0, len(pw.GetOpenOrders()))
}
