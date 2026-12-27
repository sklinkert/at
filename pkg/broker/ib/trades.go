package ib

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/broker"
)

// Every order carries a text like at-<reference>-<role>. IB returns it with the order and
// its executions, so they can be assigned to a trade.
const (
	refPrefix = "at"

	roleOpen   = "open"
	roleTarget = "target"
	roleStop   = "stop"
	roleClose  = "close"
)

func orderRef(reference, role string) string {
	return refPrefix + "-" + reference + "-" + role
}

func parseOrderRef(ref string) (reference, role string, ok bool) {
	parts := strings.Split(ref, "-")
	if len(parts) != 3 || parts[0] != refPrefix {
		return "", "", false
	}
	return parts[1], parts[2], true
}

type orderState struct {
	ID     int64
	Role   string
	Active bool            // IB can still fill it
	Filled decimal.Decimal // as reported with the status, executions can arrive later

	acknowledged bool
	seen         bool // reported by IB since the last connect
}

type fill struct {
	Role  string
	Size  decimal.Decimal
	Price decimal.Decimal
	Time  time.Time
}

// trade is an order that opens a position, and all orders that close it.
type trade struct {
	Reference string
	Order     broker.Order
	Orders    []*orderState
	Fills     map[string]fill // by execution ID
}

func (t *trade) order(role string) *orderState {
	for i := len(t.Orders) - 1; i >= 0; i-- {
		if t.Orders[i].Role == role {
			return t.Orders[i]
		}
	}
	return nil
}

func (t *trade) filled(isEntry bool) (size, value decimal.Decimal, last time.Time) {
	for _, f := range t.Fills {
		if (f.Role == roleOpen) != isEntry {
			continue
		}
		size = size.Add(f.Size)
		value = value.Add(f.Size.Mul(f.Price))
		if f.Time.After(last) {
			last = f.Time
		}
	}
	return size, value, last
}

func (t *trade) filledBy(role string) (size decimal.Decimal) {
	for _, f := range t.Fills {
		if f.Role == role {
			size = size.Add(f.Size)
		}
	}
	return size
}

// isPending reports whether the order can still be filled, or executions are missing.
func (t *trade) isPending(role string) bool {
	o := t.order(role)
	return o != nil && (o.Active || t.filledBy(role).LessThan(o.Filled))
}

func (t *trade) openSize() decimal.Decimal {
	bought, _, _ := t.filled(true)
	sold, _, _ := t.filled(false)
	return bought.Sub(sold)
}

func (t *trade) isOpen() bool {
	return t.openSize().IsPositive()
}

func (t *trade) isClosed() bool {
	bought, _, _ := t.filled(true)
	return bought.IsPositive() && !t.isOpen() && !t.isPending(roleOpen)
}

func (t *trade) position() broker.Position {
	bought, cost, boughtAt := t.filled(true)
	position := broker.Position{
		Reference:     t.Reference,
		Instrument:    t.Order.Instrument,
		BuyDirection:  t.Order.Direction,
		BuyTime:       boughtAt,
		TargetPrice:   t.Order.TargetPrice,
		StopLossPrice: t.Order.StopLossPrice,
		Size:          t.openSize().InexactFloat64(),
	}
	if bought.IsPositive() {
		position.BuyPrice = cost.Div(bought)
	}
	if t.isClosed() {
		sold, revenue, soldAt := t.filled(false)
		position.Size = bought.InexactFloat64()
		position.SellPrice, position.SellTime = revenue.Div(sold), soldAt
	}
	return position
}

// tradeFile keeps the trades, because the IB Gateway only reports the executions of the current day.
type tradeFile string

func (f tradeFile) load() ([]*trade, error) {
	content, err := os.ReadFile(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var trades []*trade
	if err := json.Unmarshal(content, &trades); err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", f, err)
	}
	return trades, nil
}

// save replaces the file at once, a crash cannot leave half of it.
func (f tradeFile) save(trades []*trade) error {
	content, err := json.MarshalIndent(trades, "", "  ")
	if err != nil {
		return err
	}
	temporary := string(f) + ".tmp"
	if err := os.WriteFile(temporary, content, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, string(f))
}

// byID searches any role if role is empty.
func (t *trade) byID(id int64, role string) *orderState {
	for _, o := range t.Orders {
		if o.ID == id && (role == "" || o.Role == role) {
			return o
		}
	}
	return nil
}

func (t *trade) isAcknowledged(id int64) bool {
	o := t.byID(id, "")
	return o != nil && o.acknowledged
}
