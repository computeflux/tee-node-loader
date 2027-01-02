package nodeinit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureRuntimeDefaults(t *testing.T) {
	dir := t.TempDir()

	// 首次：补齐 config.toml + data/priv_validator_state.json（含 data/ 目录创建）
	created, err := EnsureRuntimeDefaults(dir)
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if len(created) != 2 {
		t.Fatalf("expect 2 created, got %v", created)
	}
	for _, p := range []string{
		filepath.Join(dir, "config", "config.toml"),
		filepath.Join(dir, "data", "priv_validator_state.json"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing %s: %v", p, err)
		}
	}

	// 幂等 + 不覆盖已有文件（import/优先语义）
	custom := []byte("# custom config\n")
	if err := os.WriteFile(filepath.Join(dir, "config", "config.toml"), custom, 0o644); err != nil {
		t.Fatal(err)
	}
	created, err = EnsureRuntimeDefaults(dir)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if len(created) != 0 {
		t.Fatalf("expect no-op on existing files, got %v", created)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "config", "config.toml"))
	if string(data) != string(custom) {
		t.Fatal("existing file was overwritten")
	}
}
