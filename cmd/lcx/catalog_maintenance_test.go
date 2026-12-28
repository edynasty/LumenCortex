package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestD5CatalogMaintenanceReadOnly(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("HOME", root)
	for _, command := range []string{"inspect", "repair"} {
		if e := runCatalogMaintenance(context.Background(), []string{command}); e != nil {
			t.Fatal(command, e)
		}
	}
	for _, args := range [][]string{{"repair", "--confirm"}, {"inspect", "arbitrary-path"}, {"repair", "--confirm", "another"}} {
		if e := runCatalogMaintenance(context.Background(), args); e == nil {
			t.Fatal("unexpectedly eligible", args)
		}
	}
	files, e := os.ReadDir(root)
	if e != nil || len(files) != 0 {
		t.Fatal("inspection/denial wrote state", files, e)
	}
}
