// stackname.go — stack 身份名（compose 项目名 / 容器名前缀）派生与 compose 模板渲染。
//
// 背景：同一台机器可能并行运行多个 stack（每个目录一个节点栈）。模板里项目名与
// container_name 若硬编码为同一个值，第二个栈的 `docker compose up` 会与第一个栈
// 撞项目名/容器名（互相顶掉或冲突报错），面板按容器名过滤也会把两个栈混在一起。
// 因此生成 docker-compose.yml / .env 时按目录名派生唯一身份名：
//
//	compose 项目名        = <stack>
//	主容器名              = <stack>
//	pccs / agent 容器名   = <stack>-pccs / <stack>-agent
//	compose 网络名        = <stack>_default（compose 由项目名派生，自动隔离）
//	.env STACK_NAME       = <stack>（面板运行时据此过滤本栈容器）
//
// 旧 stack（无 STACK_NAME、compose 项目名为历史默认值）保持兼容：身份名回落
// LegacyStackName，行为与单栈时代一致。
package nodeinit

import (
	"os"
	"path/filepath"
	"strings"
)

// LegacyStackName 历史默认 stack 身份名（模板硬编码值）。旧 stack 的 .env 没有
// STACK_NAME 变量，面板/CLI 回落到它以保持兼容。
const LegacyStackName = "tee-node-loader"

// maxStackNameLen 身份名长度上限（给 -pccs / -agent 后缀与容器名前缀留余量）。
const maxStackNameLen = 48

// SanitizeStackName 从 stack 目录路径派生合法身份名：小写化，仅保留 [a-z0-9]，
// 其余字符（含大写、下划线、中文、空格等）视为分隔符折叠为单个 '-'，去掉首尾
// '-'，超长截断。无法派生（如纯中文目录名）时返回空串，调用方应报错并让用户
// 换目录——身份名同时用作 compose 项目名与容器名，必须合法。
func SanitizeStackName(dir string) string {
	base := strings.ToLower(filepath.Base(filepath.Clean(dir)))
	var b strings.Builder
	prevDash := false
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
			continue
		}
		if b.Len() > 0 && !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > maxStackNameLen {
		s = strings.Trim(s[:maxStackNameLen], "-")
	}
	// compose 项目名要求首字符为字母数字（容器名同理）
	if s == "" || !((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= '0' && s[0] <= '9')) {
		return ""
	}
	return s
}

// RenderComposeStack 把 compose 模板中的项目名与三个 container_name 改写为
// stack 身份名（逐行精确匹配模板中的历史硬编码值，保留缩进；其余内容不动）。
// stack 为空或等于历史默认值时原样返回。
func RenderComposeStack(compose []byte, stack string) []byte {
	if stack == "" || stack == LegacyStackName {
		return compose
	}
	lines := strings.Split(string(compose), "\n")
	for i, ln := range lines {
		switch strings.TrimSpace(ln) {
		case "name: " + LegacyStackName:
			lines[i] = strings.Replace(ln, "name: "+LegacyStackName, "name: "+stack, 1)
		case "container_name: " + LegacyStackName:
			lines[i] = strings.Replace(ln, "container_name: "+LegacyStackName, "container_name: "+stack, 1)
		case "container_name: " + LegacyStackName + "-pccs":
			lines[i] = strings.Replace(ln, LegacyStackName+"-pccs", stack+"-pccs", 1)
		case "container_name: " + LegacyStackName + "-agent":
			lines[i] = strings.Replace(ln, LegacyStackName+"-agent", stack+"-agent", 1)
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

// ReadComposeProjectName 读 compose 文件顶层 `name:` 字段（无缩进才算顶层）；
// 文件缺失/无该字段时返回空串。用于旧 stack 重跑向导/install 时沿用既有项目名，
// 避免 .env STACK_NAME 与已生成 compose 的身份不一致。
func ReadComposeProjectName(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(ln, "name:") { // 顶层键必须顶格；服务内字段均有缩进
			continue
		}
		v := strings.Trim(strings.TrimSpace(strings.TrimPrefix(ln, "name:")), `"'`)
		if v != "" {
			return v
		}
	}
	return ""
}
