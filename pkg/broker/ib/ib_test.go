package ib

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/scmhub/ibapi"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/broker"
)

func TestBuy_SendsTargetAndStopLoss(t *testing.T) {
	for direction, want := range map[broker.BuyDirection]string{
		long:  "BUY MKT 0 0 false|SELL LMT 110.12 0 false|SELL STP 0 90.57 true",
		short: "SELL MKT 0 0 false|BUY LMT 110.12 0 false|BUY STP 0 90.57 true",
	} {
		b, s := newTestBroker(t)
		reference, err := b.Buy(marketOrder(direction, 3, 110.1234, 90.567))
		assert.NoError(t.Fatalf, err)

		var got []string
		for _, o := range s.orders {
			got = append(got, fmt.Sprintln(o.Action, o.OrderType, unset(o.LmtPrice), unset(o.AuxPrice), o.Transmit))
			assert.EqualStrings(t, "GTC 3 "+account, o.TIF+" "+o.TotalQuantity.String()+" "+o.Account)
			assert.True(t, strings.Contains(o.OrderRef, reference))
		}
		assert.EqualStrings(t, want, strings.ReplaceAll(strings.TrimSpace(strings.Join(got, "")), "\n", "|"))
		entry, target, stop := s.orders[0], s.orders[1], s.orders[2]
		assert.EqualInt(t, 0, int(entry.ParentID))
		assert.True(t, target.ParentID == entry.OrderID && stop.ParentID == entry.OrderID)
		assert.True(t, target.OCAGroup != "" && target.OCAGroup == stop.OCAGroup && entry.OCAGroup == "")
		assert.EqualInt(t, 2, int(stop.OCAType))
	}
}

func unset(price float64) float64 {
	if price == ibapi.UNSET_FLOAT {
		return 0
	}
	return price
}

func TestBuy_WithoutTargetAndStopLoss(t *testing.T) {
	b, s := newTestBroker(t)
	position := open(t, b, marketOrder(long, 1, 0, 0))
	assert.EqualInt(t, 1, len(s.orders))
	assert.True(t, s.orders[0].Transmit)
	assert.EqualStrings(t, "100 1 Long AAPL", fmt.Sprint(position.BuyPrice, position.Size, position.BuyDirection, " ", position.Instrument))
	assert.EqualStrings(t, "2026-01-05 15:00:00 +0000 UTC", position.BuyTime.String())
}

func TestLimitOrder(t *testing.T) {
	b, s := newTestBroker(t)
	order := broker.NewLimitOrder(long, 4, "AAPL", decimal.NewFromInt(120), decimal.NewFromInt(80), decimal.NewFromFloat(95.004))
	reference, err := b.Buy(order)
	assert.NoError(t.Fatalf, err)
	assert.EqualFloat64(t, 95, s.orders[0].LmtPrice)
	assert.EqualStrings(t, "1 orders, 0 open, 0 closed", counts(b))
	orders, _ := b.GetOpenOrders()
	assert.EqualStrings(t, reference, orders[0].ID)

	s.fill(s.orders[0], 1, 94)
	assert.EqualStrings(t, "1 orders, 1 open, 0 closed", counts(b))
	s.fill(s.orders[0], 3, 90)
	assert.EqualStrings(t, "0 orders, 1 open, 0 closed", counts(b))
	position, _ := b.GetOpenPosition(reference)
	assert.EqualStrings(t, "91 4", fmt.Sprint(position.BuyPrice, position.Size))
}

func TestCancelOrder(t *testing.T) {
	b, s := newTestBroker(t)
	reference, err := b.Buy(broker.NewLimitOrder(long, 4, "AAPL", decimal.Zero, decimal.NewFromInt(80), decimal.NewFromInt(95)))
	assert.NoError(t.Fatalf, err)
	assert.NoError(t, b.CancelOrder(reference))
	assert.EqualStrings(t, "0 orders, 0 open, 0 closed", counts(b))
	assert.EqualStrings(t, "Cancelled", s.last(t, "STP").status)
	assert.True(t, b.CancelOrder("unknown") != nil)
}

func TestTargetAndStopLoss_ClosePositions(t *testing.T) {
	for orderType, want := range map[string]string{"LMT": "110 2", "STP": "90 2"} {
		b, s := newTestBroker(t)
		open(t, b, marketOrder(long, 2, 110, 90))
		exit := s.last(t, orderType)
		s.fill(exit, 1, unset(exit.LmtPrice)+unset(exit.AuxPrice))
		assert.EqualStrings(t, "0 orders, 1 open, 0 closed", counts(b))
		s.fill(exit, 1, unset(exit.LmtPrice)+unset(exit.AuxPrice))

		assert.EqualStrings(t, "0 orders, 0 open, 1 closed", counts(b))
		closed, _ := b.GetClosedPositions()
		assert.EqualStrings(t, want, fmt.Sprint(closed[0].SellPrice, closed[0].Size))
		assert.True(t, closed[0].SellTime.After(closed[0].BuyTime))
		assert.NoError(t, b.Sell(closed[0])) // too late, but not a problem
		assert.EqualInt(t, 3, len(s.orders))
	}
}

