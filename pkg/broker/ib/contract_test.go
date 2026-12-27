package ib

import (
	"strings"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
)

func TestToContract(t *testing.T) {
	for instrument, want := range map[string]string{"AAPL": "AAPL STK SMART EUR XETRA", "EUR.USD": "EUR CASH IDEALPRO USD "} {
		c, err := toContract(instrument, "EUR", "XETRA")
		assert.NoError(t.Fatalf, err)
		assert.EqualStrings(t, want, strings.Join([]string{c.Symbol, c.SecType, c.Exchange, c.Currency, c.PrimaryExchange}, " "))
	}
	for _, instrument := range []string{"", "EUR.", "EURO.USD", "EUR.USDT"} {
		_, err := toContract(instrument, "USD", "")
		assert.True(t, err != nil)
	}
}

func TestRoundPrice(t *testing.T) {
	for _, tc := range []struct {
		secType              string
		minTick, price, want float64
	}{
		{stock, 0.01, 100.126, 100.13},
		{stock, 0.0001, 1, 1},
		{stock, 0.0001, 100.1234, 100.12},
		{stock, 0.0001, 0.12344, 0.1234},
		{stock, 0, 5.555, 5.56},
		{stock, 0.05, 10.07, 10.05},
		{forex, 0.00005, 1.234567, 1.23455},
	} {
		assert.EqualFloat64(t, tc.want, roundPrice(tc.secType, tc.minTick, decimal.NewFromFloat(tc.price)))
	}
}
