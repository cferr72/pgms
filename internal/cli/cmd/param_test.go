package cmd

import (
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/query"
)

// A date written without '-', '/' or '.' between its numbers, or with a
// month's name and a short year, is read by DateStyle as 01/02/2026 is; one
// whose year shows is the same day under every DateStyle.
func TestCheckParamValueDates(t *testing.T) {
	for _, tc := range []struct{ value, refused string }{
		{"01 02 2026", "01 02 2026"},
		{"01,02,2026", "01,02,2026"},
		{"1 2 3", "1 2 3"},
		{"10:00 01 02 2026", "01 02 2026"},
		{"[01 02 2026,2026-04-03)", "01 02 2026"},
		{`{2026-01-02,"01 02 2026"}`, "01 02 2026"},
		{`{"01,02,2026"}`, "01,02,2026"},
		{"26 Jan 02", "26 Jan 02"},
		{"02-Jan-03", "02-Jan-03"},
		{"january 02 03", "january 02 03"},
		{"2Jan26", "2Jan26"},
		{"26 Jan 02 10:00:00+0100", "26 Jan 02"},
		{"31 1 March", "31 1 March"},
		{"Jan-02-03", "02-03"},

		{"2026-01-02", ""},
		{"2026 01 02", ""},
		{"2 Jan 2026", ""},
		{"2026-Jan-02", ""},
		{"Fri Jan 02 10:00:00 2026 CET", ""},
		{"20260102 101112", ""},
		{"2026-01-02 10:00:00.5 +01", ""},
		{"2026-01-02 10:00 Etc/GMT-3", ""},
		{`["2026-01-02 10:00","2026-01-02 11:00")`, ""},
		{"{2 Jan 2026,3 Jan 2026}", ""},
		{"(1,2,3,2026-01-02)", ""},
		{"now", ""},
	} {
		err := checkParamValue(param{n: 1, value: tc.value}, query.ParamType{Name: "date", Dates: true})
		switch {
		case tc.refused == "" && err != nil:
			t.Errorf("%q refused: %v", tc.value, err)
		case tc.refused != "" && err == nil:
			t.Errorf("%q taken, want it refused", tc.value)
		case tc.refused != "" && !strings.Contains(err.Error(), `"`+tc.refused+`" is read by the session's DateStyle`):
			t.Errorf("%q: %v, want %q named", tc.value, err, tc.refused)
		}
	}
	if err := checkParamValue(param{n: 1, value: "01 02 2026"}, query.ParamType{Name: "text"}); err != nil {
		t.Errorf("a text value refused: %v", err)
	}
}
