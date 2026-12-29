package ib

import (
	"fmt"
	"testing"
	"time"

	"github.com/scmhub/ibapi"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/broker"
)

func (s *server) PlaceOrder(id int64, _ *ibapi.Contract, order *ibapi.Order) {
	s.nextID = max(s.nextID, id+1)
	if s.silent {
		return
	}
	if code := s.rejections[order.OrderType]; code != 0 {
		s.events.Error(id, 0, code, "rejected by the test", "")
		return
	}
	placed := &serverOrder{Order: order, status: "PreSubmitted"}
	s.orders = append(s.orders, placed)
	s.events.Error(id, 0, 399, "warning: the market is closed", "")
	s.report(placed)
	if !order.Transmit {
		return
	}
	for _, other := range s.orders {
		if s.fillMarket && other.OrderType == "MKT" && other.status == "PreSubmitted" {
			s.fill(other, other.TotalQuantity.Float(), 100)
		}
	}
	if s.onStop != nil && order.OrderType == "STP" {
		s.onStop()
	}
}

func (s *server) CancelOrder(id int64, _ ibapi.OrderCancel) {
	s.cancelRequests = append(s.cancelRequests, id)
	for _, order := range s.orders {
		if !s.keepCanceled && (order.OrderID == id || order.ParentID == id && order.filled == 0 && s.byID(id).filled == 0) && order.status == "PreSubmitted" {
			order.status = "Cancelled"
			s.report(order)
			s.events.Error(order.OrderID, 0, 202, "Order canceled", "")
		}
	}
}

func (s *server) byID(id int64) *serverOrder {
	for _, order := range s.orders {
		if order.OrderID == id {
			return order
		}
	}
	return nil
}

// fill reports the status before the execution, as IB sometimes does.
func (s *server) fill(order *serverOrder, size, price float64) {
	order.filled += size
	if order.filled >= order.TotalQuantity.Float() {
		order.status = "Filled"
	}
	s.report(order)
	if order.Action == "BUY" {
		s.held += size
	} else {
		s.held -= size
	}
	if !s.latePositions {
		s.reportPosition()
	}
	execution := &ibapi.Execution{
		ExecID: fmt.Sprintf("0001.%d.01", s.fills), Time: fmt.Sprintf("20260105 10:00:%02d US/Eastern", s.fills),
		AcctNumber: account, OrderID: order.OrderID, OrderRef: order.OrderRef, Shares: ibapi.StringToDecimal(fmt.Sprint(size)), Price: price,
	}
	s.execs = append(s.execs, execution)
	s.fills++
	s.events.ExecDetails(-1, nil, execution)
	if s.latePositions {
		held := s.held
		time.AfterFunc(20*time.Millisecond, func() { s.reportHeld(held) })
	}
	for _, other := range s.orders {
		if order.OCAGroup != "" && other != order && other.OCAGroup == order.OCAGroup && order.status == "Filled" && other.status == "PreSubmitted" {
			other.status = "Cancelled"
			s.report(other)
		}
	}
}

// last returns the newest order of the given type.
func (s *server) last(t *testing.T, orderType string) *serverOrder {
	t.Helper()
	for i := len(s.orders) - 1; i >= 0; i-- {
		if s.orders[i].OrderType == orderType {
			return s.orders[i]
		}
	}
	t.Fatalf("no %s order", orderType)
	return nil
}

func newTestBroker(t *testing.T) (*Broker, *server) {
	t.Helper()
	s := newServer()
	s.fillMarket = true
	b, err := connectTo(t, s, Config{})
	assert.NoError(t.Fatalf, err)
	return b, s
}

func marketOrder(direction broker.BuyDirection, size, target, stopLoss float64) broker.Order {
	return broker.NewMarketOrder(direction, size, "AAPL", decimal.NewFromFloat(target), decimal.NewFromFloat(stopLoss))
}

func open(t *testing.T, b *Broker, order broker.Order) broker.Position {
	t.Helper()
	reference, err := b.Buy(order)
	assert.NoError(t.Fatalf, err)
	position, err := b.GetOpenPosition(reference)
	assert.NoError(t.Fatalf, err)
	return position
}

func counts(b *Broker) string {
	orders, _ := b.GetOpenOrders()
	open, _ := b.GetOpenPositions()
	closed, _ := b.GetClosedPositions()
	return fmt.Sprintf("%d orders, %d open, %d closed", len(orders), len(open), len(closed))
}
