package ig

import (
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/igmarkets"
)

var noon = time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)

func order(direction broker.BuyDirection, target, stopLoss float64) broker.Order {
	order := broker.NewMarketOrder(direction, 2.5, epic, decimal.NewFromFloat(target), decimal.NewFromFloat(stopLoss))
	order.CurrencyCode = "EUR"
	return order
}

func TestGetOpenOrders_DoesNotStopTheTrader(t *testing.T) {
	b, _ := newTestBroker(t)
	orders, err := b.GetOpenOrders()
	assert.NoError(t, err)
	assert.EqualInt(t, 0, len(orders))
}

func TestBuy_SendsTheOrder(t *testing.T) {
	keys := []string{"method", "epic", "direction", "size", "orderType", "currencyCode", "forceOpen", "limitLevel", "stopLevel"}
	for want, order := range map[string]broker.Order{
		"POST " + epic + " BUY 2.5 MARKET EUR true 1.2 1":       order(broker.BuyDirectionLong, 1.2, 1),
		"POST " + epic + " SELL 2.5 MARKET EUR true 1 1.2":      order(broker.BuyDirectionShort, 1, 1.2),
		"POST " + epic + " BUY 2.5 MARKET EUR true <nil> <nil>": order(broker.BuyDirectionLong, 0, 0),
	} {
		b, s := newTestBroker(t)
		reference, err := b.Buy(order)
		assert.NoError(t.Fatalf, err)
		assert.EqualStrings(t, "REF1", reference)
		assert.EqualStrings(t, want, s.lastOrder(keys...))
	}
}

func TestBuyMarket_ReturnsThePosition(t *testing.T) {
	b, s := newTestBroker(t)
	s.confirmFailures = 2
	_, position, err := b.BuyMarket(order(broker.BuyDirectionShort, 1.2, 1))
	assert.NoError(t.Fatalf, err)
	assert.EqualStrings(t, "DEAL1:REF1 "+epic+" Short 1.1 1.2 1 2.5", fmt.Sprint(position.Reference, " ", position.Instrument, " ",
		position.BuyDirection, " ", position.BuyPrice, " ", position.TargetPrice, " ", position.StopLossPrice, " ", position.Size))
	assert.EqualInt(t, 1, s.count("/positions/otc"))
}

func TestBuy_Fails(t *testing.T) {
	b, s := newTestBroker(t)
	_, err := b.Buy(broker.NewLimitOrder(broker.BuyDirectionLong, 1, epic, decimal.Zero, decimal.Zero, decimal.NewFromInt(1)))
	assert.ErrorIncludesMessage(t, "not supported", err)
	assert.EqualInt(t, 0, s.count("/positions/otc"))

	s.failPath = "/positions/otc"
	_, err = b.Buy(order(broker.BuyDirectionLong, 0, 0))
	assert.ErrorIncludesMessage(t, "refused", err)
	s.failPath = ""

	s.confirmation = body{"dealStatus": "REJECTED", "status": nil, "reason": "INSUFFICIENT_FUNDS"}
	_, err = b.Buy(order(broker.BuyDirectionLong, 0, 0))
	assert.ErrorIncludesMessage(t, "INSUFFICIENT_FUNDS", err)

	s.confirmation = body{"dealStatus": "ACCEPTED", "status": "OPEN", "affectedDeals": []body{}}
	_, err = b.Buy(order(broker.BuyDirectionLong, 0, 0))
	assert.ErrorIncludesMessage(t, "no deal", err)
}

func TestBuy_GivesUpWithoutConfirmation(t *testing.T) {
	b, s := newTestBroker(t)
	s.failPath = "/confirms/"
	failed := make(chan error)
	go func() {
		_, err := b.Buy(order(broker.BuyDirectionLong, 0, 0))
		failed <- err
	}()
	select {
	case err := <-failed:
		assert.ErrorIncludesMessage(t, "confirm", err)
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting for the confirmation")
	}
	assert.EqualInt(t, 1, s.count("/positions/otc"))
}

