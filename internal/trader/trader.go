package trader

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/internal/strategy"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
)

type Trader struct {
	ctx                       context.Context
	StartTime                 time.Time
	Instrument                string
	running                   bool
	clog                      *slog.Logger
	broker                    broker.Broker
	strategy                  strategy.Strategy
	tickRepository            TickRepository
	tickRecorder              *tickRecorder
	candleRepository          CandleRepository
	performanceRepository     PerformanceRepository
	today                     *ohlc.OHLC
	maxConcurrentPositions    int
	reversedPerformanceInPips map[ohlc.OHLC]float64
	positionBuyTime           map[string]time.Time
	openCandles               []*ohlc.OHLC // strategy's candle + today's candle
	closedCandles             []*ohlc.OHLC
	lastReceivedTick          *tick.Tick
	gitRev                    string
	candleSubscribers         []CandleSubscriber
	positionSubscribers       []PositionSubscriber
	orderSubscribers          []OrderSubscriber
	closedPositionReferences  map[string]bool
	currencyCode              string
	timezone                  *time.Location
	sync.Mutex
}

type PositionSubscriber interface {
	OnPosition(position broker.Position)
}

type CandleSubscriber interface {
	OnCandle(candle ohlc.OHLC)
}

type OrderSubscriber interface {
	OnOrder(order broker.Order)
}

type Option func(*Trader)

func WithBroker(broker broker.Broker) Option {
	return func(trader *Trader) {
		trader.broker = broker
	}
}

func WithCandleSubscription(subscriber CandleSubscriber) Option {
	return func(trader *Trader) {
		trader.candleSubscribers = append(trader.candleSubscribers, subscriber)
	}
}

func WithPositionSubscription(subscriber PositionSubscriber) Option {
	return func(trader *Trader) {
		trader.positionSubscribers = append(trader.positionSubscribers, subscriber)
	}
}

//func WithOrderSubscription(subscriber OrderSubscriber) Option {
//	return func(trader *Trader) {
//		trader.orderSubscribers = append(trader.orderSubscribers, subscriber)
//	}
//}
//
//func WithGatherPerformanceData() Option {
//	return func(trader *Trader) {
//		trader.gatherPerformanceData = true
//	}
//}

// WithPersistTickData stores every valid tick, so that a backtest can replay it.
func WithPersistTickData(ticks TickRepository) Option {
	return func(trader *Trader) {
		trader.tickRepository = ticks
	}
}

// WithPersistCandleData stores every closed candle.
func WithPersistCandleData(candles CandleRepository) Option {
	return func(trader *Trader) {
		trader.candleRepository = candles
	}
}

// WithPersistPerformance is required for SavePerformanceRecord.
func WithPersistPerformance(records PerformanceRepository) Option {
	return func(trader *Trader) {
		trader.performanceRepository = records
	}
}

func WithStrategy(strategy strategy.Strategy) Option {
	return func(trader *Trader) {
		trader.strategy = strategy
	}
}

func WithCurrencyCode(currencyCode string) Option {
	return func(trader *Trader) {
		trader.currencyCode = currencyCode
	}
}

func WithFeedStoredCandles(strategy strategy.Strategy, repository CandleRepository) Option {
	return func(trader *Trader) {
		var limit = int(strategy.GetWarmUpCandleAmount())
		var candlePeriod = strategy.GetCandleDuration()

		slog.Info(fmt.Sprintf("Searching for warmup candles with period %s", candlePeriod))

		candles, err := repository.FindLatest(trader.ctx, trader.Instrument, candlePeriod, limit)
		if err != nil {
			panic(fmt.Sprintf("fetching stored candles failed: %v", err))
		}

		slog.Info(fmt.Sprintf("WithFeedStoredCandles: Sending %d candles to strategy for warming up", len(candles)))
		for _, candle := range candles {
			candle.ForceClose()
			strategy.OnWarmUpCandle(&candle)
		}
	}
}

func New(ctx context.Context, instrument, gitRev string, options ...Option) *Trader {
	var clog = slog.With(
		"INSTRUMENT", instrument,
		"GIT_REV", gitRev,
	)
	tr := &Trader{
		ctx:                       ctx,
		Instrument:                instrument,
		StartTime:                 time.Now(),
		clog:                      clog,
		reversedPerformanceInPips: make(map[ohlc.OHLC]float64),
		positionBuyTime:           make(map[string]time.Time),
		closedPositionReferences:  make(map[string]bool),
		gitRev:                    gitRev,
		currencyCode:              "USD", // default
	}

	for _, option := range options {
		option(tr)
	}

	return tr
}

func (tr *Trader) ID() string {
	return fmt.Sprintf("rev_%s_strategy_%s", tr.gitRev, tr.strategy.Name())
}

