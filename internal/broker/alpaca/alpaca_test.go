package alpaca

import (
	"fmt"
	"testing"
	"time"

	"github.com/alpacahq/alpaca-trade-api-go/v3/alpaca"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
)

const long, short = broker.BuyDirectionLong, broker.BuyDirectionShort

func price(value float64) decimal.Decimal { return decimal.NewFromFloat(value) }

func marketOrder(direction broker.BuyDirection, size, target, stopLoss float64) broker.Order {
	return broker.NewMarketOrder(direction, size, "AAPL", price(target), price(stopLoss))
}

// open buys and fills an order, and returns its position.
func open(t *testing.T, b *Broker, s *server, order broker.Order) broker.Position {
	t.Helper()
	id, err := b.Buy(order)
	assert.NoError(t.Fatalf, err)
	s.fill(id, order.Size, 100, true)
	position, err := b.GetOpenPosition(id)
	assert.NoError(t.Fatalf, err)
	return position
}

func openCount(t *testing.T, b *Broker) int {
	t.Helper()
	positions, err := b.GetOpenPositions()
	assert.NoError(t.Fatalf, err)
	return len(positions)
}

func closed(t *testing.T, b *Broker) []broker.Position {
	t.Helper()
	positions, err := b.GetClosedPositions()
	assert.NoError(t.Fatalf, err)
	return positions
}

func TestConfig_UsesPaperMoneyByDefault(t *testing.T) {
	config := Config{}.withDefaults()
	assert.EqualStrings(t, "https://paper-api.alpaca.markets iex", config.BaseURL+" "+config.Feed)
	config = Config{BaseURL: LiveURL, Feed: "sip"}.withDefaults()
	assert.EqualStrings(t, "https://api.alpaca.markets sip", config.BaseURL+" "+config.Feed)
}

func TestNew_Refuses(t *testing.T) {
	for _, symbol := range []string{"", "BTC/USD"} {
		_, err := New(t.Context(), symbol, Config{})
		assert.ErrorIncludesMessage(t, "not a stock symbol", err)
	}
	s := &server{t: t, failRequests: "GET /v2/account"}
	config := Config{APIKey: "key", APISecret: "secret", BaseURL: s.start()}
	_, err := New(t.Context(), "AAPL", config)
	assert.ErrorIncludesMessage(t, "cannot log in", err)
	s.failRequests = ""
	for _, account := range []alpaca.Account{{TradingBlocked: true}, {AccountBlocked: true}} {
		s.account = account
		_, err = New(t.Context(), "AAPL", config)
		assert.ErrorIncludesMessage(t, "blocked", err)
	}
}

func TestToRequest(t *testing.T) {
	limit := broker.NewLimitOrder(short, 3, "AAPL", decimal.Zero, decimal.Zero, price(0.123456))
	for want, order := range map[string]broker.Order{
		"buy 2 market gtc bracket target=110.13 stop=95.12":  marketOrder(long, 2, 110.129, 95.121),
		"sell 2 market gtc bracket target=90 stop=105":       marketOrder(short, 2, 90, 105),
		"buy 2 market gtc oto target=110 stop=":              marketOrder(long, 2, 110, 0),
		"buy 2 market gtc oto target= stop=1":                marketOrder(long, 2, 0, 1.001),
		"buy 2 market gtc simple target= stop=":              marketOrder(long, 2, 0, 0),
		"buy 0.5 market day simple target= stop=":            marketOrder(long, 0.5, 0, 0),
		"sell 3 limit gtc simple target= stop= limit=0.1235": limit,
	} {
		r, err := toRequest(order)
		assert.NoError(t.Fatalf, err)
		got := fmt.Sprintf("%s %s %s %s %s", r.Side, r.Qty, r.Type, r.TimeInForce, r.OrderClass)
		target, stop := "", ""
		if r.TakeProfit != nil {
			target = r.TakeProfit.LimitPrice.String()
		}
		if r.StopLoss != nil {
			stop = r.StopLoss.StopPrice.String()
		}
		got += " target=" + target + " stop=" + stop
		if r.LimitPrice != nil {
			got += " limit=" + r.LimitPrice.String()
		}
		assert.EqualStrings(t, want, got)
	}
	for _, order := range []broker.Order{
		marketOrder(long, 0, 0, 0), marketOrder(short, 0.5, 0, 0), marketOrder(long, 0.5, 110, 0), marketOrder(long, 0.5, 0, 90),
	} {
		_, err := toRequest(order)
		assert.True(t, err != nil)
	}
}

