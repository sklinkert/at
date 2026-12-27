package env

import (
	"slices"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
)

func TestReader_Values(t *testing.T) {
	t.Setenv("TEXT", "a b")
	t.Setenv("EMPTY", "")
	t.Setenv("NUMBER", "42")
	t.Setenv("FILES", "a.csv,b.csv")

	var r Reader
	if got := r.String("TEXT", "x") + r.String("EMPTY", "x") + r.String("MISSING", "x"); got != "a bx" {
		t.Errorf("String: got %q", got)
	}
	if got := r.RequiredString("TEXT"); got != "a b" {
		t.Errorf("RequiredString: got %q", got)
	}
	if got := []int{r.Int("NUMBER", 1), r.Int("EMPTY", 2), r.Int("MISSING", 3)}; !slices.Equal(got, []int{42, 2, 3}) {
		t.Errorf("Int: got %v", got)
	}
	if got := r.RequiredList("FILES"); !slices.Equal(got, []string{"a.csv", "b.csv"}) {
		t.Errorf("RequiredList: got %v", got)
	}
	if got := len(r.List("EMPTY")) + len(r.List("MISSING")); got != 0 {
		t.Errorf("List: got %d values, want none", got)
	}
	if err := r.Err(); err != nil {
		t.Errorf("Err: %v", err)
	}
}

func TestReader_Bool(t *testing.T) {
	for value, want := range map[string]bool{"true": true, "1": true, "false": false, "0": false, "": false} {
		t.Setenv("DEBUG", value)
		var r Reader
		if got := r.Bool("DEBUG"); got != want || r.Err() != nil {
			t.Errorf("DEBUG=%s: got %t, %v", value, got, r.Err())
		}
	}
}

func TestReader_Amount(t *testing.T) {
	fallback := decimal.NewFromInt(7)
	for value, want := range map[string]string{"0.00015": "0.00015", "0": "0", "": "7"} {
		t.Setenv("FEE", value)
		var r Reader
		if got := r.Amount("FEE", fallback); got.String() != want || r.Err() != nil {
			t.Errorf("FEE=%s: got %s, %v", value, got, r.Err())
		}
	}
	for _, value := range []string{"-0.1", "0,1", "1%"} {
		t.Setenv("FEE", value)
		var r Reader
		if got := r.Amount("FEE", fallback); !got.Equal(fallback) || r.Err() == nil {
			t.Errorf("FEE=%s: got %s, %v", value, got, r.Err())
		}
	}
}

func TestReader_ReportsAllProblems(t *testing.T) {
	t.Setenv("PORT", "abc")
	t.Setenv("DEBUG", "maybe")

	var r Reader
	if got := r.Int("PORT", 7); got != 7 {
		t.Errorf("Int: got %d, want the fallback", got)
	}
	r.Bool("DEBUG")
	r.RequiredString("NAME")
	r.RequiredList("FILES")
	for _, want := range []string{`PORT is invalid: "abc"`, `DEBUG is invalid: "maybe"`, "NAME is not set", "FILES is not set"} {
		if !strings.Contains(r.Err().Error(), want) {
			t.Errorf("%q is missing in %q", want, r.Err())
		}
	}
}
