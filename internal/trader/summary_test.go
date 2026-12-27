package trader

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
)

const long, short = broker.BuyDirectionLong, broker.BuyDirectionShort

func TestTrader_Summary(t *testing.T) {
	var log bytes.Buffer
	defer slog.SetDefault(slog.Default())
	b := &tradingBroker{fakeBroker: fakeBroker{closedPositions: []broker.Position{
		closedPosition(long, 100, 110, 0, time.Hour),
		closedPosition(long, 100, 101, time.Hour, time.Hour),
		closedPosition(short, 100, 125, 3*time.Hour, 2*time.Hour),
	}}}
	tr := newTradingTrader(b, &tradingStrategy{duration: time.Minute})
	tr.processTick(priceAt(noon))
	tr.processTick(priceAt(noon.Add(time.Minute)))

	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	tr.Summary()
	for _, want := range []string{
		"Candle duration: 1m0s",
		"Total positions: 3 (2 long, 1 short)",
		"Total time in market: 4h0m0s (80.00%)",
		"AVG time in market: 1h20m0s",
		"Profit positions: 2 (66.67%)",
		"Loss positions: 1\\\"", "Loss positions long: 0", "Loss positions short: 1",
		"Max win: 10.00% 10.00 (100000.00 pips)",
		"Max loss: -20.00% -25.00 (-250000.00 pips)",
		"Total performance: -14.00 (-140000.00 pips)",
	} {
		want = strings.ReplaceAll(want, `\"`, `"`)
		if !strings.Contains(log.String(), want) {
			t.Errorf("%q is missing in:\n%s", want, log.String())
		}
	}
}

func TestTrader_ProfitByNote(t *testing.T) {
	var log bytes.Buffer
	defer slog.SetDefault(slog.Default())
	first, second := closedPosition(long, 100, 110, 0, time.Hour), closedPosition(long, 100, 95, 0, time.Hour)
	first.Reference, second.Reference = "note", "note"
	tr := newTradingTrader(&tradingBroker{fakeBroker: fakeBroker{closedPositions: []broker.Position{first, second}}}, &tradingStrategy{duration: time.Minute})

	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	tr.printPositionPerformanceByNotes()
	assert.True(t, strings.Contains(log.String(), "2024-note 50000.00 pips"))
}

type orderRecorder struct{ orders []broker.Order }

func (r *orderRecorder) OnOrder(order broker.Order) { r.orders = append(r.orders, order) }

func TestTrader_ReportsOnlyAcceptedOrders(t *testing.T) {
	for wantOrders, executeErr := range map[int]error{2: nil, 0: errBroker} {
		recorder := &orderRecorder{}
		tr := newTradingTrader(&tradingBroker{executeErr: executeErr}, &tradingStrategy{duration: time.Minute})
		tr.orderSubscribers = append(tr.orderSubscribers, recorder)
		tr.processTick(priceAt(noon))
		tr.processTick(priceAt(noon.Add(time.Minute)))
		assert.EqualInt(t, wantOrders, len(recorder.orders))
	}
}

func TestTrader_TodayCandle(t *testing.T) {
	tr := newTradingTrader(&tradingBroker{}, &tradingStrategy{duration: time.Minute})
	tr.processTodayCandle(priceAt(noon))
	today := tr.today
	assert.EqualStrings(t, "24h0m0s", today.Duration.String())

	tr.processTodayCandle(priceAt(noon.Add(11 * time.Hour)))
	assert.True(t, tr.today == today)
	assert.True(t, !today.Closed())
	tr.processTodayCandle(priceAt(noon.Add(12 * time.Hour)))
	assert.True(t, tr.today != today)
	assert.True(t, today.Closed())
}

func TestTrader_flashCrashCheck_ChecksBothPrices(t *testing.T) {
	quote := func(bid, ask int64) tick.Tick {
		return tick.New("TEST", noon, decimal.NewFromInt(bid), decimal.NewFromInt(ask))
	}
	assert.NoError(t, flashCrashCheck(quote(1000, 1000), quote(1005, 995)))
	assert.True(t, flashCrashCheck(quote(1000, 1000), quote(1006, 1000)) != nil)
	assert.True(t, flashCrashCheck(quote(1000, 1000), quote(1000, 994)) != nil)
	assert.NoError(t, flashCrashCheck(quote(0, 0), quote(1000, 1000)))
}
