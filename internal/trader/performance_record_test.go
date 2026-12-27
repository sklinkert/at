package trader

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
)

func closedPosition(direction broker.BuyDirection, buyPrice, sellPrice int64, boughtAfter, held time.Duration) broker.Position {
	return broker.Position{
		BuyDirection: direction,
		BuyPrice:     decimal.NewFromInt(buyPrice),
		SellPrice:    decimal.NewFromInt(sellPrice),
		BuyTime:      noon.Add(boughtAfter),
		SellTime:     noon.Add(boughtAfter + held),
		Size:         1,
	}
}

func recordOf(t *testing.T, positions ...broker.Position) *PerformanceRecord {
	t.Helper()
	tr := New(context.Background(), "BTC", "rev", WithBroker(&fakeBroker{closedPositions: positions}), WithStrategy(&fakeStrategy{}))
	record, err := tr.GetPerformanceRecord("")
	assert.NoError(t.Fatalf, err)
	return record
}

func TestGetPerformanceRecord(t *testing.T) {
	const long, short = broker.BuyDirectionLong, broker.BuyDirectionShort
	record := recordOf(t,
		closedPosition(long, 100, 110, 0, time.Hour),              // +10, +10%
		closedPosition(long, 100, 104, 1*time.Hour, time.Hour),    // +4
		closedPosition(long, 100, 95, 2*time.Hour, time.Hour),     // -5
		closedPosition(short, 100, 80, 3*time.Hour, time.Hour),    // +20, +25%
		closedPosition(short, 90, 100, 4*time.Hour, 2*time.Hour),  // -10, -10%
		closedPosition(short, 100, 102, 5*time.Hour, 2*time.Hour), // -2
		closedPosition(short, 100, 103, 6*time.Hour, time.Hour),   // -3
		closedPosition(long, 100, 100, 10*time.Hour, time.Hour),   // 0 counts as won
	)

	assert.EqualInt(t, 8, record.Trades)
	assert.EqualInt(t, 4, record.TradesLong)
	assert.EqualInt(t, 4, record.TradesShort)
	assert.EqualInt(t, 4, record.TradesWin)
	assert.EqualInt(t, 4, record.TradesLoss)
	assert.EqualInt(t, 1, record.TradesLossLong)
	assert.EqualInt(t, 3, record.TradesLossShort)
	assert.EqualFloat64(t, 50, record.TradesWinRationInPercent)
	assert.EqualInt(t, 3, int(record.MaxConsecutiveTradesLoss))

	assert.EqualFloat64(t, 140000, record.TotalPerformanceInPips)
	assert.EqualFloat64(t, 17500, record.AVGPerformanceInPips)
	assert.EqualFloat64(t, 200000, record.MaxWinInPips)
	assert.EqualFloat64(t, 25, record.MaxWinInPercent)
	assert.EqualFloat64(t, -100000, record.MaxLossInPips)
	assert.EqualFloat64(t, -10, record.MaxLossInPercent)

	assert.EqualStrings(t, "10h0m0s", record.TotalTimeInMarket.String())
	assert.EqualStrings(t, "1h15m0s", record.AVGTimeInMarket.String())
	assert.EqualFloat64(t, 4500, record.AVGTradeDurationInSeconds)
	assert.EqualFloat64(t, 100, record.TotalExposureInPercent)
	assert.EqualStrings(t, noon.String(), record.FirstTrade.String())
	assert.EqualStrings(t, noon.Add(10*time.Hour).String(), record.LastTrade.String())
	assert.EqualStrings(t, "rev_rev_strategy_fake", record.BacktestingID)
}

func TestGetPerformanceRecord_OnlyLosses(t *testing.T) {
	record := recordOf(t,
		closedPosition(broker.BuyDirectionLong, 100, 90, 0, time.Hour),
		closedPosition(broker.BuyDirectionLong, 100, 80, time.Hour, time.Hour),
	)
	assert.EqualInt(t, 0, record.TradesWin)
	assert.EqualFloat64(t, 0, record.MaxWinInPips)
	assert.EqualFloat64(t, -200000, record.MaxLossInPips)
	assert.EqualFloat64(t, -300000, record.TotalPerformanceInPips)
}

func TestGetPerformanceRecord_NeedsPositions(t *testing.T) {
	for _, b := range []*tradingBroker{{}, {closedErr: errBroker}} {
		tr := newTradingTrader(b, &tradingStrategy{duration: time.Minute})
		_, err := tr.GetPerformanceRecord("")
		assert.True(t, err != nil)
		assert.True(t, tr.SavePerformanceRecord("") != nil)
		tr.Summary()
	}
}
