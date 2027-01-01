package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetEnvKeys(t *testing.T) {
	t.Run("replaces in place, keeps comments and order", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, ".env")
		os.WriteFile(p, []byte("# 注释行\nCHAIN_ENV=main\nP2P_PORT=30150\nTEE_NODE_TAG=x\n"), 0o644)

		err := setEnvKeys(p, [][2]string{{"P2P_PORT", "40150"}, {"UI_PORT", "32000"}})
		if err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(p)
		want := "# 注释行\nCHAIN_ENV=main\nP2P_PORT=40150\nTEE_NODE_TAG=x\nUI_PORT=32000\n"
		if string(got) != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
	})

	t.Run("creates missing file and keeps CRLF-free trailing newline", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, ".env")
		err := setEnvKeys(p, [][2]string{{"RPC_PORT", "40151"}})
		if err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(p)
		if string(got) != "RPC_PORT=40151\n" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("commented-out key gets appended as active line", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, ".env")
		os.WriteFile(p, []byte("#PCCS_PORT=8081\nCHAIN_ENV=test\n"), 0o644)
		if err := setEnvKeys(p, [][2]string{{"PCCS_PORT", "9081"}}); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(p)
		if !strings.Contains(string(got), "#PCCS_PORT=8081\n") || !strings.HasSuffix(string(got), "PCCS_PORT=9081\n") {
			t.Fatalf("got %q", got)
		}
	})
}

func TestReadPortSettingsDefaults(t *testing.T) {
	old := composeDir
	composeDir = t.TempDir() // 无 .env → 全部回落模板默认
	t.Cleanup(func() { composeDir = old })

	s := readPortSettings()
	if s.P2P != 30150 || s.RPC != 30151 || s.GQL != 30152 || s.LocalTunnel != 19000 || s.Pccs != 8081 || s.UI != 31000 {
		t.Fatalf("defaults wrong: %+v", s)
	}

	// 非法值（非数字）也回落默认
	os.WriteFile(filepath.Join(composeDir, ".env"), []byte("P2P_PORT=abc\nRPC_PORT=\n"), 0o644)
	s = readPortSettings()
	if s.P2P != 30150 || s.RPC != 30151 {
		t.Fatalf("invalid values must fall back to defaults: %+v", s)
	}
}