func (tr *Trader) Start() error {
	timezone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		return fmt.Errorf("unable to load timezone: %w", err)
	}

	tr.Lock()
	if tr.running {
		tr.Unlock()
		return errors.New("already running")
	}
	tr.running = true
	tr.timezone = timezone
	if tr.tickRepository != nil {
		tr.tickRecorder = newTickRecorder(tr.ctx, tr.tickRepository)
	}
	tr.Unlock()

	tr.clog.Info("Starting trader")
	tr.broker.ListenToPriceFeed(tr.receiveTick)
	tr.stopRecording()

	return nil
}

func (tr *Trader) stopRecording() {
	tr.Lock()
	recorder := tr.tickRecorder
	tr.tickRecorder = nil
	tr.Unlock()

	if recorder != nil {
		recorder.close()
	}
}

func (tr *Trader) Stop() error {
	tr.Lock()
	defer tr.Unlock()

	if !tr.running {
		return errors.New("already stopped")
	}
	tr.clog.Info("Stopping trader")

	tr.running = false
	tr.printPositionPerformanceByNotes()

	return nil
}

func (tr *Trader) GetClosedPositions() ([]broker.Position, error) {
	positions, err := tr.broker.GetClosedPositions()
	if err != nil {
		return []broker.Position{}, err
	}
	for i := range positions {
		positions[i].CandleBuyTime = tr.positionBuyTime[positions[i].Reference]
	}
	return positions, nil
}

func (tr *Trader) processTodayCandle(currentTick tick.Tick) {
	const eodPeriod = time.Hour * 24 * 1 // 1d

	if tr.today == nil || tr.today.Start.Day() != currentTick.Datetime.Day() {
		if tr.today != nil {
			tr.today.ForceClose()
		}
		tr.today = ohlc.New(tr.Instrument, currentTick.Datetime, eodPeriod, false)
	}
	tr.today.NewPrice(currentTick.Bid, currentTick.Datetime)
}

func (tr *Trader) getOpenPositions() ([]broker.Position, error) {
	positions, err := tr.broker.GetOpenPositions()
	if err != nil {
		return []broker.Position{}, err
	}
	for i := range positions {
		positions[i].CandleBuyTime = tr.positionBuyTime[positions[i].Reference]
	}
	return positions, nil
}

func (tr *Trader) persistCandle(candle ohlc.OHLC) {
	if err := tr.candleRepository.Create(tr.ctx, candle); err != nil {
		tr.clog.Error("Cannot persist candle", "error", err, "candle", candle.String())
	}
}

func (tr *Trader) receiveTick(currentTick tick.Tick) {
	tr.Lock()
	defer tr.Unlock()

	if !tr.running {
		return
	}

	currentTick.Datetime = currentTick.Datetime.In(tr.timezone)

	if err := currentTick.Validate(); err != nil {
		tr.clog.Debug(fmt.Sprintf("Invalid tick data received: %+v", currentTick), "error", err)
		return
	}

	if tr.tickRecorder != nil {
		tr.tickRecorder.record(currentTick)
	}
	tr.processTodayCandle(currentTick)
	tr.processTick(currentTick)
}

func (tr *Trader) processTick(currentTick tick.Tick) {
	var closedCandles = tr.processTickByOpenCandles(currentTick)

	tr.strategy.OnTick(currentTick)

	for _, closedCandle := range closedCandles {
		tr.processClosedCandle(closedCandle, currentTick)
	}
}

func (tr *Trader) processClosedCandle(closedCandle *ohlc.OHLC, currentTick tick.Tick) {
	tr.clog.Debug(fmt.Sprintf("Processing closed candle: %s", closedCandle))

	if !closedCandle.HasPriceData() {
		tr.clog.Debug(fmt.Sprintf("processClosedCandle: candle has missing price data, cannot process further: %s", closedCandle))
		return
	}

	if tr.strategy.GetCandleDuration() != closedCandle.Duration {
		return
	}

	// Orders
	openOrders, err := tr.broker.GetOpenOrders()
	if err != nil {
		tr.clog.Error("Cannot get open orders", "error", err)
		return
	}
	tr.strategy.OnOrder(openOrders)

	// Positions
	openPositions, err := tr.getOpenPositions()
	if err != nil {
		tr.clog.Error("Cannot get open positions", "error", err)
		return
	}
	closedPositions, err := tr.GetClosedPositions()
	if err != nil {
		tr.clog.Error("Cannot get closed positions", "error", err)
		return
	}
	tr.detectClosedPositions(closedPositions)
	tr.processOpenPositions(closedCandle, openPositions)
	tr.strategy.OnPosition(openPositions, closedPositions)

	// Candle
	toOpen, toClose, toClosePositions := tr.strategy.OnCandle(tr.closedCandles)
	tr.processClosableOrders(toClose)
	tr.processClosablePositions(toClosePositions)
	tr.processOrders(closedCandle, currentTick, toOpen)

	for _, subscriber := range tr.candleSubscribers {
		subscriber.OnCandle(*closedCandle)
	}
}

