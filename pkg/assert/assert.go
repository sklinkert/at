// Package assert compares values in tests.
//
// Pass t to continue after a failure, or t.Fatalf to stop the test.
package assert

import (
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func True(reporter any, got bool) {
	if !got {
		fail(reporter, true, got)
	}
}

func False(reporter any, got bool) {
	if got {
		fail(reporter, false, got)
	}
}

func EqualInt(reporter any, want, got int) {
	if want != got {
		fail(reporter, want, got)
	}
}

func EqualStrings(reporter any, want, got string) {
	if want != got {
		fail(reporter, fmt.Sprintf("%q", want), fmt.Sprintf("%q", got))
	}
}

func EqualFloat64(reporter any, want, got float64) {
	if want != got {
		fail(reporter, want, got)
	}
}

// EqualFloat64Tol accepts a difference relative to want, e.g. 0.01 for 1%.
func EqualFloat64Tol(reporter any, want, got, tolerance float64) {
	if want != got && !(math.Abs(want-got) <= math.Abs(want)*tolerance) {
		fail(reporter, want, got)
	}
}

// EqualTime accepts the same moment in different time zones.
func EqualTime(reporter any, want, got time.Time) {
	if !want.Equal(got) {
		fail(reporter, want, got)
	}
}

func NoError(reporter any, got error) {
	if got != nil {
		fail(reporter, "no error", got)
	}
}

// EqualErrors compares the messages. Use NoError if none is expected.
func EqualErrors(reporter any, want, got error) {
	if want == nil || got == nil || want.Error() != got.Error() {
		fail(reporter, want, got)
	}
}

func ErrorIncludesMessage(reporter any, want string, got error) {
	if want == "" || got == nil || !strings.Contains(got.Error(), want) {
		fail(reporter, fmt.Sprintf("an error with %q", want), got)
	}
}

func fail(reporter, want, got any) {
	report, ok := reporter.(func(string, ...any))
	if t, isTest := reporter.(testing.TB); isTest {
		report, ok = t.Errorf, true
	}
	if !ok {
		panic(fmt.Sprintf("assert: pass t or t.Fatalf, not %T", reporter))
	}
	_, file, line, _ := runtime.Caller(2)
	report("%s:%d\n\twant: %v\n\t got: %v", filepath.Base(file), line, want, got)
}
