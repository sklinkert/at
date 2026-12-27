package ib

import (
	"fmt"
	"strings"

	"github.com/scmhub/ibapi"
	"github.com/shopspring/decimal"
)

const (
	stock = "STK"
	forex = "CASH"
)

// toContract accepts stock symbols like AAPL and currency pairs like EUR.USD.
func toContract(instrument, currency, primaryExchange string) (*ibapi.Contract, error) {
	contract := ibapi.NewContract()
	contract.Symbol, contract.Currency = instrument, currency
	contract.SecType, contract.Exchange, contract.PrimaryExchange = stock, "SMART", primaryExchange
	if base, quote, isPair := strings.Cut(instrument, "."); isPair {
		if len(base) != 3 || len(quote) != 3 {
			return nil, fmt.Errorf("%q is not a currency pair like EUR.USD", instrument)
		}
		contract.Symbol, contract.Currency = base, quote
		contract.SecType, contract.Exchange, contract.PrimaryExchange = forex, "IDEALPRO", ""
	}
	if contract.Symbol == "" || contract.Currency == "" {
		return nil, fmt.Errorf("instrument %q or its currency is missing", instrument)
	}
	return contract, nil
}

// priceStep is the smallest price difference that IB accepts in an order.
func priceStep(secType string, minTick float64, price decimal.Decimal) decimal.Decimal {
	step := decimal.NewFromFloat(minTick)
	cent := decimal.New(1, -2)
	if !step.IsPositive() || (secType == stock && step.LessThan(cent) && price.GreaterThanOrEqual(decimal.NewFromInt(1))) {
		return cent
	}
	return step
}

func roundPrice(secType string, minTick float64, price decimal.Decimal) float64 {
	step := priceStep(secType, minTick, price)
	return price.Div(step).Round(0).Mul(step).InexactFloat64()
}
