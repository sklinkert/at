package broker

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
)

func TestOrder_Valid(t *testing.T) {
	valid := NewMarketOrder(BuyDirectionLong, 1, "", decimal.Zero, decimal.Zero)

	for name, tc := range map[string]struct {
		change    func(*Order)
		wantValid bool
	}{
		"long market":       {func(*Order) {}, true},
		"short market":      {func(o *Order) { o.Direction = BuyDirectionShort }, true},
		"limit":             {func(o *Order) { o.Type = OrderTypeLimit }, true},
		"tiny size":         {func(o *Order) { o.Size = 0.001 }, true},
		"zero size":         {func(o *Order) { o.Size = 0 }, false},
		"negative size":     {func(o *Order) { o.Size = -1 }, false},
		"unknown type":      {func(o *Order) { o.Type = 99 }, false},
		"unknown direction": {func(o *Order) { o.Direction = 99 }, false},
	} {
		t.Run(name, func(t *testing.T) {
			order := valid
			tc.change(&order)
			assert.True(t, tc.wantValid == (order.Valid() == nil))
		})
	}
}

func TestOrder_OptionalPrices(t *testing.T) {
	none := NewMarketOrder(BuyDirectionLong, 1, "", decimal.Zero, decimal.Zero)
	assert.True(t, !none.HasTargetPrice())
	assert.True(t, !none.HasStopLossPrice())

	both := NewMarketOrder(BuyDirectionLong, 1, "", decimal.NewFromInt(2), decimal.NewFromInt(1))
	assert.True(t, both.HasTargetPrice())
	assert.True(t, both.HasStopLossPrice())
}

func TestPosition_ClosedPerformance(t *testing.T) {
	long := Position{BuyDirection: BuyDirectionLong, BuyPrice: decimal.NewFromInt(300), SellPrice: decimal.NewFromInt(301), Size: 2}
	assert.EqualFloat64(t, 2, long.PerformanceAbsolute(decimal.Zero, decimal.Zero))
	assert.EqualFloat64Tol(t, 100.0/300, long.PerformanceInPercentage(decimal.Zero, decimal.Zero), 1e-9)
	assert.EqualFloat64(t, 0.33, long.PerformanceInPercentagePretty())

	short := Position{BuyDirection: BuyDirectionShort, BuyPrice: decimal.NewFromInt(90), SellPrice: decimal.NewFromInt(100), Size: 2}
	assert.EqualFloat64(t, -20, short.PerformanceAbsolute(decimal.Zero, decimal.Zero))
	assert.EqualFloat64(t, -10, short.PerformanceInPercentage(decimal.Zero, decimal.Zero))
}

func TestPosition_OpenPerformanceUsesTheSideItWouldCloseAt(t *testing.T) {
	bid, ask := decimal.NewFromInt(110), decimal.NewFromInt(120)

	long := Position{BuyDirection: BuyDirectionLong, BuyPrice: decimal.NewFromInt(100), Size: 1}
	assert.EqualFloat64(t, 10, long.PerformanceAbsolute(bid, ask))
	assert.EqualFloat64(t, 10, long.PerformanceInPercentage(bid, ask))

	short := Position{BuyDirection: BuyDirectionShort, BuyPrice: decimal.NewFromInt(150), Size: 1}
	assert.EqualFloat64(t, 30, short.PerformanceAbsolute(bid, ask))
	assert.EqualFloat64(t, 25, short.PerformanceInPercentage(bid, ask))
	assert.EqualFloat64(t, 0, short.PerformanceInPercentage(bid, decimal.Zero))
}

func TestPosition_Times(t *testing.T) {
	bought := time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)
	position := Position{BuyTime: bought, SellTime: bought.Add(time.Hour)}
	assert.EqualStrings(t, "1h0m0s", position.Duration().String())
	assert.EqualStrings(t, "2h0m0s", position.Age(bought.Add(2*time.Hour)).String())
}
