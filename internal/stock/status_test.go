package stock

import "testing"

func TestStatus(t *testing.T) {
	cases := []struct {
		name          string
		qty, low, crt int64
		want          string
	}{
		{"out of stock with no levels is critical (historical default)", 0, 0, 0, StatusCritical},
		{"in stock with no levels is ok", 5, 0, 0, StatusOK},
		{"at the critical level", 3, 10, 3, StatusCritical},
		{"below the critical level", 1, 10, 3, StatusCritical},
		{"between critical and low", 8, 10, 3, StatusLow},
		{"at the low level", 10, 10, 3, StatusLow},
		{"above the low level", 11, 10, 3, StatusOK},
		{"critical level without a low level", 4, 0, 3, StatusOK},
		{"low level without a critical level", 6, 10, 0, StatusLow},
	}
	for _, tc := range cases {
		if got := Status(tc.qty, tc.low, tc.crt); got != tc.want {
			t.Errorf("%s: Status(%d,%d,%d) = %q, want %q", tc.name, tc.qty, tc.low, tc.crt, got, tc.want)
		}
	}
}