func TestBuy_ShowsTheNewPositionAtOnce(t *testing.T) {
	for _, confirmed := range []bool{true, false} {
		b, s := newTestBroker(t)
		positions, _ := b.GetOpenPositions()
		assert.EqualInt(t, 0, len(positions))
		s.positions = []body{openPosition("BUY")}
		if !confirmed {
			s.confirmation = body{"dealStatus": "REJECTED"}
		}
		_, _ = b.Buy(order(broker.BuyDirectionLong, 0, 0))
		positions, _ = b.GetOpenPositions()
		assert.EqualInt(t, 1, len(positions))
	}
}

func TestSell_ClosesTheWholePosition(t *testing.T) {
	for direction, want := range map[string]string{"BUY": "POSTDELETE DEAL1 SELL 2.5 MARKET", "SELL": "POSTDELETE DEAL1 BUY 2.5 MARKET"} {
		b, s := newTestBroker(t)
		s.positions = []body{openPosition(direction)}
		position, err := b.GetOpenPosition("REF1")
		assert.NoError(t.Fatalf, err)

		s.positions = nil
		s.confirmation = body{"dealStatus": "ACCEPTED", "status": "CLOSED"}
		s.confirmFailures = 2
		assert.NoError(t.Fatalf, b.Sell(position))
		assert.EqualStrings(t, want, s.lastOrder("method", "dealId", "direction", "size", "orderType"))
		positions, _ := b.GetOpenPositions()
		assert.EqualInt(t, 0, len(positions))
	}
}

func TestSell_Fails(t *testing.T) {
	b, s := newTestBroker(t)
	position := broker.Position{Reference: "DEAL1:REF1", Size: 1}

	s.confirmation = body{"dealStatus": "REJECTED", "reason": "MARKET_CLOSED"}
	assert.ErrorIncludesMessage(t, "MARKET_CLOSED", b.Sell(position))

	s.failPath = "/positions/otc"
	assert.ErrorIncludesMessage(t, "refused", b.Sell(position))
	assert.ErrorIncludesMessage(t, "direction", b.Sell(broker.Position{BuyDirection: 7}))
}

func TestGetOpenPositions(t *testing.T) {
	b, s := newTestBroker(t)
	other := openPosition("SELL")
	other["market"] = body{"epic": "other"}
	s.positions = []body{openPosition("BUY"), other}

	positions, err := b.GetOpenPositionsByInstrument(epic)
	assert.NoError(t.Fatalf, err)
	assert.EqualInt(t.Fatalf, 1, len(positions))
	position := positions[0]
	assert.EqualStrings(t, "DEAL1:REF1 Long 1.1 1.2 1 2.5", fmt.Sprint(position.Reference, " ", position.BuyDirection, " ",
		position.BuyPrice, " ", position.TargetPrice, " ", position.StopLossPrice, " ", position.Size))
	assert.EqualTime(t, noon, position.BuyTime)

	positions, _ = b.GetOpenPositions()
	assert.EqualInt(t.Fatalf, 2, len(positions))
	assert.EqualStrings(t, "Short", positions[1].BuyDirection.String())
	assert.EqualInt(t, 1, s.count("/positions/")) // cached
	b.openPositionsLastChecked = time.Now().Add(-openPositionsRefreshInterval)
	_, _ = b.GetOpenPositions()
	assert.EqualInt(t, 2, s.count("/positions/"))

	_, err = b.GetOpenPosition("other")
	assert.EqualErrors(t, broker.ErrPositionNotFound, err)
}

func TestGetOpenPositions_Fails(t *testing.T) {
	wrongDirection, wrongTime := openPosition("UP"), openPosition("BUY")
	wrongTime["position"].(body)["createdDateUTC"] = "today"
	for want, position := range map[string]body{"unexpected buy direction": wrongDirection, "cannot parse CreatedDateUTC": wrongTime} {
		b, s := newTestBroker(t)
		s.positions = []body{position}
		_, err := b.GetOpenPositions()
		assert.ErrorIncludesMessage(t, want, err)
	}

	b, s := newTestBroker(t)
	s.failPath = "/positions/"
	_, err := b.GetOpenPosition("REF1")
	assert.ErrorIncludesMessage(t, "refused", err)
	_, err = b.GetOpenPositionsByInstrument(epic)
	assert.ErrorIncludesMessage(t, "refused", err)
}

