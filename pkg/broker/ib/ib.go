// Package ib trades stocks and currencies with Interactive Brokers. It needs a running
// Trader Workstation (TWS) or IB Gateway.
package ib

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/scmhub/ibapi"
	"github.com/sklinkert/at/pkg/broker"
	"github.com/sklinkert/at/pkg/tick"
)

const (
	DefaultHost = "127.0.0.1"
	DefaultPort = 4002 // IB Gateway with a paper account

	tickQueueSize = 10_000
)

type Config struct {
	Host            string // DefaultHost if empty
	Port            int    // DefaultPort if empty
	ClientID        int64  // 1 if empty. Every bot needs its own, and has to keep it
	Account         string // only needed if the login has several accounts
	Currency        string // of a stock, USD if empty
	PrimaryExchange string // only needed if a stock symbol is ambiguous
	RealMoney       bool   // required for accounts that are not paper accounts
	DelayedPrices   bool   // 15 minutes old, for tests without a market data subscription
	TradeFile       string // at-ib-<account>-<instrument>.json if empty
}

func (c Config) withDefaults() Config {
	if c.Host == "" {
		c.Host = DefaultHost
	}
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	if c.ClientID == 0 {
		c.ClientID = 1
	}
	if c.Currency == "" {
		c.Currency = "USD"
	}
	return c
}

// client is the part of ibapi.EClient that is used. Answers arrive in session.go.
type client interface {
	ConnectContext(ctx context.Context, host string, port int, clientID int64) error
	Disconnect() error
	PlaceOrder(orderID int64, contract *ibapi.Contract, order *ibapi.Order)
	CancelOrder(orderID int64, orderCancel ibapi.OrderCancel)
	ReqMarketDataType(marketDataType int64)
	ReqMktData(reqID int64, contract *ibapi.Contract, genericTickList string, snapshot, regulatorySnapshot bool, options []ibapi.TagValue)
	ReqOpenOrders()
	ReqExecutions(reqID int64, filter *ibapi.ExecutionFilter)
	ReqPositions()
	ReqContractDetails(reqID int64, contract *ibapi.Contract)
}

type Broker struct {
	ctx        context.Context
	config     Config
	client     client
	instrument string
	ticks      chan tick.Tick

	requestTimeout time.Duration
	orderTimeout   time.Duration
	reconnectDelay time.Duration

	mu       sync.Mutex // guards everything below, never held while calling the client
	changed  chan struct{}
	session  session
	contract *ibapi.Contract
	minTick  float64
	file     tradeFile
	trades   []*trade
}

// New connects and restores the trades of earlier runs. Prices are received until ctx is done.
func New(ctx context.Context, instrument string, config Config) (*Broker, error) {
	b, err := newBroker(ctx, instrument, config)
	if err != nil {
		return nil, err
	}
	b.client = ibapi.NewEClient(&events{b: b})
	return b, b.start()
}

func newBroker(ctx context.Context, instrument string, config Config) (*Broker, error) {
	config = config.withDefaults()
	contract, err := toContract(instrument, config.Currency, config.PrimaryExchange)
	if err != nil {
		return nil, err
	}
	return &Broker{
		ctx:            ctx,
		config:         config,
		instrument:     instrument,
		contract:       contract,
		ticks:          make(chan tick.Tick, tickQueueSize),
		changed:        make(chan struct{}),
		requestTimeout: 30 * time.Second,
		orderTimeout:   10 * time.Second,
		reconnectDelay: 15 * time.Second,
	}, nil
}

func (b *Broker) findLocked(reference string) *trade {
	for _, t := range b.trades {
		if t.Reference == reference {
			return t
		}
	}
	return nil
}

func (b *Broker) positions(include func(*trade) bool) (positions []broker.Position) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range b.trades {
		if include(t) {
			positions = append(positions, t.position())
		}
	}
	return positions
}

func (b *Broker) GetOpenPositions() ([]broker.Position, error) {
	return b.positions((*trade).isOpen), nil
}

func (b *Broker) GetClosedPositions() ([]broker.Position, error) {
	return b.positions((*trade).isClosed), nil
}

func (b *Broker) GetOpenPositionsByInstrument(instrument string) ([]broker.Position, error) {
	return b.positions(func(t *trade) bool { return t.isOpen() && t.Order.Instrument == instrument }), nil
}

func (b *Broker) GetOpenPosition(reference string) (broker.Position, error) {
	found := b.positions(func(t *trade) bool { return t.isOpen() && t.Reference == reference })
	if len(found) == 0 {
		return broker.Position{}, broker.ErrPositionNotFound
	}
	return found[0], nil
}

func (b *Broker) GetOpenOrders() (orders []broker.Order, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range b.trades {
		if t.isPending(roleOpen) {
			orders = append(orders, t.Order)
		}
	}
	return orders, nil
}

func (b *Broker) save() {
	if err := b.file.save(b.trades); err != nil {
		slog.Error("Cannot store trades, do not restart the program", "error", err, "file", string(b.file))
	}
}

// notify wakes up waitFor. The caller holds the lock.
func (b *Broker) notify() {
	close(b.changed)
	b.changed = make(chan struct{})
}

// waitFor checks the condition after every message from IB, while holding the lock.
func (b *Broker) waitFor(timeout time.Duration, condition func() bool) bool {
	deadline := time.After(timeout)
	for {
		b.mu.Lock()
		ok, changed := condition(), b.changed
		b.mu.Unlock()
		if ok {
			return true
		}
		select {
		case <-changed:
		case <-deadline:
			return false
		}
	}
}
