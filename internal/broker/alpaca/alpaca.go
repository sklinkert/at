// Package alpaca trades US stocks with https://alpaca.markets.
package alpaca

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/alpacahq/alpaca-trade-api-go/v3/alpaca"
	"github.com/alpacahq/alpaca-trade-api-go/v3/marketdata"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
)

const (
	PaperURL = "https://paper-api.alpaca.markets"
	LiveURL  = "https://api.alpaca.markets"

	ordersPerPage = 500 // maximum of the API
)

type Config struct {
	APIKey    string
	APISecret string
	BaseURL   string          // PaperURL if empty
	Feed      marketdata.Feed // marketdata.IEX if empty
}

type Broker struct {
	ctx           context.Context
	config        Config
	client        *alpaca.Client
	instrument    string
	streamURL     string // for tests
	cancelTimeout time.Duration
	closeTimeout  time.Duration
	pollInterval  time.Duration
}

// withDefaults matters for safety: the SDK trades real money if the URL is empty.
func (c Config) withDefaults() Config {
	if c.BaseURL == "" {
		c.BaseURL = PaperURL
	}
	if c.Feed == "" {
		c.Feed = marketdata.IEX
	}
	return c
}

// New checks the credentials. Prices are received until ctx is done.
func New(ctx context.Context, instrument string, config Config) (*Broker, error) {
	if instrument == "" || strings.Contains(instrument, "/") {
		return nil, fmt.Errorf("%q is not a stock symbol, crypto is not supported", instrument)
	}
	config = config.withDefaults()
	b := &Broker{
		ctx:           ctx,
		config:        config,
		instrument:    instrument,
		cancelTimeout: 10 * time.Second,
		closeTimeout:  10 * time.Second,
		pollInterval:  250 * time.Millisecond,
		client: alpaca.NewClient(alpaca.ClientOpts{
			APIKey: config.APIKey, APISecret: config.APISecret, BaseURL: config.BaseURL,
		}),
	}
	account, err := b.client.GetAccount()
	if err != nil {
		return nil, fmt.Errorf("cannot log in to Alpaca: %w", err)
	}
	if account.TradingBlocked || account.AccountBlocked {
		return nil, errors.New("the Alpaca account is blocked from trading")
	}
	return b, nil
}

func (b *Broker) Buy(order broker.Order) (string, error) {
	request, err := toRequest(order)
	if err != nil {
		return "", err
	}
	if err := b.checkDirection(order); err != nil {
		return "", err
	}
	placed, err := b.client.PlaceOrder(request)
	if err != nil {
		return "", fmt.Errorf("cannot place order: %w", err)
	}
	return placed.ID, nil
}

// checkDirection prevents that an order reduces a position instead of opening one.
func (b *Broker) checkDirection(order broker.Order) error {
	held, err := b.heldQty(order.Instrument)
	if err != nil {
		return err
	}
	isShort := order.Direction == broker.BuyDirectionShort
	if (isShort && held.IsPositive()) || (!isShort && held.IsNegative()) {
		return fmt.Errorf("cannot go %s: the account already holds %s %s", order.Direction, held, order.Instrument)
	}
	trades, err := b.trades(order.Instrument)
	if err != nil {
		return err
	}
	for _, t := range trades {
		if isActive(t.entry) && t.direction() != order.Direction {
			return fmt.Errorf("cannot go %s: order %s in the other direction is still open", order.Direction, t.entry.ID)
		}
	}
	return nil
}

