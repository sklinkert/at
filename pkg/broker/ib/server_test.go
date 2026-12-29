package ib

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/scmhub/ibapi"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/broker"
)

const (
	long, short = broker.BuyDirectionLong, broker.BuyDirectionShort
	account     = "DU123"
)

// server behaves like an IB Gateway: it keeps orders and executions over reconnects.
type server struct {
	mu       sync.Mutex
	events   *events
	accounts []string
	details  []ibapi.ContractDetails
	nextID   int64
	orders   []*serverOrder
	execs    []*ibapi.Execution
	held     float64
	fills    int

	refuse         error            // connection attempts fail
	rejections     map[string]int64 // error code by order type
	silent         bool             // no answers to orders
	keepCanceled   bool             // canceling has no effect
	fillMarket     bool             // market orders are filled at once, for 100
	latePositions  bool             // positions are reported after the executions
	onStop         func()           // called after a stop loss was accepted
	cancelRequests []int64
	connects       int
	priceRequests  []int64
	marketDataType int64
	disconnects    int
}

type serverOrder struct {
	*ibapi.Order
	status string
	filled float64
}

func newServer() *server {
	details := ibapi.ContractDetails{MinTick: 0.01}
	details.Contract = ibapi.Contract{ConID: 7, Symbol: "AAPL", SecType: stock, Currency: "USD", Exchange: "NASDAQ"}
	return &server{accounts: []string{account, ""}, details: []ibapi.ContractDetails{details}, nextID: 5, rejections: map[string]int64{}}
}

func (s *server) ConnectContext(_ context.Context, _ string, _ int, clientID int64) error {
	s.connects++
	if s.refuse != nil {
		return s.refuse
	}
	if clientID != 1 {
		return fmt.Errorf("client ID %d", clientID)
	}
	s.events.ManagedAccounts(s.accounts)
	s.events.NextValidID(s.nextID)
	return nil
}

func (s *server) Disconnect() error {
	s.disconnects++
	s.events.ConnectionClosed()
	return nil
}

func (s *server) ReqMarketDataType(marketDataType int64) { s.marketDataType = marketDataType }
func (s *server) ReqMktData(id int64, _ *ibapi.Contract, _ string, _, _ bool, _ []ibapi.TagValue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.priceRequests = append(s.priceRequests, id)
}

func (s *server) ReqContractDetails(id int64, _ *ibapi.Contract) {
	if len(s.details) == 0 {
		s.events.Error(id, 0, 200, "No security definition", "")
		return
	}
	for _, details := range s.details {
		s.events.ContractDetails(id, &details)
	}
	s.events.ContractDetailsEnd(id)
}

func (s *server) ReqOpenOrders() {
	for _, order := range s.orders {
		if !ibapi.OrderStatusFromString(order.status).IsTerminal() {
			s.report(order)
		}
	}
	s.events.OpenOrderEnd()
}

func (s *server) ReqPositions() {
	s.reportPosition()
	s.events.PositionEnd()
}

func (s *server) ReqExecutions(id int64, filter *ibapi.ExecutionFilter) {
	if filter.ClientID != 1 || filter.AcctCode != account {
		s.events.Error(id, 0, 321, "wrong filter", "")
		return
	}
	for _, execution := range s.execs {
		s.events.ExecDetails(id, nil, execution)
	}
	s.events.ExecDetailsEnd(id)
}

func (s *server) report(order *serverOrder) {
	s.events.OpenOrder(order.OrderID, nil, order.Order, &ibapi.OrderState{Status: order.status})
	s.events.OrderStatus(order.OrderID, order.status, ibapi.StringToDecimal(fmt.Sprint(order.filled)), ibapi.ZERO, 0, 0, 0, 0, 1, "", 0)
}

func (s *server) reportPosition() { s.reportHeld(s.held) }

func (s *server) reportHeld(held float64) {
	size := ibapi.StringToDecimal(fmt.Sprint(held))
	s.events.Position(account, &ibapi.Contract{ConID: 7}, size, 0)
	s.events.Position(account, &ibapi.Contract{ConID: 8}, ibapi.ONE, 0)
	s.events.Position("DU999", &ibapi.Contract{ConID: 7}, ibapi.ONE, 0)
}

func connectTo(t *testing.T, s *server, config Config) (*Broker, error) {
	t.Helper()
	if config.TradeFile == "" {
		config.TradeFile = filepath.Join(t.TempDir(), "trades.json")
	}
	b, err := newBroker(t.Context(), "AAPL", config)
	assert.NoError(t.Fatalf, err)
	b.requestTimeout, b.orderTimeout, b.reconnectDelay = 100*time.Millisecond, 100*time.Millisecond, time.Millisecond
	s.events = &events{b: b}
	b.client = s
	return b, b.start()
}

var errRefused = errors.New("connection refused")