func TestBuy_OpensAPosition(t *testing.T) {
	b, s := newBroker(t)
	id, err := b.Buy(marketOrder(long, 2, 110, 95))
	assert.NoError(t.Fatalf, err)
	assert.EqualInt(t, 0, openCount(t, b))
	orders, err := b.GetOpenOrders()
	assert.NoError(t.Fatalf, err)
	assert.EqualInt(t.Fatalf, 1, len(orders))
	assert.EqualStrings(t, `{OrderID="order-1" Type=Market BuyDirection="Long" Size=2.000000 Target=110 Limit=0 StopLoss=95}`, orders[0].String())

	s.fill(id, 2, 100.5, true)
	orders, _ = b.GetOpenOrders()
	assert.EqualInt(t, 0, len(orders))
	position, err := b.GetOpenPosition(id)
	assert.NoError(t.Fatalf, err)
	assert.EqualStrings(t, "AAPL Long 100.5 110 95", fmt.Sprint(position.Instrument, " ", position.BuyDirection, " ", position.BuyPrice, " ", position.TargetPrice, " ", position.StopLossPrice))
	assert.EqualFloat64(t, 2, position.Size)
	assert.EqualTime(t, noon.Add(2*time.Hour), position.BuyTime)
	assert.EqualInt(t, 0, len(closed(t, b)))
}

func TestBuy_ShowsPartlyFilledOrdersAsOrderAndPosition(t *testing.T) {
	b, s := newBroker(t)
	id, _ := b.Buy(broker.NewLimitOrder(long, 5, "AAPL", decimal.Zero, decimal.Zero, price(99)))
	s.fill(id, 2, 99, false)
	orders, _ := b.GetOpenOrders()
	assert.EqualInt(t.Fatalf, 1, len(orders))
	assert.EqualStrings(t, `{OrderID="order-1" Type=Limit BuyDirection="Long" Size=5.000000 Target=0 Limit=99 StopLoss=0}`, orders[0].String())
	position, err := b.GetOpenPosition(id)
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64(t, 2, position.Size)
	assert.EqualTime(t, noon.Add(time.Hour), position.BuyTime)

	assert.NoError(t.Fatalf, b.Sell(position)) // must also stop the rest from being bought
	assert.EqualStrings(t, "canceled", s.find(id).Status)
	assert.EqualStrings(t, "2", s.find("order-2").Qty.String())
}

func TestBuy_RefusesTheOppositeDirection(t *testing.T) {
	for direction, opposite := range map[broker.BuyDirection]broker.BuyDirection{long: short, short: long} {
		b, s := newBroker(t)
		id, err := b.Buy(marketOrder(direction, 1, 0, 0))
		assert.NoError(t.Fatalf, err)
		_, err = b.Buy(marketOrder(opposite, 1, 0, 0))
		assert.ErrorIncludesMessage(t, "still open", err)
		_, err = b.Buy(marketOrder(direction, 1, 0, 0))
		assert.NoError(t.Fatalf, err)
		s.fill(id, 1, 100, true)
		_, err = b.Buy(marketOrder(opposite, 1, 0, 0))
		assert.ErrorIncludesMessage(t, "already holds", err)
		_, err = b.Buy(marketOrder(direction, 1, 0, 0))
		assert.NoError(t, err)
	}
}