func toRequest(order broker.Order) (alpaca.PlaceOrderRequest, error) {
	if err := order.Valid(); err != nil {
		return alpaca.PlaceOrderRequest{}, err
	}
	qty := decimal.NewFromFloat(order.Size)
	request := alpaca.PlaceOrderRequest{
		Symbol:        order.Instrument,
		Qty:           &qty,
		Side:          alpaca.Buy,
		Type:          alpaca.Market,
		TimeInForce:   alpaca.GTC,
		OrderClass:    alpaca.Simple,
		ClientOrderID: entryPrefix + rand.Text(),
	}
	if order.Direction == broker.BuyDirectionShort {
		request.Side = alpaca.Sell
	}
	if order.Type == broker.OrderTypeLimit {
		request.Type = alpaca.Limit
		request.LimitPrice = roundPrice(order.Limit)
	}
	if !qty.IsInteger() {
		if order.Direction == broker.BuyDirectionShort || order.HasTargetPrice() || order.HasStopLossPrice() {
			return request, fmt.Errorf("size %s: Alpaca needs whole shares for shorts, targets and stop losses", qty)
		}
		request.TimeInForce = alpaca.Day
	}
	if order.HasTargetPrice() {
		request.OrderClass = alpaca.OTO
		request.TakeProfit = &alpaca.TakeProfit{LimitPrice: roundPrice(order.TargetPrice)}
	}
	if order.HasStopLossPrice() {
		request.OrderClass = alpaca.OTO
		request.StopLoss = &alpaca.StopLoss{StopPrice: roundPrice(order.StopLossPrice)}
	}
	if order.HasTargetPrice() && order.HasStopLossPrice() {
		request.OrderClass = alpaca.Bracket
	}
	return request, nil
}

// roundPrice rounds to the decimals that Alpaca accepts.
func roundPrice(price decimal.Decimal) *decimal.Decimal {
	places := int32(2)
	if price.LessThan(decimal.NewFromInt(1)) {
		places = 4
	}
	rounded := price.Round(places)
	return &rounded
}

func (b *Broker) CancelOrder(orderID string) error {
	return b.client.CancelOrder(orderID)
}

// Sell closes the position. Target and stop loss reserve the shares, so they are
// canceled first. It waits for the sale, so that the strategy can open a position
// in the other direction right after.
func (b *Broker) Sell(position broker.Position) error {
	t, err := b.trade(position)
	if err != nil {
		return err
	}
	if t.isClosing() {
		return nil
	}
	held, err := b.heldQty(position.Instrument)
	if err != nil {
		return err
	}
	if t.direction() == broker.BuyDirectionShort {
		held = held.Neg()
	}
	if held.LessThan(t.openQty()) {
		return fmt.Errorf("cannot close %s: the account holds %s of %s shares", position.Reference, held, t.openQty())
	}

	if t, err = b.cancelOpenOrders(position, t); err != nil {
		return err
	}
	if !t.isOpen() {
		return nil // target or stop loss was faster
	}
	if err := b.placeClosingOrder(t); err != nil {
		slog.Error("Position has no target and stop loss anymore, but could not be closed", "error", err, "Reference", position.Reference)
		return err
	}
	b.waitUntilClosed(position, t.openQty(), held)
	return nil
}

// waitUntilClosed gives up after a while, e.g. because the market is closed. The
// closing order stays active.
func (b *Broker) waitUntilClosed(position broker.Position, qty, heldBefore decimal.Decimal) {
	for deadline := time.Now().Add(b.closeTimeout); time.Now().Before(deadline); time.Sleep(b.pollInterval) {
		held, err := b.heldQty(position.Instrument)
		if err != nil {
			slog.Warn("Cannot check if the position is closed", "error", err, "Reference", position.Reference)
			continue
		}
		if held.Abs().LessThanOrEqual(heldBefore.Sub(qty)) {
			return
		}
	}
	slog.Warn("Closing order is not filled yet", "Reference", position.Reference)
}

func (b *Broker) placeClosingOrder(t *trade) error {
	qty := t.openQty()
	request := alpaca.PlaceOrderRequest{
		Symbol:        t.entry.Symbol,
		Qty:           &qty,
		Side:          alpaca.Sell,
		Type:          alpaca.Market,
		TimeInForce:   alpaca.GTC,
		OrderClass:    alpaca.Simple,
		ClientOrderID: closePrefix + t.entry.ID + "_" + rand.Text(),
	}
	if t.direction() == broker.BuyDirectionShort {
		request.Side = alpaca.Buy
	}
	if !qty.IsInteger() {
		request.TimeInForce = alpaca.Day
	}
	if _, err := b.client.PlaceOrder(request); err != nil {
		return fmt.Errorf("cannot place closing order: %w", err)
	}
	return nil
}

