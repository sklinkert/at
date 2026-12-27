package assert

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestAssertions(t *testing.T) {
	noon := time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)
	errA, errB := errors.New("a failed"), errors.New("b failed")

	for name, test := range map[string]struct {
		passes bool
		check  func(reporter any)
	}{
		"true":                     {true, func(r any) { True(r, true) }},
		"not true":                 {false, func(r any) { True(r, false) }},
		"false":                    {true, func(r any) { False(r, false) }},
		"not false":                {false, func(r any) { False(r, true) }},
		"same int":                 {true, func(r any) { EqualInt(r, 1, 1) }},
		"other int":                {false, func(r any) { EqualInt(r, 1, 2) }},
		"same string":              {true, func(r any) { EqualStrings(r, "a", "a") }},
		"other string":             {false, func(r any) { EqualStrings(r, "a", "a ") }},
		"same float":               {true, func(r any) { EqualFloat64(r, 0.5, 0.5) }},
		"other float":              {false, func(r any) { EqualFloat64(r, 0.3, 0.30000000000000004) }},
		"NaN":                      {false, func(r any) { EqualFloat64(r, 1, math.NaN()) }},
		"at the tolerance":         {true, func(r any) { EqualFloat64Tol(r, 100, 150, 0.5) }},
		"negative in tolerance":    {true, func(r any) { EqualFloat64Tol(r, -100, -101, 0.5) }},
		"above the tolerance":      {false, func(r any) { EqualFloat64Tol(r, 100, 151, 0.5) }},
		"below the tolerance":      {false, func(r any) { EqualFloat64Tol(r, 100, 49, 0.5) }},
		"zero with tolerance":      {true, func(r any) { EqualFloat64Tol(r, 0, 0, 0.5) }},
		"not zero with tolerance":  {false, func(r any) { EqualFloat64Tol(r, 0, 0.1, 0.5) }},
		"NaN with tolerance":       {false, func(r any) { EqualFloat64Tol(r, 1, math.NaN(), 0.5) }},
		"same time in other zone":  {true, func(r any) { EqualTime(r, noon, noon.In(time.FixedZone("", 3600))) }},
		"other time":               {false, func(r any) { EqualTime(r, noon, noon.Add(1)) }},
		"no error":                 {true, func(r any) { NoError(r, nil) }},
		"unexpected error":         {false, func(r any) { NoError(r, errA) }},
		"same error":               {true, func(r any) { EqualErrors(r, errA, errors.New("a failed")) }},
		"other error":              {false, func(r any) { EqualErrors(r, errA, errB) }},
		"missing error":            {false, func(r any) { EqualErrors(r, errA, nil) }},
		"nil is no expected error": {false, func(r any) { EqualErrors(r, nil, nil) }},
		"error message":            {true, func(r any) { ErrorIncludesMessage(r, "failed", errA) }},
		"other error message":      {false, func(r any) { ErrorIncludesMessage(r, "b", errA) }},
		"empty message":            {false, func(r any) { ErrorIncludesMessage(r, "", errA) }},
		"no error with message":    {false, func(r any) { ErrorIncludesMessage(r, "a", nil) }},
	} {
		t.Run(name, func(t *testing.T) {
			passes := true
			test.check(func(string, ...any) { passes = false })
			if passes != test.passes {
				t.Errorf("passes: got %t, want %t", passes, test.passes)
			}
		})
	}
}

func TestFail_ReportsPositionAndValues(t *testing.T) {
	var message string
	EqualInt(func(format string, args ...any) { message = fmt.Sprintf(format, args...) }, 1, 2)
	if !strings.HasPrefix(message, "assert_test.go:") || !strings.HasSuffix(message, "\n\twant: 1\n\t got: 2") {
		t.Errorf("got %q", message)
	}
}

type fakeT struct {
	testing.TB
	failed bool
}

func (f *fakeT) Errorf(string, ...any) { f.failed = true }

func TestFail_AcceptsT(t *testing.T) {
	fake := &fakeT{}
	True(fake, false)
	if !fake.failed {
		t.Error("the failure was not reported")
	}
}

func TestFail_RejectsOtherReporters(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a wrong reporter must not hide the failure")
		}
	}()
	True("t", false)
}