func TestTargetAndStopLoss_ClosePosition(t *testing.T) {
	b, s := newBroker(t)
	position := open(t, b, s, marketOrder(short, 2, 90, 105))
	s.fill(position.Reference+"-stop", 2, 105.5, true)

	assert.EqualInt(t, 0, openCount(t, b))
	positions := closed(t, b)
	assert.EqualInt(t.Fatalf, 1, len(positions))
	assert.EqualStrings(t, "105.5", positions[0].SellPrice.String())
	assert.EqualFloat64(t, 2, positions[0].Size)
	assert.EqualFloat64(t, -11, positions[0].PerformanceAbsolute(decimal.Zero, decimal.Zero))
	assert.EqualTime(t, noon.Add(2*time.Hour), positions[0].SellTime)
}

func TestSell(t *testing.T) {
	for direction, wantSide := range map[broker.BuyDirection]alpaca.Side{long: alpaca.Sell, short: alpaca.Buy} {
		b, s := newBroker(t)
		target, stopLoss := 110.0, 90.0
		if direction == short {
			target, stopLoss = stopLoss, target
		}
		position := open(t, b, s, marketOrder(direction, 3, target, stopLoss))
		assert.NoError(t.Fatalf, b.Sell(position))
		assert.EqualStrings(t, "canceled canceled", s.find("order-1-target").Status+" "+s.find("order-1-stop").Status)
		closing := s.find("order-2")
		assert.EqualStrings(t, string(wantSide)+" 3 market gtc", fmt.Sprintf("%s %s %s %s", closing.Side, closing.Qty, closing.Type, closing.TimeInForce))

		assert.NoError(t, b.Sell(position)) // still waiting, must not sell twice
		assert.EqualInt(t, 2, s.placed())

		s.fill("order-2", 3, 104, true)
		assert.EqualInt(t, 0, openCount(t, b))
		assert.EqualStrings(t, "104", closed(t, b)[0].SellPrice.String())
	}
}

func TestSell_AllowsTheOppositeDirectionRightAfter(t *testing.T) {
	for direction, opposite := range map[broker.BuyDirection]broker.BuyDirection{long: short, short: long} {
		b, s := newBroker(t)
		s.fillClosing = true
		first, second := open(t, b, s, marketOrder(direction, 1, 0, 0)), open(t, b, s, marketOrder(direction, 2, 0, 0))
		assert.NoError(t.Fatalf, b.Sell(first))
		assert.EqualInt(t, 1, openCount(t, b))
		assert.NoError(t.Fatalf, b.Sell(second))
		_, err := b.Buy(marketOrder(opposite, 1, 0, 0))
		assert.NoError(t, err)
	}
}

func TestSell_FractionalSharesNeedADayOrder(t *testing.T) {
	b, s := newBroker(t)
	assert.NoError(t.Fatalf, b.Sell(open(t, b, s, marketOrder(long, 0.5, 0, 0))))
	assert.EqualStrings(t, "0.5 day", fmt.Sprintf("%s %s", s.find("order-2").Qty, s.find("order-2").TimeInForce))
}

func TestSell_OnlyTheRestIfTheTargetWasPartlyFilled(t *testing.T) {
	b, s := newBroker(t)
	position := open(t, b, s, marketOrder(long, 4, 110, 90))
	s.fill("order-1-target", 1, 110, false)
	assert.NoError(t.Fatalf, b.Sell(position))
	assert.EqualStrings(t, "3", s.find("order-2").Qty.String())
	s.fill("order-2", 3, 102, true)
	assert.EqualStrings(t, "104", closed(t, b)[0].SellPrice.String()) // (110 + 3*102) / 4
}