func TestSell(t *testing.T) {
	for direction, wantAction := range map[broker.BuyDirection]string{long: "SELL", short: "BUY"} {
		b, s := newTestBroker(t)
		s.latePositions = true
		first, second := open(t, b, marketOrder(direction, 2, 110, 90)), open(t, b, marketOrder(direction, 5, 0, 0))
		assert.NoError(t.Fatalf, b.Sell(first))

		assert.EqualStrings(t, "Cancelled Cancelled", s.last(t, "LMT").status+" "+s.last(t, "STP").status)
		assert.EqualStrings(t, wantAction+" 2", s.last(t, "MKT").Action+" "+s.last(t, "MKT").TotalQuantity.String())
		assert.EqualStrings(t, "0 orders, 1 open, 1 closed", counts(b))

		assert.NoError(t.Fatalf, b.Sell(second))
		_, err := b.Buy(marketOrder(1-direction, 1, 0, 0)) // the other direction is possible right after
		assert.NoError(t, err)
	}
	b, _ := newTestBroker(t)
	assert.EqualErrors(t, broker.ErrPositionNotFound, b.Sell(broker.Position{Reference: "unknown"}))
}

func TestSell_NeverSellsForeignShares(t *testing.T) {
	b, s := newTestBroker(t)
	position := open(t, b, marketOrder(long, 3, 0, 90))
	s.held = 2 // sold by hand
	s.reportPosition()
	assert.ErrorIncludesMessage(t, "holds less", b.Sell(position))
	assert.EqualStrings(t, "PreSubmitted", s.last(t, "STP").status)
}

func TestSell_KeepsThePositionIfTheStopLossCannotBeCanceled(t *testing.T) {
	b, s := newTestBroker(t)
	position := open(t, b, marketOrder(long, 3, 0, 90))
	s.keepCanceled = true
	assert.ErrorIncludesMessage(t, "still active", b.Sell(position))
	assert.EqualInt(t, 2, len(s.orders))
}

func TestSell_DoesNotSellTwice(t *testing.T) {
	b, s := newTestBroker(t)
	position := open(t, b, marketOrder(long, 3, 0, 0))
	s.fillMarket = false // the market is closed
	assert.NoError(t, b.Sell(position))
	assert.NoError(t, b.Sell(position))
	assert.EqualInt(t, 2, len(s.orders))

	s.fill(s.orders[1], 3, 105)
	assert.EqualStrings(t, "0 orders, 0 open, 1 closed", counts(b))
}

func TestSell_CanBeRepeatedAfterARejection(t *testing.T) {
	b, s := newTestBroker(t)
	position := open(t, b, marketOrder(long, 3, 0, 0))
	s.rejections["MKT"] = 201
	assert.ErrorIncludesMessage(t, "rejected by the test", b.Sell(position))
	delete(s.rejections, "MKT")
	assert.NoError(t, b.Sell(position))
	assert.EqualStrings(t, "0 orders, 0 open, 1 closed", counts(b))
}

func TestBuy_RejectedOrders(t *testing.T) {
	for _, orderType := range []string{"MKT", "LMT", "STP"} {
		b, s := newTestBroker(t)
		s.fillMarket = false
		s.rejections[orderType] = 110
		_, err := b.Buy(marketOrder(long, 1, 110, 90))
		assert.ErrorIncludesMessage(t, "rejected by the test (110)", err)
		assert.EqualStrings(t, "0 orders, 0 open, 0 closed", counts(b))
		for _, order := range s.orders {
			assert.EqualStrings(t, "Cancelled", order.status)
		}
	}

	b, s := newTestBroker(t)
	s.silent = true
	_, err := b.Buy(marketOrder(long, 1, 0, 0))
	assert.ErrorIncludesMessage(t, "no answer", err)
}

