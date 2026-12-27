package backtest

import (
	"os"
	"testing"
	"time"

	"github.com/sklinkert/at/internal/paperwallet"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
)

func TestWriteCSV_KeepsRunningIfTheFileCannotBeWritten(t *testing.T) {
	b, _ := newBacktest(t)
	assert.NoError(t.Fatalf, os.MkdirAll("results/backtesting_result.csv", 0o755)) // a directory instead of the file
	b.writeCSV()

	assert.NoError(t.Fatalf, os.RemoveAll("results"))
	assert.NoError(t.Fatalf, os.WriteFile("results", nil, 0o600)) // a file instead of the directory
	b.writeCSV()
}

func TestListenToPriceFeed_WithoutPrices(t *testing.T) {
	unexpected := func(tick.Tick) { t.Error("unexpected price") }
	t.Chdir(t.TempDir())
	empty := New("TEST", time.Time{}, time.Now(), paperwallet.New(), WithQuotesSource(QuotesSourceSqlite), WithPriceDBFile("empty.db", time.Minute))
	empty.ListenToPriceFeed(unexpected)

	defer func() { assert.True(t, recover() != nil) }()
	New("TEST", time.Time{}, time.Now(), paperwallet.New()).ListenToPriceFeed(unexpected)
}
