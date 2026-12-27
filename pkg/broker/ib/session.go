package ib

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/scmhub/ibapi"
	"github.com/shopspring/decimal"
)

// session is what IB has reported since the last connect.
type session struct {
	ready         bool // trades are in sync
	closed        chan struct{}
	nextID        int64 // for orders and requests
	accounts      []string
	held          decimal.Decimal // negative for a short position
	details       []ibapi.ContractDetails
	finished      map[int64]bool
	failures      map[int64]string // by order or request ID
	openOrdersEnd bool
	positionsEnd  bool

	priceRequest int64
	bid, ask     float64
}

func (s *session) takeID() int64 {
	id := s.nextID
	s.nextID++
	return id
}

var errUnknownOutcome = errors.New("the state of a trade is unknown")

func (b *Broker) start() error {
	err := b.connect()
	if err != nil {
		_ = b.client.Disconnect()
	}
	return err
}

// connect asks for everything that happened while the program was not connected.
func (b *Broker) connect() error {
	b.mu.Lock()
	b.session = session{closed: make(chan struct{}), finished: map[int64]bool{}, failures: map[int64]string{}}
	b.mu.Unlock()

	ctx, cancel := context.WithTimeout(b.ctx, b.requestTimeout)
	defer cancel()
	if err := b.client.ConnectContext(ctx, b.config.Host, b.config.Port, b.config.ClientID); err != nil {
		return fmt.Errorf("cannot connect to TWS or IB Gateway at %s:%d: %w", b.config.Host, b.config.Port, err)
	}
	if !b.waitFor(b.requestTimeout, func() bool { return b.session.nextID > 0 && len(b.session.accounts) > 0 }) {
		return errors.New("TWS or IB Gateway does not answer, is the client ID already in use?")
	}
	if err := b.selectAccount(); err != nil {
		return err
	}
	if err := b.loadContract(); err != nil {
		return err
	}
	return b.syncTrades()
}

func (b *Broker) selectAccount() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	accounts := b.session.accounts
	if b.config.Account == "" {
		if len(accounts) != 1 {
			return fmt.Errorf("choose one of the accounts %s", strings.Join(accounts, ", "))
		}
		b.config.Account = accounts[0]
	}
	found := false
	for _, account := range accounts {
		found = found || account == b.config.Account
	}
	if !found {
		return fmt.Errorf("account %s not found", b.config.Account)
	}
	if isPaper := strings.HasPrefix(b.config.Account, "D"); !isPaper && !b.config.RealMoney {
		return fmt.Errorf("%s is a real money account, which has to be allowed explicitly", b.config.Account)
	}

	if b.file != "" {
		return nil
	}
	b.file = tradeFile(b.config.TradeFile)
	if b.file == "" {
		b.file = tradeFile(fmt.Sprintf("at-ib-%s-%s.json", b.config.Account, b.instrument))
	}
	trades, err := b.file.load()
	b.trades = trades
	return err
}

