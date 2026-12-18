package platform

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPortableStatusReaderAllowsReplacement(t *testing.T) {
	dir := t.TempDir()
	path, stage := filepath.Join(dir, "status.json"), filepath.Join(dir, "stage")
	for file, content := range map[string]string{path: "previous", stage: "current"} {
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	reader, err := openStateReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	system := Default()
	if err := system.CommitFile(stage, path); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(reader); err != nil || string(data) != "previous" {
		t.Fatalf("existing reader: %q %v", data, err)
	}
	if data, err := system.ReadStateFile(path); err != nil || string(data) != "current" {
		t.Fatalf("new reader: %q %v", data, err)
	}
}
