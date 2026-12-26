package main

import "time"

// backtestPeriod returns the first and the last second of the given months.
func backtestPeriod(yearFrom, monthFrom, yearTo, monthTo int) (from, to time.Time) {
	from = time.Date(yearFrom, time.Month(monthFrom), 1, 0, 0, 0, 0, time.UTC)
	to = time.Date(yearTo, time.Month(monthTo)+1, 1, 0, 0, -1, 0, time.UTC)
	return from, to
}
