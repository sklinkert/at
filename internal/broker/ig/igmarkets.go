package ig

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/tick"
	"github.com/sklinkert/igmarkets"
)

const openPositionsRefreshInterval = time.Second * 5
const closedPositionsRefreshInterval = time.Second * 5
const maxConfirmAttempts = 10
const requestTimeout = time.Second * 30

type Broker struct {
	igHandle                   *igmarkets.IGMarkets
	instrument                 string
	loc                        *time.Location
	cachedOpenPositions        []broker.Position
	cachedClosedPositions      []broker.Position
	openPositionsLastChecked   time.Time
	closedPositionsLastChecked time.Time
	confirmDelay               time.Duration
	sync.RWMutex
}

// New creates new broker instance and does the API login
func New(instrument string, apiURL, apiKey, accountID, identifier, password string) (*Broker, error) {
	ctx, cancel := requestContext()
	defer cancel()
	var igHandle = igmarkets.New(apiURL, apiKey, accountID, identifier, password)
	if err := igHandle.Login(ctx); err != nil {
		return nil, err
	}

	locBerlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		return nil, fmt.Errorf("cannot load time zone: %w", err)
	}

	b := &Broker{
		igHandle:     igHandle,
		instrument:   instrument,
		loc:          locBerlin,
		confirmDelay: time.Second,
	}

	go b.refreshIGToken()

	return b, nil
}

// refreshIGHandle - new handle with fresh token
func (b *Broker) refreshIGToken() {
	for {
		time.Sleep(time.Second * 50)

		now := time.Now().In(b.loc)
		if !areMarketsOpen(now) {
			continue
		}
		slog.Debug("Refreshing IG token")

		b.Lock()
		ctx, cancel := requestContext()
		if err := b.igHandle.Login(ctx); err != nil {
			slog.Error("Failed to refresh IG token", "error", err)
		}
		cancel()
		b.Unlock()
	}
}

// requestContext keeps a request that never ends from blocking all others.
func requestContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), requestTimeout)
}

func toDirection(direction broker.BuyDirection) string {
	switch direction {
	case broker.BuyDirectionLong:
		return igmarkets.DirectionBuy
	case broker.BuyDirectionShort:
		return igmarkets.DirectionSell
	default:
		return ""
	}
}

func (b *Broker) Buy(order broker.Order) (string, error) {
	if order.Type != broker.OrderTypeMarket {
		// TODO
		return "", errors.New("limit order currently not supported")
	}

	orderID, _, err := b.BuyMarket(order)
	return orderID, err
}