func (b *Broker) loadContract() error {
	b.mu.Lock()
	id := b.session.takeID()
	b.mu.Unlock()
	b.client.ReqContractDetails(id, b.contract)
	if err := b.waitForAnswer(id); err != nil {
		return fmt.Errorf("cannot find %s: %w", b.instrument, err)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if count := len(b.session.details); count != 1 {
		return fmt.Errorf("found %d instruments for %s, set the primary exchange and the currency", count, b.instrument)
	}
	contract := b.session.details[0].Contract
	contract.Exchange = b.contract.Exchange
	b.contract, b.minTick = &contract, b.session.details[0].MinTick
	return nil
}

func (b *Broker) waitForAnswer(id int64) error {
	var failure string
	if !b.waitFor(b.requestTimeout, func() bool {
		failure = b.session.failures[id]
		return failure != "" || b.session.finished[id]
	}) {
		return errors.New("no answer")
	}
	if failure != "" {
		return errors.New(failure)
	}
	return nil
}

func (b *Broker) syncTrades() error {
	b.mu.Lock()
	id := b.session.takeID()
	for _, t := range b.trades {
		for _, o := range t.Orders {
			o.seen = false
		}
	}
	b.mu.Unlock()

	filter := ibapi.NewExecutionFilter()
	filter.ClientID, filter.AcctCode = b.config.ClientID, b.config.Account
	b.client.ReqOpenOrders()
	b.client.ReqPositions()
	if !b.waitFor(b.requestTimeout, func() bool { return b.session.openOrdersEnd && b.session.positionsEnd }) {
		return errors.New("no answer to the request for orders and positions")
	}
	b.client.ReqExecutions(id, filter) // last, it has to include orders that were filled just now
	if err := b.waitForAnswer(id); err != nil {
		return fmt.Errorf("cannot get executions: %w", err)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkMissingOrders(); err != nil {
		return err
	}
	b.session.ready = true
	b.save()
	return nil
}

// checkMissingOrders finds orders that were active, but are unknown to IB now. They could
// have been filled on an earlier day, or canceled by hand.
func (b *Broker) checkMissingOrders() error {
	for _, t := range b.trades {
		for _, o := range t.Orders {
			if !o.Active || o.seen {
				continue
			}
			isFilled := t.filledBy(o.Role).GreaterThanOrEqual(decimal.NewFromFloat(t.Order.Size))
			if !isFilled && (o.Role == roleOpen || !t.isClosed()) {
				return fmt.Errorf("%w: order %d (%s) of trade %s is missing at Interactive Brokers. Check the position there, close it by hand, and delete %s",
					errUnknownOutcome, o.ID, o.Role, t.Reference, b.file)
			}
			o.Active = false
		}
	}
	return nil
}

// events receives all messages from IB. They must not call the client or wait.
type events struct {
	ibapi.Wrapper
	b *Broker
}

func (e *events) update(change func(s *session)) {
	e.b.mu.Lock()
	defer e.b.mu.Unlock()
	change(&e.b.session)
	e.b.notify()
}

func (e *events) ConnectAck()                 {}
func (e *events) MarketDataType(int64, int64) {}

func (e *events) NextValidID(id int64) {
	e.update(func(s *session) { s.nextID = max(s.nextID, id) })
}

func (e *events) ManagedAccounts(accounts []string) {
	e.update(func(s *session) {
		for _, account := range accounts {
			if account != "" {
				s.accounts = append(s.accounts, account)
			}
		}
	})
}

func (e *events) ConnectionClosed() {
	e.update(func(s *session) {
		s.ready = false
		select {
		case <-s.closed:
		default:
			close(s.closed)
		}
	})
}

func (e *events) ContractDetails(_ int64, details *ibapi.ContractDetails) {
	e.update(func(s *session) { s.details = append(s.details, *details) })
}

func (e *events) ContractDetailsEnd(id int64) {
	e.update(func(s *session) { s.finished[id] = true })
}

func (e *events) ExecDetailsEnd(id int64) {
	e.update(func(s *session) { s.finished[id] = true })
}

func (e *events) OpenOrderEnd() { e.update(func(s *session) { s.openOrdersEnd = true }) }
func (e *events) PositionEnd()  { e.update(func(s *session) { s.positionsEnd = true }) }

func (e *events) Position(account string, contract *ibapi.Contract, size ibapi.Decimal, _ float64) {
	e.update(func(s *session) {
		if account == e.b.config.Account && contract.ConID == e.b.contract.ConID {
			s.held = toDecimal(size)
		}
	})
}

func (e *events) OpenOrder(id int64, _ *ibapi.Contract, order *ibapi.Order, state *ibapi.OrderState) {
	e.update(func(*session) {
		if reference, role, ok := parseOrderRef(order.OrderRef); ok {
			if t := e.b.findLocked(reference); t != nil {
				e.b.setStatus(t, t.byID(id, role), state.Status)
			}
		}
	})
}

func (e *events) OrderStatus(id int64, status string, filled, _ ibapi.Decimal, _ float64, _, _ int64, _ float64, clientID int64, _ string, _ float64) {
	e.update(func(*session) {
		if clientID != e.b.config.ClientID {
			return
		}
		for _, t := range e.b.trades {
			if o := t.byID(id, ""); o != nil && o.Active {
				o.Filled = decimal.Max(o.Filled, toDecimal(filled))
				e.b.setStatus(t, o, status)
			}
		}
	})
}

func (b *Broker) setStatus(t *trade, o *orderState, status string) {
	if o == nil {
		return
	}
	o.seen, o.acknowledged = true, true
	if ended := ibapi.OrderStatusFromString(status).IsTerminal(); !ended || !o.Active {
		return
	}
	o.Active = false
	b.save()
	if ibapi.OrderStatusFromString(status) == ibapi.OrderStatusInactive {
		slog.Error("Interactive Brokers rejected an order", "Reference", t.Reference, "order", o.Role)
	}
}

func (e *events) ExecDetails(_ int64, _ *ibapi.Contract, execution *ibapi.Execution) {
	e.update(func(*session) {
		reference, role, ok := parseOrderRef(execution.OrderRef)
		if !ok || execution.AcctNumber != e.b.config.Account {
			return
		}
		t := e.b.findLocked(reference)
		if t == nil {
			slog.Warn("Execution of an unknown trade", "OrderRef", execution.OrderRef)
			return
		}
		// A correction has the same ID, except for the number after the last dot.
		id := execution.ExecID
		if dot := strings.LastIndex(id, "."); dot > 0 {
			id = id[:dot]
		}
		t.Fills[id] = fill{
			Role: role, Size: toDecimal(execution.Shares), Price: decimal.NewFromFloat(execution.Price), Time: parseTime(execution.Time),
		}
		e.b.save()
	})
}

// isNotice reports messages that do not end a request or an order.
func isNotice(code int64) bool {
	switch code {
	case 399, 404: // the order waits, e.g. until the market opens
		return true
	case 202, 10147, 10148: // cancellations: confirmed, or too late
		return true
	}
	return code >= 2100 && code < 2200
}

func (e *events) Error(id int64, _ int64, code int64, message string, _ string) {
	log := slog.With("code", code, "message", message, "ID", id)
	switch {
	case code == 1101: // reconnected to the servers, all subscriptions are lost
		log.Warn("Interactive Brokers restarts the price feed")
		e.update(func(s *session) { s.priceRequest = 0 })
	case isNotice(code):
		log.Debug("Notice from Interactive Brokers")
	default:
		log.Error("Error from Interactive Brokers")
		if id > 0 {
			e.update(func(s *session) {
				s.failures[id] = fmt.Sprintf("%s (%d)", message, code)
				e.b.dropRejected(id)
			})
		}
	}
}

// dropRejected ends orders that IB never accepted. Others get a new status.
func (b *Broker) dropRejected(id int64) {
	for _, t := range b.trades {
		if o := t.byID(id, ""); o != nil && o.Active && !o.acknowledged && o.seen {
			o.Active = false
			b.save()
		}
	}
}

func toDecimal(d ibapi.Decimal) decimal.Decimal {
	value, err := decimal.NewFromString(d.String())
	if err != nil {
		return decimal.Zero
	}
	return value
}

// parseTime reads times like "20261227 10:00:00 US/Eastern" and "20261227-15:00:00" (UTC).
func parseTime(text string) time.Time {
	if t, err := time.Parse("20060102-15:04:05", text); err == nil {
		return t
	}
	if fields := strings.Fields(text); len(fields) == 3 {
		if location, err := time.LoadLocation(fields[2]); err == nil {
			if t, err := time.ParseInLocation("20060102 15:04:05", fields[0]+" "+fields[1], location); err == nil {
				return t.UTC()
			}
		}
	}
	slog.Warn("Unknown time format, using the current time", "time", text)
	return time.Now().UTC()
}
