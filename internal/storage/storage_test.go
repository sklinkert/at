package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/internal/trader"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

var noon = time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)

// forEachDatabase runs the test on SQLite, and on PostgreSQL if TEST_POSTGRES_DSN is set.
func forEachDatabase(t *testing.T, test func(t *testing.T, db *gorm.DB)) {
	t.Run("sqlite", func(t *testing.T) {
		test(t, openDB(t, sqlite.Open(filepath.Join(t.TempDir(), "test.db"))))
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN is not set")
		}
		schema := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		admin := connect(t, postgres.Open(dsn))
		assert.NoError(t.Fatalf, admin.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(func() { assert.NoError(t.Errorf, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })

		test(t, openDB(t, postgres.Open(dsn+" search_path="+schema)))
	})
}

func openDB(t *testing.T, dialector gorm.Dialector) *gorm.DB {
	db := connect(t, dialector)
	assert.NoError(t.Fatalf, Migrate(db))
	return db
}

func connect(t *testing.T, dialector gorm.Dialector) *gorm.DB {
	db, err := gorm.Open(dialector, &gorm.Config{})
	assert.NoError(t.Fatalf, err)
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func newCandle(instrument string, start time.Time, duration time.Duration, price int64) ohlc.OHLC {
	candle := ohlc.New(instrument, start, duration, false)
	candle.NewPrice(decimal.NewFromInt(price), start)
	candle.ForceClose()
	return *candle
}

func TestCandleRepository_FindLatest(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, db *gorm.DB) {
		var ctx = context.Background()
		var candles = NewCandleRepository(db)

		for _, hour := range []int{3, 1, 4, 2} {
			start := noon.Add(time.Duration(hour) * time.Hour)
			assert.NoError(t.Fatalf, candles.Create(ctx, newCandle("BTC", start, time.Hour, int64(hour))))
		}
		assert.NoError(t.Fatalf, candles.Create(ctx, newCandle("ETH", noon.Add(9*time.Hour), time.Hour, 9)))
		assert.NoError(t.Fatalf, candles.Create(ctx, newCandle("BTC", noon.Add(9*time.Hour), time.Minute, 9)))

		latest, err := candles.FindLatest(ctx, "BTC", time.Hour, 3)
		assert.NoError(t.Fatalf, err)
		assert.EqualInt(t.Fatalf, 3, len(latest))
		for i, want := range []string{"2", "3", "4"} {
			assert.EqualStrings(t, want, latest[i].Close.String())
		}
	})
}

func TestCandleRepository_StoresUTC(t *testing.T) {
	defer func(local *time.Location) { time.Local = local }(time.Local)
	time.Local = time.FixedZone("UTC+5", 5*60*60)

	forEachDatabase(t, func(t *testing.T, db *gorm.DB) {
		var ctx = context.Background()
		var candles = NewCandleRepository(db)
		var start = noon.In(time.FixedZone("UTC+2", 2*60*60))

		assert.NoError(t.Fatalf, candles.Create(ctx, newCandle("BTC", start, time.Hour, 1)))

		latest, err := candles.FindLatest(ctx, "BTC", time.Hour, 1)
		assert.NoError(t.Fatalf, err)
		assert.EqualInt(t.Fatalf, 1, len(latest))
		assert.EqualStrings(t, noon.String(), latest[0].Start.String())
		assert.EqualStrings(t, noon.String(), latest[0].End.String())
		assert.EqualStrings(t, noon.String(), latest[0].HighTime.UTC().String())
	})
}

func TestCandleRepository_Before(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, db *gorm.DB) {
		ctx, candles := context.Background(), NewCandleRepository(db)
		for hour := range 4 {
			assert.NoError(t.Fatalf, candles.Create(ctx, newCandle("BTC", noon.Add(time.Duration(hour)*time.Hour), time.Hour, int64(hour))))
		}

		latest, err := candles.Before(noon.Add(2*time.Hour).In(time.FixedZone("UTC+5", 5*60*60))).FindLatest(ctx, "BTC", time.Hour, 2)
		assert.NoError(t.Fatalf, err)
		assert.EqualInt(t.Fatalf, 2, len(latest))
		assert.EqualStrings(t, "1 2", latest[0].Close.String()+" "+latest[1].Close.String())
	})
}