func (b *Broker) BuyMarket(order broker.Order) (string, broker.Position, error) {
	b.Lock()
	defer b.Unlock()

	igDirection := toDirection(order.Direction)
	clog := slog.With(
		"Instrument", order.Instrument,
		"Size", order.Size,
		"TargetPrice", order.TargetPrice.String(),
		"StopLossPrice", order.StopLossPrice.String(),
		"CurrencyCode", order.CurrencyCode,
		"Direction", igDirection,
	)

	igOrder := igmarkets.OTCOrderRequest{
		Epic:         order.Instrument,
		OrderType:    igmarkets.OrderTypeMarket,
		CurrencyCode: order.CurrencyCode,
		Direction:    igDirection,
		Size:         order.Size,
		Expiry:       igmarkets.ExpiryNone,
		LimitLevel:   order.TargetPrice.InexactFloat64(),
		StopLevel:    order.StopLossPrice.InexactFloat64(),
		//GuaranteedStop: true,
		ForceOpen: true,
	}

	clog.Debug(fmt.Sprintf("New order: %v", order))

	now := time.Now()
	ctx, cancel := requestContext()
	defer cancel()
	defer b.invalidateCache() // the position may exist even if this fails
	dealRef, err := b.igHandle.PlaceOTCOrder(ctx, igOrder)
	if err != nil {
		clog.Error("Unable to place order", "error", err)
		return "", broker.Position{}, err
	}

	clog = clog.With("Reference", dealRef)
	clog.Info(fmt.Sprintf("New order placed successfully. Took %s", time.Since(now)))

	confirmation, err := b.confirm(dealRef.DealReference)
	if err != nil {
		clog.Error("Order is not confirmed, check it at IG", "error", err)
		return "", broker.Position{}, err
	}

	if confirmation.Status != "OPEN" {
		clog.Error(fmt.Sprintf("Unexpected order status: %+v", confirmation), "Status", confirmation.Status)
		return "", broker.Position{}, fmt.Errorf("unexpected order status %q: %s", confirmation.Status, confirmation.Reason)
	}
	if len(confirmation.AffectedDeals) == 0 {
		return "", broker.Position{}, fmt.Errorf("confirmation of %s contains no deal", dealRef.DealReference)
	}

	return dealRef.DealReference, broker.Position{
		Reference:     toInternalReference(confirmation.AffectedDeals[0].DealID, confirmation.DealReference),
		Instrument:    confirmation.Epic,
		BuyPrice:      decimal.NewFromFloat(confirmation.Level),
		BuyTime:       time.Now(),
		BuyDirection:  order.Direction,
		TargetPrice:   decimal.NewFromFloat(confirmation.LimitLevel),
		StopLossPrice: decimal.NewFromFloat(confirmation.StopLevel),
		Size:          order.Size,
	}, nil
}