func (b *Broker) cancelOpenOrders(position broker.Position, t *trade) (*trade, error) {
	deadline := time.Now().Add(b.cancelTimeout)
	requested := map[string]bool{}
	for {
		waiting := false
		for _, order := range append([]alpaca.Order{t.entry}, t.exits...) {
			if !isActive(order) {
				continue
			}
			waiting = true
			if requested[order.ID] {
				continue
			}
			requested[order.ID] = true
			// Fails if the order was filled or canceled meanwhile, the next check shows it.
			if err := b.client.CancelOrder(order.ID); err != nil {
				slog.Warn("Cannot cancel order", "error", err, "OrderID", order.ID)
			}
		}
		if !waiting {
			return t, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("cannot close %s: its target or stop loss is still active", position.Reference)
		}
		time.Sleep(b.pollInterval)

		var err error
		if t, err = b.trade(position); err != nil {
			return nil, err
		}
	}
}

// heldQty is negative for a short position.
func (b *Broker) heldQty(instrument string) (decimal.Decimal, error) {
	position, err := b.client.GetPosition(instrument)
	var apiErr *alpaca.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
		return decimal.Zero, nil
	}
	if err != nil {
		return decimal.Zero, fmt.Errorf("cannot get position: %w", err)
	}
	if position.Side == "short" {
		return position.Qty.Abs().Neg(), nil
	}
	return position.Qty, nil
}

func (b *Broker) trade(position broker.Position) (*trade, error) {
	trades, err := b.trades(position.Instrument)
	if err != nil {
		return nil, err
	}
	for _, t := range trades {
		if t.entry.ID == position.Reference {
			return t, nil
		}
	}
	return nil, broker.ErrPositionNotFound
}

func (b *Broker) trades(instrument string) ([]*trade, error) {
	var all []alpaca.Order
	seen := map[string]bool{}
	request := alpaca.GetOrdersRequest{
		Status: "all", Limit: ordersPerPage, Direction: "asc", Nested: true, Symbols: []string{instrument},
	}
	for {
		page, err := b.client.GetOrders(request)
		if err != nil {
			return nil, fmt.Errorf("cannot get orders: %w", err)
		}
		found := false
		for _, order := range page {
			if !seen[order.ID] {
				seen[order.ID], found = true, true
				all = append(all, order)
			}
		}
		if len(page) < ordersPerPage || !found {
			return toTrades(all), nil
		}
		// The API compares whole seconds, so pages overlap by one.
		request.After = page[len(page)-1].SubmittedAt.Add(-time.Second)
	}
}

func (b *Broker) GetOpenOrders() ([]broker.Order, error) {
	trades, err := b.trades(b.instrument)
	if err != nil {
		return nil, err
	}
	var orders []broker.Order
	for _, t := range trades {
		if isActive(t.entry) {
			orders = append(orders, t.order())
		}
	}
	return orders, nil
}

func (b *Broker) GetOpenPosition(positionRef string) (broker.Position, error) {
	positions, err := b.GetOpenPositions()
	if err != nil {
		return broker.Position{}, err
	}
	for _, position := range positions {
		if position.Reference == positionRef {
			return position, nil
		}
	}
	return broker.Position{}, broker.ErrPositionNotFound
}

func (b *Broker) GetOpenPositions() ([]broker.Position, error) {
	return b.GetOpenPositionsByInstrument(b.instrument)
}

func (b *Broker) GetOpenPositionsByInstrument(instrument string) ([]broker.Position, error) {
	trades, err := b.trades(instrument)
	if err != nil {
		return nil, err
	}
	var positions []broker.Position
	for _, t := range trades {
		if t.isOpen() {
			positions = append(positions, t.position())
		}
	}
	if len(positions) == 0 {
		return nil, nil
	}
	held, err := b.heldQty(instrument)
	if err != nil {
		return nil, err
	}
	if held.IsZero() {
		slog.Warn("Positions were closed outside of this program", "Instrument", instrument, "Count", len(positions))
		return nil, nil
	}
	return positions, nil
}

func (b *Broker) GetClosedPositions() ([]broker.Position, error) {
	trades, err := b.trades(b.instrument)
	if err != nil {
		return nil, err
	}
	var positions []broker.Position
	for _, t := range trades {
		if t.isClosed() {
			positions = append(positions, t.position())
		}
	}
	return positions, nil
}
