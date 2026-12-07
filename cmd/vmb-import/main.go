package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
)

type selectionManifest struct {
	SelectedTop3 []manifestTask `json:"selected_top3"`
	Backups      []manifestTask `json:"backups"`
}

type manifestTask struct {
	InstanceID       string `json:"instance_id"`
	Repo             string `json:"repo"`
	TargetNumber     int    `json:"target_number"`
	EarlierHistFiles []struct {
		Number     int    `json:"number"`
		InstanceID string `json:"instance_id"`
		RFilename  string `json:"rfilename"`
	} `json:"earlier_hist_files"`
}

func main() {
	manifestPath := flag.String("manifest", "", "Path to frozen_task_selection.json")
	datasetDir := flag.String("dataset-dir", "", "Path to dataset directory containing history/...")
	instanceID := flag.String("instance-id", "", "Target VibeMemBench instance_id")
	workspaceDir := flag.String("workspace", "", "Optional target workspace dir to initialize workspace_binding")
	stateDir := flag.String("state-dir", "", "Target isolated LC state directory (creates lumencortex.db)")
	flag.Parse()

	if *manifestPath == "" || *datasetDir == "" || *instanceID == "" || (*stateDir == "" && *workspaceDir == "") {
		fmt.Fprintln(os.Stderr, "usage: vmb-import --manifest <json> --dataset-dir <dir> --instance-id <id> (--workspace <dir> | --state-dir <dir>)")
		os.Exit(2)
	}
	raw, err := os.ReadFile(*manifestPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read manifest: %v\n", err)
		os.Exit(1)
	}
	var man selectionManifest
	if err := json.Unmarshal(raw, &man); err != nil {
		fmt.Fprintf(os.Stderr, "parse manifest: %v\n", err)
		os.Exit(1)
	}
	var task *manifestTask
	for i := range man.SelectedTop3 {
		if man.SelectedTop3[i].InstanceID == *instanceID {
			task = &man.SelectedTop3[i]
			break
		}
	}
	if task == nil {
		for i := range man.Backups {
			if man.Backups[i].InstanceID == *instanceID {
				task = &man.Backups[i]
				break
			}
		}
	}
	if task == nil {
		fmt.Fprintf(os.Stderr, "instance %q not found in manifest\n", *instanceID)
		os.Exit(1)
	}

	files := make([]eca.VibeMemBenchHistoryFile, 0, len(task.EarlierHistFiles))
	for _, hf := range task.EarlierHistFiles {
		files = append(files, eca.VibeMemBenchHistoryFile{
			InstanceID: hf.InstanceID,
			Number:     hf.Number,
			Path:       filepath.Join(*datasetDir, hf.RFilename),
		})
	}
	report, err := eca.ImportVibeMemBenchHistory(
		context.Background(),
		*workspaceDir,
		*stateDir,
		task.Repo,
		task.InstanceID,
		task.TargetNumber,
		files,
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "import failed: %v\n", err)
		os.Exit(1)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(report)
}
