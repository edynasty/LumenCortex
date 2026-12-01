package corpus

import (
	"os"
	"path/filepath"
	"testing"
)

// The agent writes its own agent/result.json between the database and the trial's result.json; the
// trial's task and verifier reward must still be found (EXP-003 R1).
func TestTrialResultSkipsTheAgentsOwnResult(t *testing.T) {
	root := t.TempDir()
	trial := filepath.Join(root, "job", "task__abc")
	db := filepath.Join(trial, "agent", "state", "lumencortex", "workspaces", "w", "lumencortex.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(trial, "agent", "result.json"), `{"status":"completed","final":"done"}`)
	write(filepath.Join(trial, "result.json"), `{"task_name":"fix-git","verifier_result":{"rewards":{"reward":0}}}`)
	task, reward := trialResult(db, root)
	if task != "fix-git" || reward == nil || *reward != 0 {
		t.Fatalf("task %q reward %v", task, reward)
	}
	write(filepath.Join(trial, "result.json"), `{"task_name":"fix-git","verifier_result":null}`)
	if task, reward = trialResult(db, root); task != "fix-git" || reward != nil {
		t.Fatalf("no verifier: task %q reward %v", task, reward)
	}
}