func TestTickRepository_FindKeepsTheOrder(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, db *gorm.DB) {
		ctx, ticks := context.Background(), NewTickRepository(db)
		ticks.pageSize = 2
		at := func(instrument string, offset time.Duration, price float64) tick.Tick {
			bid := decimal.NewFromFloat(price)
			datetime := noon.Add(offset).In(time.FixedZone("UTC+2", 2*60*60))
			return tick.New(instrument, datetime, bid, bid.Add(decimal.New(2, -5)))
		}
		assert.NoError(t.Fatalf, ticks.Create(ctx, []tick.Tick{
			at("EURUSD", -time.Microsecond, 1), // before the period
			at("EURUSD", 0, 1.21345), at("EURUSD", 0, 1.21343), at("GBPUSD", 0, 1.3), at("EURUSD", 0, 1.21344),
		}))
		assert.NoError(t.Fatalf, ticks.Create(ctx, []tick.Tick{
			at("EURUSD", 1500*time.Microsecond, 1.21346), at("EURUSD", time.Hour, 1.21347),
			at("EURUSD", time.Hour+time.Microsecond, 1), // after the period
		}))

		var got []string
		for found, err := range ticks.Find(ctx, "EURUSD", noon, noon.Add(time.Hour)) {
			assert.NoError(t.Fatalf, err)
			got = append(got, found.Datetime.Format("15:04:05.999999 ")+found.Bid.String()+" "+found.Price().String())
		}
		assert.EqualStrings(t, "12:00:00 1.21345 1.21346, 12:00:00 1.21343 1.21344, 12:00:00 1.21344 1.21345, "+
			"12:00:00.0015 1.21346 1.21347, 13:00:00 1.21347 1.21348", strings.Join(got, ", "))

		for range ticks.Find(ctx, "EURUSD", noon, noon.Add(time.Hour)) {
			break
		}
	})
}

func TestTickRepository_FindReportsErrors(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, db *gorm.DB) {
		assert.NoError(t.Fatalf, db.Migrator().DropTable(&tick.Tick{}))
		var errs int
		for _, err := range NewTickRepository(db).Find(context.Background(), "EURUSD", noon, noon) {
			assert.True(t, err != nil)
			errs++
		}
		assert.EqualInt(t, 1, errs)
	})
}

func TestPerformanceRepository_CreateStoresPositions(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, db *gorm.DB) {
		var records = NewPerformanceRepository(db)

		for _, id := range []string{"first", "second"} {
			record := &trader.PerformanceRecord{
				BacktestingID:   id,
				ClosedPositions: []broker.Position{{Reference: id + "-a"}, {Reference: id + "-b"}},
			}
			assert.NoError(t.Fatalf, records.Create(context.Background(), record))
			assert.True(t, record.ID > 0)
			assert.True(t, !record.CreatedAt.IsZero())

			var stored int64
			assert.NoError(t.Fatalf, db.Model(&broker.Position{}).Where("performance_record_id = ?", record.ID).Count(&stored).Error)
			assert.EqualInt(t, 2, int(stored))
		}
	})
}

func TestMigrate_KeepsDataOnRestart(t *testing.T) {
	forEachDatabase(t, func(t *testing.T, db *gorm.DB) {
		var ctx = context.Background()
		var candles = NewCandleRepository(db)
		candle := newCandle("BTC", noon, time.Hour, 0)
		candle.High = decimal.RequireFromString("1234567.123456")
		assert.NoError(t.Fatalf, candles.Create(ctx, candle))

		assert.NoError(t.Fatalf, Migrate(db))

		latest, err := candles.FindLatest(ctx, "BTC", time.Hour, 1)
		assert.NoError(t.Fatalf, err)
		assert.EqualInt(t.Fatalf, 1, len(latest))
		assert.EqualStrings(t, "1234567.123456", latest[0].High.String())
		assert.EqualStrings(t, time.Hour.String(), latest[0].Duration.String())
	})
}
