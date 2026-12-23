package parser

import (
	"strconv"
	"strings"
	"testing"
)

// TestLongFloatLiterals reads floats whose point is far behind their digits.
func TestLongFloatLiterals(t *testing.T) {
	for _, zeros := range []int{100, 790, 1000, 200000} {
		text := "9_007_199_254_740_993" + strings.Repeat("0", zeros) + ".5e-" + strconv.Itoa(zeros)
		if v, exc := parsenumber(nil, text); exc != nil || v != 9007199254740994.0 {
			t.Errorf("%d zeros: %v, %v", zeros, v, exc)
		}
		if v, exc := parsenumber(nil, text+"j"); exc != nil || v != complex(0, 9007199254740994) {
			t.Errorf("%d zeros, imaginary: %v, %v", zeros, v, exc)
		}
	}
}