func TestGetClosedPositions(t *testing.T) {
	b, s := newTestBroker(t)
	closed := func(size string) body {
		return body{"reference": "R", "instrumentName": "EUR/USD", "openLevel": "1.10", "closeLevel": "1.05", "size": size,
			"openDateUtc": "2024-01-02T12:00:00", "dateUtc": "2024-01-02T13:00:00"}
	}
	s.transactions = []body{closed("+2.5"), closed("-2"), {"cashTransaction": true, "openLevel": "-", "closeLevel": "0", "size": "-"}}

	positions, err := b.GetClosedPositions()
	assert.NoError(t.Fatalf, err)
	assert.EqualInt(t.Fatalf, 2, len(positions))
	assert.EqualFloat64Tol(t, -0.125, positions[0].PerformanceAbsolute(decimal.Zero, decimal.Zero), 0.0001)
	assert.EqualFloat64Tol(t, 0.1, positions[1].PerformanceAbsolute(decimal.Zero, decimal.Zero), 0.0001)
	assert.EqualTime(t, noon, positions[0].BuyTime)
	assert.EqualTime(t, noon.Add(time.Hour), positions[0].SellTime)

	_, _ = b.GetClosedPositions()
	assert.EqualInt(t, 1, s.count("/history/transactions")) // cached
}

func TestGetClosedPositions_Fails(t *testing.T) {
	b, s := newTestBroker(t)
	s.failPath = "/history"
	_, err := b.GetClosedPositions()
	assert.ErrorIncludesMessage(t, "refused", err)

	s.failPath = ""
	for _, field := range []string{"openDateUtc", "dateUtc", "openLevel", "closeLevel", "size"} {
		transaction := body{"openLevel": "1", "closeLevel": "1", "size": "+1", "openDateUtc": "2024-01-02T12:00:00", "dateUtc": "2024-01-02T13:00:00"}
		transaction[field] = "x"
		s.transactions = []body{transaction}
		_, err = b.GetClosedPositions()
		assert.ErrorIncludesMessage(t, "cannot parse", err)
	}
}

func TestToTick(t *testing.T) {
	market := func(age time.Duration, bid, ask float64) igmarkets.LightStreamerTick {
		return igmarkets.LightStreamerTick{Epic: epic, Time: noon.Add(-age), Bid: bid, Ask: ask}
	}
	for _, age := range []time.Duration{0, 5 * time.Minute, -5 * time.Minute} {
		got, err := toTick(market(age, 1.1, 1.3), noon)
		assert.NoError(t.Fatalf, err)
		assert.EqualStrings(t, epic+" 1.1 1.3 1.2", fmt.Sprint(got.Instrument, " ", got.Bid, " ", got.Ask, " ", got.Price()))
	}
	for _, wrong := range []igmarkets.LightStreamerTick{
		market(5*time.Minute+1, 1, 1), market(-5*time.Minute-1, 1, 1), market(0, 0, 1), market(0, 1, 0), market(0, 2, 1),
	} {
		_, err := toTick(wrong, noon)
		assert.True(t, err != nil)
	}
}

func TestCancelOrder_IsNotSupported(t *testing.T) {
	b, _ := newTestBroker(t)
	assert.ErrorIncludesMessage(t, "not supported", b.CancelOrder("REF1"))
}

func TestAreMarketsOpen(t *testing.T) {
	for moment, want := range map[string]bool{
		"2024-01-05T21:59:59Z": true, "2024-01-05T22:00:00Z": false, // Friday
		"2024-01-06T12:00:00Z": false,
		"2024-01-07T21:59:59Z": false, "2024-01-07T22:00:00Z": true, // Sunday
		"2024-01-08T03:00:00Z": true, "2024-01-05T23:30:00+02:00": true,
	} {
		at, err := time.Parse(time.RFC3339, moment)
		assert.NoError(t.Fatalf, err)
		assert.True(t, areMarketsOpen(at) == want)
	}
}
