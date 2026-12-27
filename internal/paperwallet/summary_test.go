package paperwallet

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
)

func TestPrintSummary_ListsOpenPositions(t *testing.T) {
	var log bytes.Buffer
	defer slog.SetDefault(slog.Default())
	pw := New()
	setPrice(pw, 100)
	buy(t, pw, broker.BuyDirectionLong, 2)
	setPrice(pw, 103)

	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	pw.PrintSummary()
	assert.EqualInt(t, 1, strings.Count(log.String(), "\n"))
	assert.True(t, strings.Contains(log.String(), "EntryLevel=  100 Now=  103 ->     6"))
}

func TestCloseAllOpenPositions(t *testing.T) {
	pw := New()
	setPrice(pw, 100)
	first := buy(t, pw, broker.BuyDirectionLong, 1)
	buy(t, pw, broker.BuyDirectionShort, 1)

	found, err := pw.GetOpenPosition(first.Reference)
	assert.NoError(t, err)
	assert.EqualStrings(t, first.Reference, found.Reference)

	setPrice(pw, 110)
	pw.CloseAllOpenPositions()
	open, _ := pw.GetOpenPositionsByInstrument("")
	assert.EqualInt(t, 0, len(open))
	closed, _ := pw.GetClosedPositions()
	assert.EqualInt(t, 2, len(closed))
	assert.EqualInt(t, 1, getTotalLossPositions(pw.closedPositions))
	_, err = pw.GetOpenPosition(first.Reference)
	assert.True(t, err != nil)
}