func TestBuy_ClosesAPositionWithoutAllOrders(t *testing.T) {
	for direction, wantAction := range map[broker.BuyDirection]string{long: "SELL", short: "BUY"} {
		b, s := newTestBroker(t)
		s.latePositions = true
		s.rejections["LMT"] = 110
		_, err := b.Buy(marketOrder(direction, 2, 110, 90)) // the stop loss starts the entry
		assert.ErrorIncludesMessage(t, "rejected by the test (110)", err)
		assert.EqualStrings(t, "0 orders, 0 open, 1 closed", counts(b))
		assert.EqualStrings(t, wantAction+" 2", s.last(t, "MKT").Action+" "+s.last(t, "MKT").TotalQuantity.String())
		assert.EqualStrings(t, "Cancelled", s.last(t, "STP").status)
	}
}

func TestBuy_ClosesAPartlyFilledPositionWithoutAllOrders(t *testing.T) {
	b, s := newTestBroker(t)
	s.fillMarket = false
	s.rejections["LMT"] = 110
	s.onStop = func() {
		s.fill(s.orders[0], 1, 100)
		s.fillMarket = true
	}
	_, err := b.Buy(marketOrder(long, 3, 110, 90))
	assert.ErrorIncludesMessage(t, "rejected by the test (110)", err)
	assert.EqualStrings(t, "0 orders, 0 open, 1 closed", counts(b))
	assert.EqualStrings(t, "1", s.last(t, "MKT").TotalQuantity.String())
}

func TestBuy_KeepsTheStopLossIfTheEntryCannotBeCanceled(t *testing.T) {
	b, s := newTestBroker(t)
	s.fillMarket, s.keepCanceled = false, true
	s.rejections["LMT"] = 110
	_, err := b.Buy(marketOrder(long, 1, 110, 90))
	assert.ErrorIncludesMessage(t, "may still be opened", err)
	assert.EqualStrings(t, "PreSubmitted", s.last(t, "STP").status)
	assert.EqualInt(t, 1, len(s.cancelRequests))
}

func TestBuy_ReportsAPositionThatCannotBeClosed(t *testing.T) {
	b, s := newTestBroker(t)
	s.rejections["LMT"] = 110
	s.onStop = func() { s.rejections["MKT"] = 201 }
	_, err := b.Buy(marketOrder(long, 1, 110, 90))
	assert.ErrorIncludesMessage(t, "is open without all of its orders", err)
	assert.EqualStrings(t, "0 orders, 1 open, 0 closed", counts(b))
}

func TestBuy_InvalidOrders(t *testing.T) {
	b, s := newTestBroker(t)
	for want, order := range map[string]broker.Order{
		"cannot be":    marketOrder(long, 0, 0, 0),
		"whole number": marketOrder(long, 1.5, 0, 0),
		"only AAPL":    broker.NewMarketOrder(long, 1, "MSFT", decimal.Zero, decimal.Zero),
	} {
		_, err := b.Buy(order)
		assert.ErrorIncludesMessage(t, want, err)
	}

	open(t, b, marketOrder(long, 1, 0, 0))
	_, err := b.Buy(marketOrder(short, 1, 0, 0))
	assert.ErrorIncludesMessage(t, "already holds", err)
	s.held = 0
	s.reportPosition()
	_, err = b.Buy(marketOrder(short, 1, 0, 0))
	assert.ErrorIncludesMessage(t, "other direction", err)

	s.events.ConnectionClosed()
	_, err = b.Buy(marketOrder(long, 1, 0, 0))
	assert.True(t, errors.Is(err, errNotConnected))
	positions, _ := b.GetOpenPositions()
	assert.True(t, errors.Is(b.Sell(positions[0]), errNotConnected))
}

func TestBuy_DoesNotTradeIfTheTradeCannotBeStored(t *testing.T) {
	b, s := newTestBroker(t)
	b.file = "/does/not/exist.json"
	_, err := b.Buy(marketOrder(long, 1, 0, 0))
	assert.ErrorIncludesMessage(t, "cannot store trade", err)
	assert.EqualInt(t, 0, len(s.orders)+len(b.trades))
}

func TestExecutions_CorrectionsReplaceTheOriginal(t *testing.T) {
	b, s := newTestBroker(t)
	reference := open(t, b, marketOrder(long, 2, 0, 0)).Reference
	correction := *s.execs[0]
	correction.ExecID, correction.Price = "0001.0.02", 101
	s.events.ExecDetails(-1, nil, &correction)

	foreign := correction
	foreign.ExecID, foreign.OrderRef = "0009.0.01", "at-other-open"
	s.events.ExecDetails(-1, nil, &foreign)
	foreign.OrderRef = "by hand"
	s.events.ExecDetails(-1, nil, &foreign)

	position, _ := b.GetOpenPosition(reference)
	assert.EqualStrings(t, "101 2", fmt.Sprint(position.BuyPrice, position.Size))
}
