package ib

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/broker"
)

func testFill(role string, size, price int64, after time.Duration) fill {
	start := time.Date(2026, 1, 5, 15, 0, 0, 0, time.UTC)
	return fill{Role: role, Size: decimal.NewFromInt(size), Price: decimal.NewFromInt(price), Time: start.Add(after)}
}

func testTrade() *trade {
	order := broker.NewMarketOrder(broker.BuyDirectionLong, 4, "AAPL", decimal.NewFromInt(110), decimal.NewFromInt(90))
	return &trade{
		Reference: "REF",
		Order:     order,
		Orders:    []*orderState{{ID: 1, Role: roleOpen, Active: true}, {ID: 2, Role: roleTarget, Active: true}, {ID: 3, Role: roleStop}},
		Fills:     map[string]fill{},
	}
}

func TestTrade_FromOrderToClosedPosition(t *testing.T) {
	tr := testTrade()
	check := func(want string) {
		t.Helper()
		assert.EqualStrings(t, want, fmt.Sprintf("pending=%t open=%t closed=%t", tr.isPending(roleOpen), tr.isOpen(), tr.isClosed()))
	}
	check("pending=true open=false closed=false")
	tr.Fills["1"] = testFill(roleOpen, 1, 94, 0)
	check("pending=true open=true closed=false")
	tr.order(roleOpen).Active, tr.order(roleOpen).Filled = false, decimal.NewFromInt(4)
	check("pending=true open=true closed=false") // an execution is missing
	tr.Fills["2"] = testFill(roleOpen, 3, 90, time.Minute)
	check("pending=false open=true closed=false")

	tr.Fills["3"] = testFill(roleTarget, 1, 110, 2*time.Minute)
	assert.EqualStrings(t, "91 3 0", fmt.Sprint(tr.position().BuyPrice, tr.position().Size, tr.position().SellPrice))
	tr.Fills["4"] = testFill(roleClose, 3, 106, 3*time.Minute)
	check("pending=false open=false closed=true")
	position := tr.position()
	assert.EqualStrings(t, "91 4 107", fmt.Sprint(position.BuyPrice, position.Size, position.SellPrice))
	assert.EqualStrings(t, "2m0s", position.Duration().String())
	assert.EqualStrings(t, "REF AAPL 110 90", fmt.Sprint(position.Reference, " ", position.Instrument, " ", position.TargetPrice, position.StopLossPrice))
}

func TestTrade_ByID(t *testing.T) {
	tr := testTrade()
	assert.True(t, tr.byID(2, "") == tr.Orders[1] && tr.byID(2, roleTarget) == tr.Orders[1])
	assert.True(t, tr.byID(2, roleStop) == nil && tr.byID(9, "") == nil)
	assert.True(t, tr.order(roleClose) == nil && !tr.isPending(roleClose))
	tr.Orders[1].acknowledged = true
	assert.True(t, tr.isAcknowledged(2) && !tr.isAcknowledged(3) && !tr.isAcknowledged(9))
}

func TestParseOrderRef(t *testing.T) {
	reference, role, ok := parseOrderRef(orderRef("REF", roleStop))
	assert.EqualStrings(t, "REF stop true", fmt.Sprint(reference, " ", role, " ", ok))
	for _, ref := range []string{"", "at-REF", "other-REF-stop", "at-REF-stop-x"} {
		_, _, ok := parseOrderRef(ref)
		assert.True(t, !ok)
	}
}

func TestTradeFile(t *testing.T) {
	file := tradeFile(filepath.Join(t.TempDir(), "trades.json"))
	trades, err := file.load()
	assert.NoError(t.Fatalf, err)
	assert.EqualInt(t, 0, len(trades))

	tr := testTrade()
	tr.Fills["1"] = testFill(roleOpen, 4, 94, 0)
	assert.NoError(t.Fatalf, file.save([]*trade{tr}))
	trades, err = file.load()
	assert.NoError(t.Fatalf, err)
	assert.EqualInt(t.Fatalf, 1, len(trades))
	assert.EqualStrings(t, fmt.Sprint(tr.position()), fmt.Sprint(trades[0].position()))
	assert.True(t, trades[0].isPending(roleTarget) && !trades[0].isPending(roleStop))

	assert.NoError(t.Fatalf, os.WriteFile(string(file), []byte("{"), 0o600))
	_, err = file.load()
	assert.ErrorIncludesMessage(t, "cannot read", err)
	_, err = tradeFile(t.TempDir()).load() // a directory
	assert.True(t, err != nil)
}