func TestSell_Refuses(t *testing.T) {
	b, s := newBroker(t)
	position := open(t, b, s, marketOrder(long, 2, 110, 90))
	assert.EqualErrors(t, broker.ErrPositionNotFound, b.Sell(broker.Position{Reference: "other", Instrument: "AAPL"}))

	s.held = price(1) // one share was sold on the website
	assert.ErrorIncludesMessage(t, "holds 1 of 2", b.Sell(position))
	assert.EqualStrings(t, "held", s.find("order-1-stop").Status)
	s.held = price(2)

	s.keepCanceled = true
	assert.ErrorIncludesMessage(t, "still active", b.Sell(position))
	assert.EqualInt(t, 1, s.placed())
	s.keepCanceled = false

	s.failRequests = "POST /v2/orders"
	assert.ErrorIncludesMessage(t, "cannot place closing order", b.Sell(position))
	s.failRequests = ""
	assert.NoError(t, b.Sell(position))
}

func TestOnlyOwnOrdersCount(t *testing.T) {
	b, s := newBroker(t)
	s.orders = append(s.orders, &alpaca.Order{ID: "manual", ClientOrderID: "x", Side: alpaca.Buy, Status: "new", SubmittedAt: noon})
	s.fill("manual", 10, 100, true)
	assert.EqualInt(t, 0, openCount(t, b))
	position := open(t, b, s, marketOrder(long, 1, 0, 0))
	assert.EqualInt(t, 1, openCount(t, b))
	assert.NoError(t.Fatalf, b.Sell(position))
	assert.EqualStrings(t, "1", s.find("order-3").Qty.String())
}

func TestPositionsClosedElsewhereAreNotOpen(t *testing.T) {
	b, s := newBroker(t)
	open(t, b, s, marketOrder(long, 1, 0, 0))
	s.held = decimal.Zero
	assert.EqualInt(t, 0, openCount(t, b))
}

func TestCancelOrder(t *testing.T) {
	b, _ := newBroker(t)
	id, _ := b.Buy(marketOrder(long, 1, 0, 0))
	assert.NoError(t, b.CancelOrder(id))
	orders, _ := b.GetOpenOrders()
	assert.EqualInt(t, 0, len(orders))
	assert.EqualInt(t, 0, len(closed(t, b))) // never filled
}

func TestReadsAllPagesOfOrders(t *testing.T) {
	b, s := newBroker(t)
	filled := price(1)
	for i := range 2*ordersPerPage + 1 {
		s.orders = append(s.orders, &alpaca.Order{
			ID: fmt.Sprint(i), ClientOrderID: entryPrefix + fmt.Sprint(i), Side: alpaca.Buy, Status: "filled",
			FilledQty: filled, FilledAvgPrice: &filled, SubmittedAt: noon.Add(time.Duration(i) * 400 * time.Millisecond),
		})
	}
	s.held = price(1)
	assert.EqualInt(t, 2*ordersPerPage+1, openCount(t, b))
}

func TestReportsFailedRequests(t *testing.T) {
	b, s := newBroker(t)
	position := open(t, b, s, marketOrder(long, 1, 0, 0))
	for _, request := range []string{"GET /v2/orders", "GET /v2/positions"} {
		s.failRequests = request
		_, err := b.GetOpenPositions()
		assert.ErrorIncludesMessage(t, "refused", err)
		_, err = b.GetOpenPosition(position.Reference)
		assert.ErrorIncludesMessage(t, "refused", err)
		_, err = b.Buy(marketOrder(long, 1, 0, 0))
		assert.ErrorIncludesMessage(t, "refused", err)
		assert.ErrorIncludesMessage(t, "refused", b.Sell(position))
	}
	s.failRequests = "GET /v2/orders"
	_, err := b.GetClosedPositions()
	assert.ErrorIncludesMessage(t, "refused", err)
	_, err = b.GetOpenOrders()
	assert.ErrorIncludesMessage(t, "refused", err)
	s.failRequests = "POST"
	_, err = b.Buy(marketOrder(long, 1, 0, 0))
	assert.ErrorIncludesMessage(t, "cannot place order", err)
	assert.EqualInt(t, 2, s.placed())
	s.failRequests = ""
	_, err = b.GetOpenPosition("other")
	assert.EqualErrors(t, broker.ErrPositionNotFound, err)
}
