package paperwallet

import (
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/tick"
	"sync"
)

type Option func(paperwallet *Paperwallet)

type Paperwallet struct {
	initialBalance  decimal.Decimal
	balance         decimal.Decimal
	openPositions   map[string]broker.Position
	closedPositions map[string]broker.Position
	openOrders      map[string]broker.Order // orderID -> orders

	tradingFeePercent decimal.Decimal
	totalTradingFee   decimal.Decimal
	slippageAbsolute  decimal.Decimal
	balanceCheck      bool
	equity            equityCurve
	currentTick       tick.Tick
	sync.RWMutex
}

func WithInitialBalance(balance decimal.Decimal) Option {
	return func(paperwallet *Paperwallet) {
		paperwallet.Lock()
		paperwallet.initialBalance = balance
		paperwallet.balance = balance
		paperwallet.Unlock()
	}
}

// WithTradingFeePercent - fee in percent of the price, for every purchase and every sale.
func WithTradingFeePercent(feePercent decimal.Decimal) Option {
	return func(paperwallet *Paperwallet) {
		paperwallet.tradingFeePercent = feePercent
	}
}

// WithSlippage - how much worse than quoted a price is, in units of the price. Prices
// of target orders are guaranteed.
func WithSlippage(slippageAbsolute decimal.Decimal) Option {
	return func(paperwallet *Paperwallet) {
		paperwallet.slippageAbsolute = slippageAbsolute
	}
}

// WithBalanceCheck - reject orders that the balance cannot pay for. Without it, positions
// can be larger than the balance, as with leverage.
func WithBalanceCheck() Option {
	return func(paperwallet *Paperwallet) {
		paperwallet.balanceCheck = true
	}
}

func New(options ...Option) *Paperwallet {
	const defaultBalance = 1000

	pw := &Paperwallet{
		initialBalance:  decimal.NewFromFloat(defaultBalance),
		balance:         decimal.NewFromFloat(defaultBalance),
		openPositions:   map[string]broker.Position{},
		closedPositions: map[string]broker.Position{},
		openOrders:      map[string]broker.Order{},
	}

	for _, option := range options {
		option(pw)
	}
	pw.equity = newEquityCurve(pw.initialBalance.InexactFloat64())

	return pw
}

func (pw *Paperwallet) GetInitialBalance() decimal.Decimal {
	return pw.initialBalance
}

func (pw *Paperwallet) GetBalance() decimal.Decimal {
	return pw.balance
}
