package main

import (
	"testing"
	"time"

	"github.com/sklinkert/at/pkg/assert"
)

func TestBacktestPeriod_EndsWithTheMonth(t *testing.T) {
	for _, tc := range []struct {
		year, month int
		want        string
	}{
		{2024, 1, "2024-01-31 23:59:59"},
		{2024, 2, "2024-02-29 23:59:59"},
		{2023, 2, "2023-02-28 23:59:59"},
		{2024, 4, "2024-04-30 23:59:59"},
		{2024, 12, "2024-12-31 23:59:59"},
	} {
		from, to := backtestPeriod(2023, 2, tc.year, tc.month)
		assert.EqualStrings(t, "2023-02-01 00:00:00", from.Format(time.DateTime))
		assert.EqualStrings(t, tc.want, to.Format(time.DateTime))
	}
}
