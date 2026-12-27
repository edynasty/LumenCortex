package taskstate

import (
	"encoding/json"
	"testing"
)

func TestWorkingTokensInboxIsPrivateAndOrdered(t *testing.T) {
	decode := func(raw string) QueuedEdit {
		t.Helper()
		edit, err := DecodeEdit([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return QueuedEdit{Edit: edit}
	}
	control := func(tokens int) QueuedEdit {
		t.Helper()
		raw, err := EncodeWorkingTokensEdit(tokens)
		if err != nil {
			t.Fatal(err)
		}
		var public Edit
		if err := json.Unmarshal(raw, &public); err != nil || public.Validate() == nil {
			t.Fatalf("public Edit accepted a private control: %s (%v)", raw, err)
		}
		q := decode(string(raw))
		if data, err := json.Marshal(q.Edit); err != nil || string(data) != "{}" {
			t.Fatalf("public Edit exposed a private control: %s (%v)", data, err)
		}
		return q
	}
	brief := decode(`{"brief":"retain this edit"}`)
	if _, pending := PendingWorkingTokens([]QueuedEdit{brief}); pending {
		t.Fatal("a pending brief is not an aperture control")
	}
	edits := []QueuedEdit{
		control(272000), brief, control(8000),
		decode(`{"workingTokens":7999}`), decode(`{"workingTokens":-1}`),
		decode(`{"workingTokens":320000,"brief":"foreign conflicting edit"}`),
	}
	s := State{WindowStartSeq: 12, ShakeBeforeSeq: 19}
	for _, want := range []int{8000, 0} {
		if tokens, pending := PendingWorkingTokens(edits); !pending || tokens != want {
			t.Fatalf("preview = (%d, %v), want (%d, true)", tokens, pending, want)
		}
		s.Apply(edits)
		if s.WorkingTokens != want || s.Brief != "retain this edit" || s.WindowStartSeq != 12 || s.ShakeBeforeSeq != 19 {
			t.Fatalf("apply lost an edit or changed a durable boundary: %+v", s)
		}
		edits = []QueuedEdit{control(0)}
	}
}
