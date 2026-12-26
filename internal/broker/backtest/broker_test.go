package backtest

import (
	"encoding/csv"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/internal/paperwallet"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
)

func newBacktest(t *testing.T) (b *Backtest, setPrice func(float64)) {
	t.Chdir(t.TempDir()) // the result file is written into the working directory
	b = New("TEST", time.Time{}, time.Time{}, paperwallet.New())
	at := time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)
	return b, func(value float64) {
		at = at.Add(time.Minute)
		price := decimal.NewFromFloat(value)
		b.paperwallet.SetCurrenctPrice(tick.New("TEST", at, price, price))
	}
}

func price(value float64) decimal.Decimal { return decimal.NewFromFloat(value) }

func TestBacktest_Orders(t *testing.T) {
	b, setPrice := newBacktest(t)
	setPrice(100)
	_, err := b.Buy(broker.NewMarketOrder(broker.BuyDirectionLong, 1, "TEST", decimal.Zero, decimal.Zero))
	assert.NoError(t.Fatalf, err)
	open, _ := b.GetOpenPositionsByInstrument("TEST")
	assert.EqualInt(t.Fatalf, 1, len(open))
	position, err := b.GetOpenPosition(open[0].Reference)
	assert.NoError(t.Fatalf, err)
	assert.NoError(t.Fatalf, b.Sell(position))
	open, _ = b.GetOpenPositions()
	assert.EqualInt(t, 0, len(open))

	id, err := b.Buy(broker.NewLimitOrder(broker.BuyDirectionLong, 1, "TEST", decimal.Zero, decimal.Zero, price(90)))
	assert.NoError(t.Fatalf, err)
	assert.NoError(t.Fatalf, b.CancelOrder(id))
	orders, _ := b.GetOpenOrders()
	assert.EqualInt(t, 0, len(orders))
}

func TestBacktest_WriteCSV(t *testing.T) {
	b, setPrice := newBacktest(t)
	for _, order := range []broker.Order{
		broker.NewMarketOrder(broker.BuyDirectionLong, 1, "TEST", price(103), price(99)),
		broker.NewMarketOrder(broker.BuyDirectionShort, 2, "TEST", price(95), price(102)),
	} {
		setPrice(100)
		_, err := b.Buy(order)
		assert.NoError(t.Fatalf, err)
	}
	setPrice(101)
	b.paperwallet.CloseAllOpenPositions()
	b.writeCSV()

	file, err := os.Open("results/backtesting_result.csv")
	assert.NoError(t.Fatalf, err)
	defer func() { _ = file.Close() }()
	rows, err := csv.NewReader(file).ReadAll()
	assert.NoError(t.Fatalf, err)

	// times are in Berlin time; columns 9 to 14 are pips: target, stop loss, result, total result
	assert.EqualInt(t.Fatalf, 3, len(rows))
	assert.EqualStrings(t, "1,Tuesday,2024-01-02 13:01:00,2024-01-02 13:03:00,Long,1.0,100,101,103,99,30000,10000,10000,10000", strings.Join(rows[1][:14], ","))
	assert.EqualStrings(t, "2,Tuesday,2024-01-02 13:02:00,2024-01-02 13:03:00,Short,2.0,100,101,95,102,50000,20000,-20000,-10000", strings.Join(rows[2][:14], ","))
}
