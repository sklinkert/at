package ib

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"

	"github.com/scmhub/ibapi"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/broker"
)

var _ broker.Broker = (*Broker)(nil)

var errNotConnected = errors.New("not connected to Interactive Brokers")

// Buy returns when IB has accepted the order.
func (b *Broker) Buy(order broker.Order) (string, error) {
	if err := order.Valid(); err != nil {
		return "", err
	}
	if size := decimal.NewFromFloat(order.Size); !size.IsInteger() {
		return "", fmt.Errorf("size %s: Interactive Brokers needs whole numbers", size)
	}

	b.mu.Lock()
	if err := b.checkOrder(order); err != nil {
		b.mu.Unlock()
		return "", err
	}
	t := &trade{Reference: rand.Text(), Order: order, Fills: map[string]fill{}}
	t.Order.ID = t.Reference
	b.trades = append(b.trades, t)
	requests := b.entryRequests(t)
	err := b.file.save(b.trades) // before the order, a trade must never be unknown after a crash
	if err != nil {
		b.trades = b.trades[:len(b.trades)-1]
	}
	b.mu.Unlock()
	if err != nil {
		return "", fmt.Errorf("cannot store trade: %w", err)
	}

	if err := b.place(t, requests); err != nil {
		return "", errors.Join(err, b.abandon(t))
	}
	return t.Reference, nil
}

// abandon ends a trade if IB did not accept all of its orders. A position must not stay open
// with only a part of them, so whatever has been bought is sold again.
func (b *Broker) abandon(t *trade) error {
	b.cancel(t, roleOpen) // the stop loss stays until it is clear that nothing was bought
	if !b.waitFor(b.orderTimeout, func() bool { return !t.isPending(roleOpen) }) {
		return fmt.Errorf("trade %s may still be opened, its target and stop loss stay active", t.Reference)
	}
	b.mu.Lock()
	isOpen := t.isOpen()
	b.mu.Unlock()
	if !isOpen {
		b.cancel(t, roleTarget, roleStop)
		return nil
	}
	slog.Error("Closing a position without all of its orders", "Reference", t.Reference)
	if err := b.Sell(broker.Position{Reference: t.Reference}); err != nil {
		return fmt.Errorf("position %s is open without all of its orders: %w", t.Reference, err)
	}
	return nil
}

// checkOrder prevents that an order reduces a position instead of opening one, because IB
// keeps one position per stock.
func (b *Broker) checkOrder(order broker.Order) error {
	if !b.session.ready {
		return errNotConnected
	}
	if order.Instrument != b.instrument {
		return fmt.Errorf("cannot trade %q, only %s", order.Instrument, b.instrument)
	}
	isShort := order.Direction == broker.BuyDirectionShort
	held := b.session.held
	if b.contract.SecType == stock && ((isShort && held.IsPositive()) || (!isShort && held.IsNegative())) {
		return fmt.Errorf("cannot go %s: the account already holds %s %s", order.Direction, held, order.Instrument)
	}
	for _, t := range b.trades {
		if (t.isOpen() || t.isPending(roleOpen)) && t.Order.Direction != order.Direction {
			return fmt.Errorf("cannot go %s: position %s in the other direction is still open", order.Direction, t.Reference)
		}
	}
	return nil
}

// entryRequests returns the order with its target and stop loss. IB starts all of them when
// the last one arrives, and cancels the stop loss when the target is filled and vice versa.
func (b *Broker) entryRequests(t *trade) []*ibapi.Order {
	size := decimal.NewFromFloat(t.Order.Size)
	isShort := t.Order.Direction == broker.BuyDirectionShort
	price := func(p decimal.Decimal) float64 { return roundPrice(b.contract.SecType, b.minTick, p) }

	entry := b.newRequest(t, roleOpen, isShort, size)
	if t.Order.Type == broker.OrderTypeLimit {
		entry.OrderType, entry.LmtPrice = "LMT", price(t.Order.Limit)
	}
	requests := []*ibapi.Order{entry}
	if t.Order.HasTargetPrice() {
		target := b.newRequest(t, roleTarget, !isShort, size)
		target.OrderType, target.LmtPrice = "LMT", price(t.Order.TargetPrice)
		requests = append(requests, target)
	}
	if t.Order.HasStopLossPrice() {
		stop := b.newRequest(t, roleStop, !isShort, size)
		stop.OrderType, stop.AuxPrice = "STP", price(t.Order.StopLossPrice)
		requests = append(requests, stop)
	}
	for i, request := range requests {
		request.Transmit = i == len(requests)-1
		if i > 0 {
			request.ParentID = entry.OrderID
			request.OCAGroup = orderRef(t.Reference, "exit")
			request.OCAType = 2 // a partly filled target reduces the stop loss, and vice versa
		}
	}
	return requests
}

