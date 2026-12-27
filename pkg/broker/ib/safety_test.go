package ib

import (
	"testing"

	"github.com/scmhub/ibapi"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/broker"
)

func TestErrors_DoNotEndAnAcceptedOrder(t *testing.T) {
	b, s := newTestBroker(t)
	reference, err := b.Buy(broker.NewLimitOrder(long, 4, "AAPL", decimal.Zero, decimal.Zero, decimal.NewFromInt(95)))
	assert.NoError(t.Fatalf, err)
	s.events.Error(s.orders[0].OrderID, 0, 10000, "cannot change the order", "")
	assert.EqualStrings(t, "1 orders, 0 open, 0 closed", counts(b))

	s.orders[0].status = "Inactive"
	s.report(s.orders[0])
	assert.EqualStrings(t, "0 orders, 0 open, 0 closed", counts(b))
	assert.True(t, b.findLocked(reference) != nil)
}

func TestOtherBotsAndAccountsAreIgnored(t *testing.T) {
	b, s := newTestBroker(t)
	open(t, b, marketOrder(long, 2, 110, 90))
	stop := s.last(t, "STP")
	s.events.OrderStatus(stop.OrderID, "Filled", ibapi.StringToDecimal("2"), ibapi.ZERO, 90, 0, 0, 90, 2, "", 0)

	foreign := *s.execs[0]
	foreign.ExecID, foreign.AcctNumber, foreign.OrderRef = "0009.0.01", "DU999", stop.OrderRef
	s.events.ExecDetails(-1, nil, &foreign)

	assert.True(t, b.trades[0].order(roleStop).Active)
	assert.EqualStrings(t, "0 orders, 1 open, 0 closed", counts(b))
}

func TestCurrencies_DoNotNeedAReportedPosition(t *testing.T) {
	s := newServer()
	s.fillMarket = true
	s.details[0].MinTick = 0.00005
	s.details[0].Contract = ibapi.Contract{ConID: 9, Symbol: "EUR", SecType: forex, Currency: "USD"} // no position reports for 9
	b, err := connectTo(t, s, Config{})
	assert.NoError(t.Fatalf, err)
	b.instrument = "EUR.USD"

	order := broker.NewMarketOrder(long, 20000, "EUR.USD", decimal.NewFromFloat(1.234567), decimal.Zero)
	position := open(t, b, order)
	assert.EqualFloat64(t, 1.23455, s.last(t, "LMT").LmtPrice)
	assert.EqualInt(t, 0, len(must(b.GetOpenPositionsByInstrument("AAPL"))))
	assert.NoError(t.Fatalf, b.Sell(position))
	assert.EqualStrings(t, "0 orders, 0 open, 1 closed", counts(b))

	order.Direction, order.TargetPrice = short, decimal.Zero
	_, err = b.Buy(order)
	assert.NoError(t, err)
}

func must(positions []broker.Position, _ error) []broker.Position { return positions }
