package alpaca

import (
	"strings"
	"time"

	"github.com/alpacahq/alpaca-trade-api-go/v3/alpaca"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
)

// Alpaca keeps one position per stock. The client order IDs tell which orders
// are ours, and which position a closing order belongs to.
const (
	entryPrefix = "at-open-"
	closePrefix = "at-close-"
)

// trade is an order that opens a position, and all orders that close it.
type trade struct {
	entry alpaca.Order
	exits []alpaca.Order
}

func toTrades(orders []alpaca.Order) (trades []*trade) {
	byID := map[string]*trade{}
	for _, order := range orders {
		if strings.HasPrefix(order.ClientOrderID, entryPrefix) {
			t := &trade{entry: order, exits: order.Legs}
			byID[order.ID] = t
			trades = append(trades, t)
		}
	}
	for _, order := range orders {
		reference, isClose := strings.CutPrefix(order.ClientOrderID, closePrefix)
		if !isClose {
			continue
		}
		reference, _, _ = strings.Cut(reference, "_")
		if t := byID[reference]; t != nil {
			t.exits = append(t.exits, order)
		}
	}
	return trades
}

// isActive reports whether the order can still be filled.
func isActive(order alpaca.Order) bool {
	switch order.Status {
	case "filled", "canceled", "expired", "rejected", "replaced":
		return false
	}
	return true
}

func (t *trade) direction() broker.BuyDirection {
	if t.entry.Side == alpaca.Sell {
		return broker.BuyDirectionShort
	}
	return broker.BuyDirectionLong
}

func (t *trade) soldQty() (sold decimal.Decimal) {
	for _, exit := range t.exits {
		sold = sold.Add(exit.FilledQty)
	}
	return sold
}

func (t *trade) openQty() decimal.Decimal {
	return t.entry.FilledQty.Sub(t.soldQty())
}

func (t *trade) isOpen() bool {
	return t.openQty().IsPositive()
}

func (t *trade) isClosed() bool {
	return t.entry.FilledQty.IsPositive() && !t.isOpen() && !isActive(t.entry)
}

func (t *trade) isClosing() bool {
	for _, exit := range t.exits {
		if strings.HasPrefix(exit.ClientOrderID, closePrefix) && isActive(exit) {
			return true
		}
	}
	return false
}

func (t *trade) position() broker.Position {
	position := broker.Position{
		Reference:    t.entry.ID,
		Instrument:   t.entry.Symbol,
		BuyDirection: t.direction(),
		BuyTime:      timeOf(t.entry),
		Size:         t.openQty().InexactFloat64(),
	}
	if t.entry.FilledAvgPrice != nil {
		position.BuyPrice = *t.entry.FilledAvgPrice
	}
	for _, leg := range t.entry.Legs {
		if leg.StopPrice != nil {
			position.StopLossPrice = *leg.StopPrice
		} else if leg.LimitPrice != nil {
			position.TargetPrice = *leg.LimitPrice
		}
	}
	if t.isClosed() {
		position.Size = t.entry.FilledQty.InexactFloat64()
		position.SellPrice, position.SellTime = t.sale()
	}
	return position
}

// sale returns the average price and the time of the last fill.
func (t *trade) sale() (price decimal.Decimal, last time.Time) {
	var total decimal.Decimal
	for _, exit := range t.exits {
		if exit.FilledAvgPrice == nil || !exit.FilledQty.IsPositive() {
			continue
		}
		total = total.Add(exit.FilledAvgPrice.Mul(exit.FilledQty))
		if at := timeOf(exit); at.After(last) {
			last = at
		}
	}
	return total.Div(t.soldQty()), last
}

// timeOf returns when the order was filled. Partly filled orders have no such time.
func timeOf(order alpaca.Order) time.Time {
	if order.FilledAt != nil {
		return *order.FilledAt
	}
	return order.UpdatedAt
}

func (t *trade) order() broker.Order {
	position := t.position()
	order := broker.NewMarketOrder(t.direction(), 0, t.entry.Symbol, position.TargetPrice, position.StopLossPrice)
	order.ID = t.entry.ID
	if t.entry.Qty != nil {
		order.Size = t.entry.Qty.InexactFloat64()
	}
	if t.entry.LimitPrice != nil {
		order.Type = broker.OrderTypeLimit
		order.Limit = *t.entry.LimitPrice
	}
	return order
}
