package paperwallet

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"
)

var ErrInsufficientBalance = errors.New("insufficient balance")

// checkBalance makes sure the order can be paid in full. Shorts need the same amount as security.
func (pw *Paperwallet) checkBalance(price decimal.Decimal, size float64) error {
	if !pw.balanceCheck {
		return nil
	}

	cost := price.Mul(decimal.NewFromFloat(size))
	available := pw.availableBalance()
	if cost.GreaterThan(available) {
		return fmt.Errorf("%w: order costs %s, available: %s", ErrInsufficientBalance, cost, available)
	}
	return nil
}

func (pw *Paperwallet) availableBalance() decimal.Decimal {
	available := pw.balance
	for _, position := range pw.openPositions {
		available = available.Sub(position.BuyPrice.Mul(decimal.NewFromFloat(position.Size)))
	}
	return available
}