// confirm waits until IG has processed the deal.
func (b *Broker) confirm(dealReference string) (*igmarkets.OTCDealConfirmation, error) {
	var lastErr error
	for range maxConfirmAttempts {
		time.Sleep(b.confirmDelay)
		ctx, cancel := requestContext()
		confirmation, err := b.igHandle.GetDealConfirmation(ctx, dealReference)
		cancel()
		if err == nil {
			return confirmation, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("cannot confirm deal %s: %w", dealReference, lastErr)
}

func (b *Broker) invalidateCache() {
	b.openPositionsLastChecked = time.Time{}
	b.closedPositionsLastChecked = time.Time{}
}

func toInternalReference(dealID, dealReference string) string {
	return fmt.Sprintf("%s:%s", dealID, dealReference)
}

func fromInternalReference(position broker.Position) (dealID, dealReference string) {
	s := strings.Split(position.Reference, ":")
	if len(s) != 2 {
		panic(fmt.Sprintf("Malformed internal reference: %q", position.Reference))
	}
	return s[0], s[1]
}

func (b *Broker) Sell(position broker.Position) error {
	b.Lock()
	defer b.Unlock()

	clog := slog.With("Reference", position.Reference)
	clog.Info("Sell called")

	var closeDirection broker.BuyDirection
	switch position.BuyDirection {
	case broker.BuyDirectionLong:
		closeDirection = broker.BuyDirectionShort
	case broker.BuyDirectionShort:
		closeDirection = broker.BuyDirectionLong
	default:
		return fmt.Errorf("unexpected direction of position +%v", position)
	}

	dealID, _ := fromInternalReference(position)
	closeReq := igmarkets.OTCPositionCloseRequest{
		DealID:    dealID,
		OrderType: igmarkets.OrderTypeMarket,
		Direction: toDirection(closeDirection),
		Size:      position.Size,
		Expiry:    igmarkets.ExpiryNone,
	}

	ctx, cancel := requestContext()
	defer cancel()
	defer b.invalidateCache()
	dealRef, err := b.igHandle.CloseOTCPosition(ctx, closeReq)
	if err != nil {
		clog.Error("Unable to close position", "error", err)
		return err
	}

	confirmation, err := b.confirm(dealRef.DealReference)
	if err != nil {
		clog.Error("Cannot get deal confirmation", "error", err)
		return err
	}
	if confirmation.DealStatus != "ACCEPTED" {
		return fmt.Errorf("cannot close position %s: %s %s", position.Reference, confirmation.DealStatus, confirmation.Reason)
	}

	clog.Info("Deal confirmed",
		"DealRef", dealRef.DealReference,
		"DealStatus", confirmation.DealStatus,
		"Profit", confirmation.Profit,
		"Currency", confirmation.ProfitCurrency,
		"Reason", confirmation.Reason,
		"Level", confirmation.Level,
	)

	return nil
}

func (b *Broker) GetOpenPosition(positionRef string) (position broker.Position, err error) {
	positions, err := b.GetOpenPositions()
	if err != nil {
		return broker.Position{}, err
	}
	for _, position := range positions {
		_, dealReference := fromInternalReference(position)
		if dealReference == positionRef {
			return position, nil
		}
	}
	return broker.Position{}, broker.ErrPositionNotFound
}

// GetOpenPositionsByInstrument returns all open positions for given instrument name
func (b *Broker) GetOpenPositionsByInstrument(instrument string) ([]broker.Position, error) {
	positions, err := b.GetOpenPositions()
	if err != nil {
		return []broker.Position{}, err
	}

	var foundPositions []broker.Position
	for _, position := range positions {
		if position.Instrument == instrument {
			foundPositions = append(foundPositions, position)
		}
	}
	return foundPositions, nil
}

func (b *Broker) GetOpenPositions() ([]broker.Position, error) {
	b.RLock()
	defer b.RUnlock()

	if time.Since(b.openPositionsLastChecked).Seconds() < openPositionsRefreshInterval.Seconds() {
		return b.cachedOpenPositions, nil
	}

	var positions []broker.Position
	ctx, cancel := requestContext()
	defer cancel()
	posResponse, err := b.igHandle.GetPositions(ctx)
	if err != nil {
		return positions, err
	}

	for _, positionData := range posResponse.Positions {
		position := positionData.Position

		var direction broker.BuyDirection
		switch position.Direction {
		case igmarkets.DirectionBuy:
			direction = broker.BuyDirectionLong
		case igmarkets.DirectionSell:
			direction = broker.BuyDirectionShort
		default:
			return positions, fmt.Errorf("unexpected buy direction: %+v", position)
		}

		buyTime, err := time.Parse("2006-01-02T15:04:05", position.CreatedDateUTC)
		if err != nil {
			return positions, fmt.Errorf("cannot parse CreatedDateUTC: %+v", position)
		}

		positions = append(positions, broker.Position{
			Reference:     toInternalReference(position.DealID, position.DealReference),
			Instrument:    positionData.MarketData.Epic,
			BuyPrice:      decimal.NewFromFloat(position.Level),
			BuyTime:       buyTime,
			BuyDirection:  direction,
			TargetPrice:   decimal.NewFromFloat(position.LimitLevel),
			StopLossPrice: decimal.NewFromFloat(position.StopLevel),
			Size:          position.Size,
		})
	}

	b.RUnlock()
	b.Lock()
	b.cachedOpenPositions = positions
	b.openPositionsLastChecked = time.Now()
	b.Unlock()
	b.RLock()
	return positions, nil
}

func (b *Broker) GetClosedPositions() ([]broker.Position, error) {
	b.RLock()
	defer b.RUnlock()

	if time.Since(b.closedPositionsLastChecked).Seconds() < closedPositionsRefreshInterval.Seconds() {
		return b.cachedClosedPositions, nil
	}

	var positions []broker.Position
	const transactionType = "ALL_DEAL"
	var last24h = time.Now().Add(-(time.Hour * 24))
	ctx, cancel := requestContext()
	defer cancel()
	transResponse, err := b.igHandle.GetTransactions(ctx, transactionType, last24h)
	if err != nil {
		return positions, err
	}

	for _, transaction := range transResponse.Transactions {
		if transaction.CashTransaction {
			continue // e.g. interest
		}
		position, err := toClosedPosition(transaction)
		if err != nil {
			return nil, err
		}
		positions = append(positions, position)
	}

	b.RUnlock()
	b.Lock()
	b.cachedClosedPositions = positions
	b.closedPositionsLastChecked = time.Now()
	b.Unlock()
	b.RLock()

	return positions, nil
}

func toClosedPosition(transaction igmarkets.Transaction) (broker.Position, error) {
	buyTime, buyTimeErr := time.Parse("2006-01-02T15:04:05", transaction.OpenDateUtc)
	sellTime, sellTimeErr := time.Parse("2006-01-02T15:04:05", transaction.DateUTC)
	buyPrice, buyPriceErr := decimal.NewFromString(transaction.OpenLevel)
	sellPrice, sellPriceErr := decimal.NewFromString(transaction.CloseLevel)
	size, sizeErr := decimal.NewFromString(transaction.Size)
	if err := errors.Join(buyTimeErr, sellTimeErr, buyPriceErr, sellPriceErr, sizeErr); err != nil {
		return broker.Position{}, fmt.Errorf("cannot parse transaction %+v: %w", transaction, err)
	}

	direction := broker.BuyDirectionLong
	if size.IsNegative() {
		direction = broker.BuyDirectionShort
	}
	return broker.Position{
		Reference:    transaction.Reference,
		Instrument:   transaction.InstrumentName,
		BuyDirection: direction,
		BuyPrice:     buyPrice,
		BuyTime:      buyTime,
		SellPrice:    sellPrice,
		SellTime:     sellTime,
		Size:         size.Abs().InexactFloat64(),
	}, nil
}

func (b *Broker) ListenToPriceFeed(onTick func(tick.Tick)) {
	for {
		if areMarketsOpen(time.Now()) {
			err := b.receivePrices(context.Background(), onTick)
			slog.Error("IG price stream stopped, starting it again", "error", err)
		}
		time.Sleep(time.Second * 5)
	}
}

// receivePrices blocks until ctx is done or the stream cannot be started. Lost
// connections are restored by the library.
func (b *Broker) receivePrices(ctx context.Context, onTick func(tick.Tick)) error {
	connection, err := b.igHandle.NewLightStreamerConnection(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = connection.Close() }()

	const bufferSize = 100
	prices, err := connection.SubscribePrices(ctx, bufferSize, b.instrument)
	if err != nil {
		return fmt.Errorf("cannot subscribe to prices of %s: %w", b.instrument, err)
	}
	for price := range prices {
		currentTick, err := toTick(price, time.Now())
		if err != nil {
			slog.Error("Ignoring price", "error", err, "Epic", price.Epic)
			continue
		}
		onTick(currentTick)
	}
	return errors.New("price stream was closed")
}

func toTick(market igmarkets.PriceTick, now time.Time) (tick.Tick, error) {
	const maxTimeDelta = time.Minute * 5

	if now.Sub(market.Time).Abs() > maxTimeDelta {
		return tick.Tick{}, fmt.Errorf("price is from %s, now is %s", market.Time.UTC(), now.UTC())
	}
	currentTick := tick.New(market.Epic, market.Time, decimal.NewFromFloat(market.Bid), decimal.NewFromFloat(market.Ask))
	return currentTick, currentTick.Validate()
}

func areMarketsOpen(now time.Time) bool {
	now = now.UTC()
	if now.Weekday() == time.Friday && now.Hour() >= 22 {
		return false
	}
	if now.Weekday() == time.Saturday {
		return false
	}
	if now.Weekday() == time.Sunday && now.Hour() < 22 {
		return false
	}
	return true
}

func (b *Broker) CancelOrder(orderID string) error {
	// TODO
	return errors.New("not supported")
}

// GetOpenOrders is always empty: market orders become positions at once, and
// limit orders are not supported.
func (b *Broker) GetOpenOrders() ([]broker.Order, error) {
	return nil, nil
}
