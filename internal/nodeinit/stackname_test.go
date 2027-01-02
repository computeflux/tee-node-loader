package nodeinit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeStackName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"/home/wetee/Soft/computeflux/node4", "node4"},
		{"~/My Stack_01", "my-stack-01"},
		{"/opt/tee-node-loader/data/", "data"}, // 取最后一级目录名（同 compose 默认项目名语义）；尾部斜杠不影响
		{"---abc---", "abc"},                   // 首尾分隔符去掉
		{"a..b//c", "c"},
		{strings.Repeat("x", 60), strings.Repeat("x", maxStackNameLen)}, // 超长截断
		{"9lives", "9lives"},                                            // 数字开头合法（compose 项目名规则）
		{"", ""},
		{"/节点四", ""}, // 纯非 ASCII → 无法派生
		{"---", ""},  // 只剩分隔符 → 无法派生
	}
	for _, c := range cases {
		if got := SanitizeStackName(c.in); got != c.want {
			t.Errorf("SanitizeStackName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

const composeFixture = `name: tee-node-loader

services:
  tee-node:
    image: wetee/tee-provider:x
    container_name: tee-node-loader
    restart: unless-stopped

  pccs:
    image: wetee/pccs:y
    container_name: tee-node-loader-pccs

  agent:
    image: wetee/proxy-agent:z
    container_name: tee-node-loader-agent
    ports:
      - "127.0.0.1:${AGENT_STATS_PORT:-9601}:9601"
`

func TestRenderComposeStack(t *testing.T) {
	out := string(RenderComposeStack([]byte(composeFixture), "node4"))
	for _, want := range []string{
		"name: node4\n",
		"container_name: node4\n",
		"container_name: node4-pccs\n",
		"container_name: node4-agent\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered compose missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "tee-node-loader") {
		t.Errorf("rendered compose still contains legacy name:\n%s", out)
	}
	// 非身份行不动（注释/端口/镜像）
	if !strings.Contains(out, `"127.0.0.1:${AGENT_STATS_PORT:-9601}:9601"`) {
		t.Error("unrelated line was modified")
	}

	// 历史默认值 / 空 stack → 原样返回
	if string(RenderComposeStack([]byte(composeFixture), LegacyStackName)) != composeFixture {
		t.Error("legacy stack name must not rewrite compose")
	}
	if string(RenderComposeStack([]byte(composeFixture), "")) != composeFixture {
		t.Error("empty stack name must not rewrite compose")
	}
}

func TestReadComposeProjectName(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(p, []byte(composeFixture), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadComposeProjectName(p); got != LegacyStackName {
		t.Errorf("got %q, want %q", got, LegacyStackName)
	}

	// 缩进的 name:（服务内字段）不算顶层项目名
	p2 := filepath.Join(dir, "nested.yml")
	if err := os.WriteFile(p2, []byte("services:\n  x:\n    name: inner\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadComposeProjectName(p2); got != "" {
		t.Errorf("indented name must be ignored, got %q", got)
	}

	// 文件缺失 → 空串
	if got := ReadComposeProjectName(filepath.Join(dir, "missing.yml")); got != "" {
		t.Errorf("missing file must yield empty, got %q", got)
	}
}
