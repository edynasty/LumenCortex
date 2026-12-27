package taskstate

import (
	"fmt"
	"testing"
)

func TestH10DecodeUndersizedWorkingTokensAsAuto(t *testing.T) {
	for _, tc := range []struct{ stored, want int }{
		{-1, 0}, {0, 0}, {1, 0}, {7999, 0}, {8000, 8000}, {272000, 272000},
	} {
		raw := fmt.Sprintf(`{"brief":"keep","workingTokens":%d,"windowStartSeq":19,"shakeBeforeSeq":24}`, tc.stored)
		s, err := Decode(7, []byte(raw))
		if err != nil || s.WorkingTokens != tc.want || s.Version != 7 || s.Brief != "keep" || s.WindowStartSeq != 19 || s.ShakeBeforeSeq != 24 {
			t.Errorf("stored W=%d: recovered %+v, %v", tc.stored, s, err)
		}
	}
}