func (tr *Trader) processClosableOrders(orders []broker.Order) {
	for _, order := range orders {
		if err := tr.broker.CancelOrder(order.ID); err != nil {
			tr.clog.Error("Unable to cancel order", "error", err, "OrderID", order.ID)
		}
	}
}

func (tr *Trader) processOpenPositions(candle *ohlc.OHLC, openPositions []broker.Position) {
	for _, openPosition := range openPositions {
		_, exists := tr.positionBuyTime[openPosition.Reference]
		if !exists {
			tr.positionBuyTime[openPosition.Reference] = candle.Start
		}
	}
}

func (tr *Trader) processClosablePositions(toClose []broker.Position) {
	for _, position := range toClose {
		if err := tr.broker.Sell(position); err != nil {
			tr.clog.Error("Unable to sell position", "error", err, "Reference", position.Reference)
		}
	}
}

// processOrders - Execute order and open new positions
func (tr *Trader) processOrders(candle *ohlc.OHLC, currentTick tick.Tick, toOpen []broker.Order) {
	for _, order := range toOpen {
		order.CurrencyCode = tr.currencyCode

		_, err := tr.broker.Buy(order)
		if err != nil {
			tr.clog.Error(fmt.Sprintf("Unable to open position: %+v", order), "error", err)
			continue
		}

		tr.clog.Info(fmt.Sprintf("Got new order: %s", order.String()))

		for _, subscriber := range tr.orderSubscribers {
			subscriber.OnOrder(order)
		}
	}
}

func (tr *Trader) processTickByOpenCandles(currentTick tick.Tick) (closedCandles []*ohlc.OHLC) {
	var stillOpenCandles []*ohlc.OHLC

	defer func() {
		lastReceivedTick := currentTick
		tr.lastReceivedTick = &lastReceivedTick
		tr.openCandles = stillOpenCandles
	}()

	if len(tr.openCandles) == 0 {
		candle := ohlc.New(tr.Instrument, currentTick.Datetime, tr.strategy.GetCandleDuration(), true)
		tr.openCandles = append(tr.openCandles, candle)

		if tr.candleRepository != nil && tr.strategy.GetCandleDuration() != time.Hour*24 {
			candle := ohlc.New(tr.Instrument, currentTick.Datetime, time.Hour*24, true)
			tr.openCandles = append(tr.openCandles, candle)
		}
	}

	for _, candle := range tr.openCandles {
		switch candle.Duration {
		case time.Hour * 24:
			if tr.lastReceivedTick != nil && tr.lastReceivedTick.Datetime.Day() != currentTick.Datetime.Day() {
				candle.ForceClose()
			}
		case time.Hour:
			if tr.lastReceivedTick != nil && tr.lastReceivedTick.Datetime.Hour() != currentTick.Datetime.Hour() {
				candle.ForceClose()
			}
		}

		isOpen := candle.NewPrice(currentTick.Price(), currentTick.Datetime)
		if isOpen {
			stillOpenCandles = append(stillOpenCandles, candle)
			continue
		}

		newCandle := tr.closeCandle(currentTick, candle)
		stillOpenCandles = append(stillOpenCandles, newCandle)
		closedCandles = append(closedCandles, candle)
	}
	return
}

func (tr *Trader) closeCandle(tick tick.Tick, candle *ohlc.OHLC) (newCandle *ohlc.OHLC) {
	// The daily candle is only stored, the strategy must not see it.
	if candle.Duration == tr.strategy.GetCandleDuration() {
		tr.closedCandles = append(tr.closedCandles, candle)
	}

	var candlesToKeep = 100
	if len(tr.closedCandles) > candlesToKeep {
		tr.closedCandles = tr.closedCandles[len(tr.closedCandles)-candlesToKeep:]
	}

	if tr.candleRepository != nil {
		go tr.persistCandle(*candle)
	}

	// Replace closed OHLC from openOHLCs list
	openCandle := ohlc.New(candle.Instrument, tick.Datetime, candle.Duration, true)
	openCandle.NewPrice(tick.Price(), tick.Datetime)
	return openCandle
}

func (tr *Trader) detectClosedPositions(brokerClosedPositions []broker.Position) {
	for _, closedByBroker := range brokerClosedPositions {
		_, exists := tr.closedPositionReferences[closedByBroker.Reference]
		if !exists {
			tr.closePosition(closedByBroker)
			tr.closedPositionReferences[closedByBroker.Reference] = true
		}
	}
}

func (tr *Trader) closePosition(position broker.Position) {
	for _, subscriber := range tr.positionSubscribers {
		subscriber.OnPosition(position)
	}
}
