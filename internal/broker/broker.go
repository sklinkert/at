package broker

import (
	"errors"
	"github.com/sklinkert/at/pkg/tick"
)

type BuyDirection int
type OrderType int

const (
	BuyDirectionLong BuyDirection = iota
	BuyDirectionShort

	OrderTypeMarket OrderType = iota
	OrderTypeLimit
)

var (
	ErrPositionNotFound    = errors.New("position not found")
	ErrUnknownBuyDirection = errors.New("unknown buy direction")
)

func (bd BuyDirection) String() string {
	return [...]string{"Long", "Short"}[bd]
}

type Broker interface {
	Buy(order Order) (orderID string, err error)
	CancelOrder(orderID string) error
	Sell(position Position) error
	GetOpenPosition(positionRef string) (position Position, err error)
	GetOpenPositions() ([]Position, error)
	GetOpenOrders() ([]Order, error)
	GetOpenPositionsByInstrument(instrument string) ([]Position, error)
	GetClosedPositions() ([]Position, error)

	// ListenToPriceFeed blocks and calls onTick for every new price, one at a time.
	// onTick returns once the tick is fully processed, including the resulting orders.
	ListenToPriceFeed(onTick func(tick.Tick))
}
