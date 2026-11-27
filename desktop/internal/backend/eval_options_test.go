package backend

import (
	"context"
	"errors"
	lc "github.com/edynasty/LumenCortex/runtime"
	"runtime"
	"testing"
)

func TestDesktopEvalRequiresExplicitHostOptIn(t *testing.T) {
	t.Setenv("LCX_EVAL_ENABLED", "")
	t.Setenv("LCX_EVAL_PYTHON", "python3")
	r, id := openNotebookRuntime(t)
	e, err := r.currentEngine()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.CreateEvalSession(context.Background(), id, "python"); !errors.Is(err, lc.ErrEvalDisabled) {
		t.Fatalf("default executed: %v", err)
	}
	if EvalConfiguration().Enabled {
		t.Fatal("configuration claims enabled")
	}
	t.Setenv("LCX_EVAL_ENABLED", "invalid")
	if _, err = EvalOptions(); err == nil {
		t.Fatal("invalid opt-in accepted")
	}
	t.Setenv("LCX_EVAL_ENABLED", "1")
	opts, err := EvalOptions()
	if runtime.GOOS == "linux" {
		if err == nil {
			t.Fatal("Linux accepted missing broker")
		}
		return
	}
	if err != nil || opts == nil {
		t.Fatalf("explicit opt-in %v", err)
	}
}