func (b *Broker) newRequest(t *trade, role string, isSale bool, size decimal.Decimal) *ibapi.Order {
	request := ibapi.NewOrder()
	request.OrderID = b.session.takeID()
	request.Account = b.config.Account
	request.OrderRef = orderRef(t.Reference, role)
	request.Action = "BUY"
	if isSale {
		request.Action = "SELL"
	}
	request.OrderType = "MKT"
	request.TIF = "GTC"
	request.TotalQuantity = ibapi.StringToDecimal(size.String())
	t.Orders = append(t.Orders, &orderState{ID: request.OrderID, Role: role, Active: true, seen: true})
	return request
}

// place waits until IB has accepted or rejected all orders.
func (b *Broker) place(t *trade, requests []*ibapi.Order) error {
	for _, request := range requests {
		b.client.PlaceOrder(request.OrderID, b.contract, request)
	}
	var rejected error
	done := b.waitFor(b.orderTimeout, func() bool {
		accepted := 0
		for _, request := range requests {
			if reason, failed := b.session.failures[request.OrderID]; failed {
				rejected = fmt.Errorf("order rejected: %s", reason)
				return true
			}
			if t.isAcknowledged(request.OrderID) {
				accepted++
			}
		}
		return accepted == len(requests)
	})
	if rejected != nil {
		return rejected
	}
	if !done {
		return errors.New("no answer to the order")
	}
	return nil
}

func (b *Broker) CancelOrder(orderID string) error {
	t := b.find(orderID)
	if t == nil {
		return fmt.Errorf("order %s not found", orderID)
	}
	b.cancel(t, roleOpen) // IB cancels target and stop loss as well
	return nil
}

func (b *Broker) cancel(t *trade, roles ...string) {
	var ids []int64
	b.mu.Lock()
	for _, role := range roles {
		if o := t.order(role); o != nil && o.Active {
			ids = append(ids, o.ID)
		}
	}
	b.mu.Unlock()
	for _, id := range ids {
		b.client.CancelOrder(id, ibapi.NewOrderCancel())
	}
}

// Sell closes the position. Target and stop loss are canceled first, otherwise they could
// open a new position later. It waits for the sale, so that the strategy can open a position
// in the other direction right after.
func (b *Broker) Sell(position broker.Position) error {
	t := b.find(position.Reference)
	if t == nil {
		return broker.ErrPositionNotFound
	}
	var connected, closing bool
	if !b.waitFor(b.orderTimeout, func() bool {
		connected, closing = b.session.ready, t.isPending(roleClose)
		return !connected || closing || b.holds(t)
	}) {
		return fmt.Errorf("cannot close %s: the account holds less than this position", position.Reference)
	}
	if !connected {
		return errNotConnected
	}
	if closing {
		return nil
	}

	b.cancel(t, roleOpen, roleTarget, roleStop)
	if !b.waitFor(b.orderTimeout, func() bool {
		return !t.isPending(roleOpen) && !t.isPending(roleTarget) && !t.isPending(roleStop)
	}) {
		return fmt.Errorf("cannot close %s: its target or stop loss is still active", position.Reference)
	}

	b.mu.Lock()
	size := t.openSize()
	if !size.IsPositive() {
		b.mu.Unlock()
		return nil // target or stop loss was faster
	}
	remaining := b.heldIn(t.Order.Direction).Sub(size)
	request := b.newRequest(t, roleClose, t.Order.Direction == broker.BuyDirectionLong, size)
	b.save()
	b.mu.Unlock()

	if err := b.place(t, []*ibapi.Order{request}); err != nil {
		b.cancel(t, roleClose)
		slog.Error("Position has no target and stop loss anymore, but could not be closed", "error", err, "Reference", position.Reference)
		return err
	}
	if !b.waitFor(b.orderTimeout, func() bool {
		return !t.isOpen() && (b.contract.SecType == forex || b.heldIn(t.Order.Direction).LessThanOrEqual(remaining))
	}) {
		slog.Warn("Closing order is not filled yet", "Reference", position.Reference)
	}
	return nil
}

// holds protects shares that were not bought by this program. IB does not report the
// position of a currency pair reliably.
func (b *Broker) holds(t *trade) bool {
	return b.contract.SecType == forex || b.heldIn(t.Order.Direction).GreaterThanOrEqual(t.openSize())
}

func (b *Broker) heldIn(direction broker.BuyDirection) decimal.Decimal {
	if direction == broker.BuyDirectionShort {
		return b.session.held.Neg()
	}
	return b.session.held
}

func (b *Broker) find(reference string) *trade {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.findLocked(reference)
}
