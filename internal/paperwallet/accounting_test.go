package paperwallet

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
)

func buy(t *testing.T, pw *Paperwallet, direction broker.BuyDirection, size float64) broker.Position {
	t.Helper()
	_, err := pw.Buy(broker.NewMarketOrder(direction, size, "TEST", decimal.Zero, decimal.Zero))
	assert.NoError(t.Fatalf, err)
	open, err := pw.GetOpenPositions()
	assert.NoError(t.Fatalf, err)
	return open[len(open)-1]
}

func TestBalance(t *testing.T) {
	pw := New(WithInitialBalance(decimal.NewFromInt(500)))
	setPrice(pw, 100)
	long, short := buy(t, pw, broker.BuyDirectionLong, 2), buy(t, pw, broker.BuyDirectionShort, 1)
	setPrice(pw, 110)
	assert.EqualStrings(t, "500", pw.GetBalance().String())

	assert.NoError(t.Fatalf, pw.Sell(long))
	assert.EqualStrings(t, "520", pw.GetBalance().String())
	assert.NoError(t.Fatalf, pw.Sell(short))
	assert.EqualStrings(t, "510", pw.GetBalance().String())
	assert.EqualStrings(t, "500", pw.GetInitialBalance().String())

	assert.EqualErrors(t, broker.ErrPositionNotFound, pw.Sell(long))
	assert.EqualStrings(t, "510", pw.GetBalance().String())
}

func TestFeesAndSlippageAlwaysCostMoney(t *testing.T) {
	for _, direction := range []broker.BuyDirection{broker.BuyDirectionLong, broker.BuyDirectionShort} {
		pw := New(WithInitialBalance(decimal.NewFromInt(1000)), WithTradingFeePercent(decimal.NewFromInt(1)), WithSlippage(decimal.NewFromInt(2)))
		setPrice(pw, 100)
		assert.NoError(t.Fatalf, pw.Sell(buy(t, pw, direction, 1)))

		assert.EqualStrings(t, "994", pw.GetBalance().String()) // twice: 1 fee + 2 slippage
		assert.EqualStrings(t, "2", pw.totalTradingFee.String())
	}
}

func TestMaxSurgeAndDrawdown(t *testing.T) {
	pw := New()
	setPrice(pw, 100)
	buy(t, pw, broker.BuyDirectionLong, 1)
	for _, price := range []float64{100.5, 101, 100.7, 99.5, 98, 99} {
		setPrice(pw, price)
	}

	open, err := pw.GetOpenPositions()
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64(t, 10000, open[0].MaxSurge)
	assert.EqualFloat64(t, -20000, open[0].MaxDrawdown)
}

func TestLimitOrders(t *testing.T) {
	for name, tc := range map[string]struct {
		direction        broker.BuyDirection
		limit, nextPrice float64
		wantFilled       bool
	}{
		"long above limit":  {broker.BuyDirectionLong, 90, 91, false},
		"long at limit":     {broker.BuyDirectionLong, 90, 90, true},
		"long below limit":  {broker.BuyDirectionLong, 90, 89, true},
		"short below limit": {broker.BuyDirectionShort, 110, 109, false},
		"short at limit":    {broker.BuyDirectionShort, 110, 110, true},
		"short above limit": {broker.BuyDirectionShort, 110, 111, true},
	} {
		t.Run(name, func(t *testing.T) {
			pw := New()
			setPrice(pw, 100)
			_, err := pw.Buy(broker.NewLimitOrder(tc.direction, 1, "", decimal.Zero, decimal.Zero, decimal.NewFromFloat(tc.limit)))
			assert.NoError(t.Fatalf, err)
			setPrice(pw, tc.nextPrice)

			open, err := pw.GetOpenPositions()
			assert.NoError(t.Fatalf, err)
			assert.True(t, tc.wantFilled == (len(open) == 1))
			assert.True(t, tc.wantFilled == (len(pw.GetOpenOrders()) == 0))
		})
	}
}

func TestCancelOrder(t *testing.T) {
	pw := New()
	setPrice(pw, 100)
	id, err := pw.Buy(broker.NewLimitOrder(broker.BuyDirectionLong, 1, "", decimal.Zero, decimal.Zero, decimal.NewFromInt(90)))
	assert.NoError(t.Fatalf, err)
	assert.EqualStrings(t, id, pw.GetOpenOrders()[0].ID)

	assert.NoError(t, pw.CancelOrder(id))
	assert.EqualErrors(t, ErrOrderNotFound, pw.CancelOrder(id))
	setPrice(pw, 80)
	open, _ := pw.GetOpenPositions()
	assert.EqualInt(t, 0, len(open))
}

func TestBuy_RejectsBadOrders(t *testing.T) {
	const long, short = broker.BuyDirectionLong, broker.BuyDirectionShort
	pw := New()
	setPrice(pw, 100)
	for _, tc := range []struct {
		direction      broker.BuyDirection
		size, stopLoss float64
		wantAccepted   bool
	}{
		{long, 0, 90, false},
		{long, 1, 101, false},
		{long, 1, 100, true},
		{short, 1, 99, false},
		{short, 1, 100, true},
	} {
		_, err := pw.Buy(broker.NewMarketOrder(tc.direction, tc.size, "", decimal.Zero, decimal.NewFromFloat(tc.stopLoss)))
		assert.True(t, tc.wantAccepted == (err == nil))
	}
}

func TestPrintSummary(t *testing.T) {
	var log bytes.Buffer
	defer slog.SetDefault(slog.Default())
	pw := New(WithInitialBalance(decimal.NewFromInt(1000)))
	setPrice(pw, 100)
	position := buy(t, pw, broker.BuyDirectionLong, 1)

	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	pw.PrintSummary()
	assert.True(t, !strings.Contains(log.String(), "End Balance"))

	setPrice(pw, 107)
	assert.NoError(t.Fatalf, pw.Sell(position))
	pw.PrintSummary()
	assert.True(t, strings.Contains(log.String(), "End Balance: 1007"))
}
