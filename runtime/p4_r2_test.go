package runtime

import (
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/internal/terminal"
)

// TestP4WP1R2HostInstanceRace proves concurrent ephemeral instance resolution on one fresh
// Engine is race-free and converges on exactly one nonempty identity.
func TestP4WP1R2HostInstanceRace(t *testing.T) {
	e := openTestEngine(t)
	const workers = 32
	start := make(chan struct{})
	ids := make([]string, workers)
	mgrIDs := make([]*terminal.Manager, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			ids[idx] = e.HostServerInstanceID("")
			if mgr, err := e.HostTerminalManager(""); err == nil {
				mgrIDs[idx] = mgr
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if ids[0] == "" {
		t.Fatal("empty instance id")
	}
	for i, id := range ids {
		if id != ids[0] {
			t.Fatalf("worker %d id %q != %q", i, id, ids[0])
		}
		if mgrIDs[i] == nil {
			t.Fatalf("worker %d manager resolution failed", i)
		}
		if mgrIDs[i] != mgrIDs[0] {
			t.Fatalf("worker %d manager pointer differs", i)
		}
	}
}
