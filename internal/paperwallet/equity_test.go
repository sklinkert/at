package paperwallet

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
)

var monday = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

func TestRiskFigures_DrawdownIncludesOpenPositions(t *testing.T) {
	pw := New(WithInitialBalance(decimal.NewFromInt(1000)))
	setPrice(pw, 100)
	long := buy(t, pw, broker.BuyDirectionLong, 5)
	setPrice(pw, 150) // 1250
	setPrice(pw, 50)  // 750
	setPrice(pw, 140) // 1200
	assert.NoError(t.Fatalf, pw.Sell(long))
	buy(t, pw, broker.BuyDirectionShort, 1)
	setPrice(pw, 340) // 1000

	risk := pw.RiskFigures()
	assert.EqualFloat64(t, 500, risk.MaxDrawdown)
	assert.EqualFloat64(t, 40, risk.MaxDrawdownInPercent)
	assert.True(t, risk.SharpeRatio == nil)
}

func TestRiskFigures_DrawdownIncludesCostsOfTheLastSale(t *testing.T) {
	pw := New(WithInitialBalance(decimal.NewFromInt(1000)), WithSlippage(decimal.NewFromInt(10)))
	setPrice(pw, 100)
	assert.EqualFloat64(t, 0, pw.RiskFigures().MaxDrawdown)
	assert.NoError(t.Fatalf, pw.Sell(buy(t, pw, broker.BuyDirectionLong, 1)))
	assert.EqualFloat64(t, 20, pw.RiskFigures().MaxDrawdown)
	assert.EqualFloat64(t, 2, pw.RiskFigures().MaxDrawdownInPercent)
}

func TestRiskFigures_WithoutMoney(t *testing.T) {
	pw := New(WithInitialBalance(decimal.Zero))
	for day := range 40 {
		pw.SetCurrenctPrice(tick.New("", monday.AddDate(0, 0, day), decimal.NewFromInt(1), decimal.NewFromInt(1)))
	}
	risk := pw.RiskFigures()
	assert.EqualFloat64(t, 0, risk.MaxDrawdownInPercent)
	assert.True(t, risk.SharpeRatio == nil)
}

// equityAfter changes by gain on every second day, starting with the first.
func equityAfter(days int, gain float64) equityCurve {
	equity := 1000.0
	curve := newEquityCurve(equity)
	for day := range days {
		curve.add(monday.AddDate(0, 0, day), equity)
		if day%2 == 0 {
			equity *= 1 + gain
		}
		curve.add(monday.AddDate(0, 0, day).Add(23*time.Hour), equity)
	}
	return curve
}

func TestSharpeRatio(t *testing.T) {
	assert.True(t, equityAfter(29, 0.01).sharpeRatio() == nil)
	assert.True(t, equityAfter(30, 0).sharpeRatio() == nil)

	// Mean 0.5%, deviation 0.5% * sqrt(30/29), 365 days per year
	assert.EqualFloat64Tol(t, 18.783858, *equityAfter(30, 0.01).sharpeRatio(), 0.00001)
	assert.EqualFloat64Tol(t, -18.783858, *equityAfter(30, -0.01).sharpeRatio(), 0.00001)
}

func TestSharpeRatio_DaysWithoutPricesCount(t *testing.T) {
	withGaps, complete := newEquityCurve(1000), newEquityCurve(1000)
	equity := 1000.0
	for day := range 40 {
		weekend := day%7 >= 5
		if !weekend {
			equity += float64(day%3) * 10
			withGaps.add(monday.AddDate(0, 0, day), equity)
		}
		complete.add(monday.AddDate(0, 0, day), equity)
	}
	assert.EqualInt(t, 39, complete.days)
	assert.EqualInt(t, complete.days, withGaps.days)
	assert.EqualFloat64Tol(t, *complete.sharpeRatio(), *withGaps.sharpeRatio(), 0.00001)
}
