package paperwallet

import (
	"errors"
	"log/slog"
	"maps"
	"slices"

	"github.com/sklinkert/at/internal/broker"
)

var ErrOrderNotFound = errors.New("order not found")

func (pw *Paperwallet) GetOpenOrders() []broker.Order {
	var openOrders []broker.Order
	for _, orderID := range slices.Sorted(maps.Keys(pw.openOrders)) {
		order := pw.openOrders[orderID]
		order.ID = orderID
		openOrders = append(openOrders, order)
	}
	return openOrders
}

func (pw *Paperwallet) CancelOrder(orderID string) error {
	pw.Lock()
	defer pw.Unlock()

	_, exists := pw.openOrders[orderID]
	if !exists {
		return ErrOrderNotFound
	}
	delete(pw.openOrders, orderID)

	return nil
}

func (pw *Paperwallet) checkOpenOrders() {
	for _, orderID := range slices.Sorted(maps.Keys(pw.openOrders)) {
		order := pw.openOrders[orderID]
		if order.Direction == broker.BuyDirectionLong {
			if pw.currentTick.Ask.LessThanOrEqual(order.Limit) {
				pw.fillLimitOrder(orderID, order)
				continue
			}
		} else if order.Direction == broker.BuyDirectionShort {
			if pw.currentTick.Bid.GreaterThanOrEqual(order.Limit) {
				pw.fillLimitOrder(orderID, order)
				continue
			}
		}
	}
}

// fillLimitOrder cancels the order if the balance has been spent since it was placed.
func (pw *Paperwallet) fillLimitOrder(orderID string, order broker.Order) {
	price, _ := pw.quoteBuyPrice(order.Direction)
	if err := pw.checkBalance(price, order.Size); err != nil {
		slog.Warn("Limit order cancelled", "OrderID", orderID, "error", err)
		delete(pw.openOrders, orderID)
		return
	}
	pw.openPosition(orderID, order)
}
