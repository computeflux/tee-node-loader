// settings.go — GET /api/settings 读取端口设置 / POST /api/settings 保存并应用（设置页）。
//
// 端口即 .env 的宿主映射（容器内固定 30150-30152/19000/8081，compose 模板以
// ${XXX_PORT:-默认} 引用）。保存流程：
//  1. 校验（范围 / 唯一 / 占用探测——本栈正释放的旧映射视为可用，支持端口互换）；
//  2. 回写 stack .env（只替换/追加这几个键，其余内容与注释原样保留）；
//  3. docker compose up -d 重建映射变化的容器（数据卷不动，节点短暂中断）；
//  4. 成功后面板 GQL/RPC/PCCS 目标地址就地切换（与初始化向导同法）。
//
// UI_PORT 特殊：面板进程已监听旧端口，写 .env 仅对下次启动生效，不参与 compose。

package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/computeflux/tee-node-loader/internal/nodeinit"
)

// portSettings 设置页的六个宿主端口（GET 响应与 POST 请求体同构）
type portSettings struct {
	P2P         int `json:"p2p"`
	RPC         int `json:"rpc"`
	GQL         int `json:"gql"`
	LocalTunnel int `json:"local_tunnel"`
	Pccs        int `json:"pccs"`
	UI          int `json:"ui"` // 面板端口：下次启动生效（当前进程已监听）
}

type settingsResult struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Detail string `json:"detail,omitempty"` // 保存结果说明（compose 输出摘要）
	// Ports 指针：omitempty 对结构体不生效，用指针避免错误响应里带零值 ports
	Ports         *portSettings `json:"ports,omitempty"`
	EnvPath       string        `json:"env_path,omitempty"`
	CurrentListen string        `json:"current_listen,omitempty"` // 面板当前实际监听地址（如 :31000）
}

// portField 端口项：.env 键 / JSON 字段名 / 模板默认值（与 docker-compose.yml 的 ${XXX_PORT:-def} 一致）
type portField struct {
	name     string
	jsonName string
	def      int
	get      func(portSettings) int
	set      func(*portSettings, int)
}

var portFields = []portField{
	{"P2P_PORT", "p2p", 30150, func(s portSettings) int { return s.P2P }, func(s *portSettings, v int) { s.P2P = v }},
	{"RPC_PORT", "rpc", 30151, func(s portSettings) int { return s.RPC }, func(s *portSettings, v int) { s.RPC = v }},
	{"GQL_PORT", "gql", 30152, func(s portSettings) int { return s.GQL }, func(s *portSettings, v int) { s.GQL = v }},
	{"LOCAL_TUNNEL_PORT", "local_tunnel", 19000, func(s portSettings) int { return s.LocalTunnel }, func(s *portSettings, v int) { s.LocalTunnel = v }},
	{"PCCS_PORT", "pccs", 8081, func(s portSettings) int { return s.Pccs }, func(s *portSettings, v int) { s.Pccs = v }},
	{"UI_PORT", "ui", 31000, func(s portSettings) int { return s.UI }, func(s *portSettings, v int) { s.UI = v }},
}

func handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		getSettings(w)
	case http.MethodPost:
		saveSettings(w, r)
	default:
		http.Error(w, "GET/POST only", http.StatusMethodNotAllowed)
	}
}

// readPortSettings 读 .env 当前值（缺失/非法回落模板默认）
func readPortSettings() portSettings {
	var s portSettings
	envPath := filepath.Join(composeDir, ".env")
	for i := range portFields {
		f := &portFields[i]
		v, err := strconv.Atoi(strings.TrimSpace(readEnvValue(envPath, f.name, "")))
		if err != nil || v <= 0 {
			v = f.def
		}
		f.set(&s, v)
	}
	return s
}

func getSettings(w http.ResponseWriter) {
	ports := readPortSettings()
	writeJSON(w, settingsResult{OK: true, Ports: &ports,
		EnvPath: filepath.Join(composeDir, ".env"), CurrentListen: listenAddr})
}

func saveSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Ports portSettings `json:"ports"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, settingsResult{Error: "请求体无效: " + err.Error()})
		return
	}
	newP := req.Ports
	oldP := readPortSettings()

	// 1. 范围 + 唯一
	seen := map[int]string{}
	for _, f := range portFields {
		v := f.get(newP)
		if v < 1 || v > 65535 {
			writeJSON(w, settingsResult{Error: fmt.Sprintf("端口 %s=%d 超出范围（1-65535）", f.jsonName, v)})
			return
		}
		if prev, dup := seen[v]; dup {
			writeJSON(w, settingsResult{Error: fmt.Sprintf("端口冲突：%s 与 %s 都用了 %d", f.jsonName, prev, v)})
			return
		}
		seen[v] = f.jsonName
	}

	// 2. 占用探测：只查「变化了」的端口。新值若等于本栈任一旧 compose 映射，说明是自己
	//    正在重映射的端口（支持 rpc↔gql 这类互换），重建后即释放，免探测；
	//    面板自身监听端口对 UI_PORT 豁免。UI 旧值不计入 oldVals：面板端口是进程监听而非
	//    容器映射，栈端口若撞上当前监听端口必须拒绝（否则下次启动面板无法绑定）。
	oldVals := map[int]bool{}
	for _, f := range portFields {
		if f.name != "UI_PORT" && f.get(oldP) != 0 {
			oldVals[f.get(oldP)] = true
		}
	}
	listenPort := currentListenPort()
	for _, f := range portFields {
		nv, ov := f.get(newP), f.get(oldP)
		if nv == ov {
			continue // 未变化，仍被自己占用着（栈容器 / 面板进程）
		}
		if f.name == "UI_PORT" {
			if nv != listenPort && !portFree(nv) {
				writeJSON(w, settingsResult{Error: fmt.Sprintf("端口 %s=%d 已被其他程序占用", f.jsonName, nv)})
				return
			}
			continue
		}
		if oldVals[nv] {
			continue // 本栈自己的旧映射，随重建重映射
		}
		if !portFree(nv) {
			writeJSON(w, settingsResult{Error: fmt.Sprintf("端口 %s=%d 已被其他程序占用", f.jsonName, nv)})
			return
		}
	}

	// 3. 回写 .env（保留其余内容与注释）
	envPath := filepath.Join(composeDir, ".env")
	kv := make([][2]string, 0, len(portFields))
	for _, f := range portFields {
		kv = append(kv, [2]string{f.name, strconv.Itoa(f.get(newP))})
	}
	if err := setEnvKeys(envPath, kv); err != nil {
		writeJSON(w, settingsResult{Error: fmt.Sprintf("写入 %s 失败: %v", envPath, err)})
		return
	}

	// 4. compose up -d：重建映射变化的容器（数据卷不动）
	out, cerr := nodeinit.ComposeUp(r.Context(), nodeinit.Opts{ComposeDir: composeDir}, 3*time.Minute)
	if cerr != nil {
		writeJSON(w, settingsResult{Error: fmt.Sprintf("compose up 失败（端口已写入 .env，修正后重试或手动回滚）: %v — %s",
			cerr, truncate(strings.TrimSpace(out), 300))})
		return
	}

	// 5. 成功后面板监控目标就地切换（否则轮询仍打旧端口，全线飘红）
	retargetPorts(newP)
	// 目标地址已变，作废缓存（下次请求重新聚合/查链）
	overviewCache.Invalidate()
	subnetStatusCache.Invalidate()
	writeJSON(w, settingsResult{OK: true, Ports: &newP, Detail: truncate(strings.TrimSpace(out), 300)})
}

// retargetPorts 端口变更后就地切换面板监控目标（与 resolveUIConfig 同一套改写规则）。
func retargetPorts(s portSettings) {
	nodeGQLURL = fmt.Sprintf("http://127.0.0.1:%d/gql", s.GQL)
	nodeRPCURL = fmt.Sprintf("http://127.0.0.1:%d", s.RPC)
	// PCCS：compose 网络别名（http://pccs:8081）宿主进程不可解析 → 改写为 127.0.0.1:新端口；
	// 显式配置的外部地址不动。
	if pccs := strings.TrimSpace(readEnvValue(filepath.Join(composeDir, ".env"), "PCCS_URL", "")); pccs != "" {
		if u, err := url.Parse(pccs); err == nil && u.Hostname() == "pccs" {
			u.Host = fmt.Sprintf("127.0.0.1:%d", s.Pccs)
			pccsURL = u.String()
		}
	}
}

// currentListenPort 面板当前实际监听端口（listenAddr 形如 ":31000" / "127.0.0.1:31000"）
func currentListenPort() int {
	if i := strings.LastIndex(listenAddr, ":"); i >= 0 {
		if p, err := strconv.Atoi(listenAddr[i+1:]); err == nil {
			return p
		}
	}
	return 0
}

// setEnvKeys 把 KEY=VALUE 写回 .env：已有行原位替换（保留注释与顺序），缺失键追加到末尾。
func setEnvKeys(path string, kv [][2]string) error {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil // 空文件/不存在：从干净状态开始
	} else {
		// 去掉末尾空行产生的多余元素，保持单结尾换行
		for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
			lines = lines[:len(lines)-1]
		}
	}
	pending := make(map[string]string, len(kv))
	for _, p := range kv {
		pending[p[0]] = p[1]
	}
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		eq := strings.Index(t, "=")
		if eq <= 0 {
			continue
		}
		if k := strings.TrimSpace(t[:eq]); k != "" {
			if v, ok := pending[k]; ok {
				lines[i] = k + "=" + v
				delete(pending, k)
			}
		}
	}
	for _, p := range kv {
		if v, ok := pending[p[0]]; ok {
			lines = append(lines, p[0]+"="+v)
		}
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}
