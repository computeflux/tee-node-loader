// version.go — 镜像版本检查与一键升级。
//
//	GET  /api/version-check  本栈容器**实际**镜像 vs 版本文件按 CHAIN_ENV 的推荐镜像
//	POST /api/upgrade        写 .env 新镜像引用 → docker compose up -d 重建容器
//
// 版本文件（默认 http://test.computeflux.ai/version，.env VERSION_URL 可覆盖）是运营方
// 发布的静态 JSON，键格式 {env}_{component}：test_node/main_node、test_pccs/main_pccs、
// test_agent/main_agent，值为完整镜像引用（如 wetee/tee-provider:2027-01-02-18_02）。
// 宽容解析：容忍尾逗号与重复键（线上历史文件两者都出现过）；agent 组件兼容旧笔误键
// agent_pccs（迁移期回落）。
//
// 「当前版本」以 Docker 里本栈容器的实际镜像为准（不是 .env 声明值）——.env 与运行容器
// 可能脱节（改过 .env 没重建），对比必须反映真实状态。未部署的组件（profile 未启用/
// 从未 up 过）不参与升级。
package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/computeflux/tee-node-loader/internal/nodeinit"
	"github.com/computeflux/tee-node-loader/internal/prereq"
)

// defaultVersionURL 运营方版本文件默认地址（.env VERSION_URL 可覆盖）。
const defaultVersionURL = "http://test.computeflux.ai/version"

// nodeImageRepo compose 模板里 tee-node 服务写死的镜像仓库名（image: wetee/tee-provider:${TEE_NODE_TAG}）：
// .env 只存 tag，版本文件给的是完整引用——仓库不一致时拒绝升级并说明原因。
const nodeImageRepo = "wetee/tee-provider"

// versionFileCacheTTL 版本文件拉取缓存（静态文件，前端轮询不宜每次都打源站）。
const versionFileCacheTTL = 60 * time.Second

// ── 数据结构 ──────────────────────────────────────────────────────

// VersionItem 单组件的版本对比结果。
type VersionItem struct {
	Component string `json:"component"`         // node / pccs / agent
	Current   string `json:"current,omitempty"` // 本栈容器实际镜像（空 = 未部署或查询失败）
	Latest    string `json:"latest,omitempty"`  // 版本文件对该 CHAIN_ENV 的推荐镜像（空 = 文件未提供）
	Deployed  bool   `json:"deployed"`          // 本栈存在该容器（任意状态；all=1 含已停止）
	Outdated  bool   `json:"outdated"`          // Deployed && Latest 非空 && Current != Latest → 可升级
}

// VersionCheckResp GET /api/version-check 响应。
type VersionCheckResp struct {
	OK       bool          `json:"ok"`
	URL      string        `json:"url"`
	Env      string        `json:"env"`             // stack .env CHAIN_ENV（选版本文件的列）
	Error    string        `json:"error,omitempty"` // 版本文件拉取/解析失败（不阻塞面板其余功能）
	Items    []VersionItem `json:"items"`
	Outdated int           `json:"outdated"` // Items 中 Outdated 的个数
	At       time.Time     `json:"at"`       // 本次检查时间（UTC）
}

// upgradeReq POST /api/upgrade 请求体（Component 空 = 升级全部过期组件）。
type upgradeReq struct {
	Component string `json:"component"`
}

// upgradeResult POST /api/upgrade 响应（steps 与初始化向导同构，前端复用渲染）。
type upgradeResult struct {
	OK     bool            `json:"ok"`
	Error  string          `json:"error,omitempty"`
	Steps  []nodeinit.Step `json:"steps,omitempty"`
	Hint   string          `json:"hint,omitempty"`
	Detail string          `json:"detail,omitempty"` // compose 输出尾部
}

// ── 版本文件拉取与解析 ────────────────────────────────────────────

var trailingCommaRe = regexp.MustCompile(`,(\s*[}\]])`)

// parseVersionJSON 宽容解析版本文件：去尾逗号后按 map[string]string 解码
// （重复键 Go 取最后一个值，与浏览器 JSON.parse 语义一致）。
func parseVersionJSON(data []byte) (map[string]string, error) {
	cleaned := trailingCommaRe.ReplaceAll(data, []byte("$1"))
	var m map[string]string
	if err := json.Unmarshal(cleaned, &m); err != nil {
		return nil, fmt.Errorf("版本文件不是合法的 JSON 映射: %w", err)
	}
	return m, nil
}

// versionFileCache 版本文件内容缓存（URL → 解析结果）；升级后立即作废。
type versionFileCache struct {
	m   map[string]string
	err string
	at  time.Time
}

var (
	versionMu    sync.Mutex
	versionCache = map[string]*versionFileCache{}
)

func invalidateVersionCache() {
	versionMu.Lock()
	versionCache = map[string]*versionFileCache{}
	versionMu.Unlock()
}

// fetchVersionFile 拉取并解析版本文件（60s 缓存；ctx 超时兜底网络挂死）。
func fetchVersionFile(ctx context.Context, url string) (map[string]string, string) {
	versionMu.Lock()
	if c, ok := versionCache[url]; ok && time.Since(c.at) < versionFileCacheTTL {
		versionMu.Unlock()
		return c.m, c.err
	}
	versionMu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "版本文件 URL 非法: " + err.Error()
	}
	resp, err := httpClient(10 * time.Second).Do(req)
	if err != nil {
		return nil, "拉取版本文件失败: " + err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Sprintf("版本文件 HTTP %d", resp.StatusCode)
	}
	data, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if rerr != nil {
		return nil, "读取版本文件失败: " + rerr.Error()
	}
	m, perr := parseVersionJSON(data)
	errStr := ""
	if perr != nil {
		errStr = perr.Error()
	}
	versionMu.Lock()
	versionCache[url] = &versionFileCache{m: m, err: errStr, at: time.Now()}
	versionMu.Unlock()
	return m, errStr
}

// versionKeyFor 组件在版本文件里的候选键（按优先级）：规范键 {env}_{component}；
// agent 兼容历史笔误键 agent_pccs（线上旧文件只有它，迁移期回落）。
func versionKeyFor(env, component string) []string {
	keys := []string{env + "_" + component}
	if component == "agent" {
		keys = append(keys, "agent_pccs")
	}
	return keys
}

func lookupVersion(m map[string]string, env, component string) string {
	for _, k := range versionKeyFor(env, component) {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	return ""
}

// splitImageRef 拆完整镜像引用为 (仓库, tag)。无 tag 时按 docker 默认 latest 处理返回空 tag。
func splitImageRef(ref string) (repo, tag string) {
	slash := strings.LastIndex(ref, "/")
	rest := ref[slash+1:]
	if i := strings.LastIndex(rest, ":"); i >= 0 {
		return ref[:slash+1+i], rest[i+1:]
	}
	return ref, "latest"
}

// stackEnvForVersion 读 stack .env 的 CHAIN_ENV / VERSION_URL（compose 模板默认 main）。
func stackEnvForVersion() (env, url string) {
	e := prereq.ReadEnv(composeDir) // 可能为 nil，索引安全
	env = strings.TrimSpace(e["CHAIN_ENV"])
	if env == "" {
		env = "main"
	}
	url = strings.TrimSpace(e["VERSION_URL"])
	if url == "" {
		url = defaultVersionURL
	}
	return env, url
}

// collectVersionItems 聚合版本文件推荐值与本栈容器实际镜像。docker 查询失败时
// Current/Deployed 留空（items 仍给出 Latest，前端可展示推荐值）。
func collectVersionItems(ctx context.Context) (env, url string, items []VersionItem, errStr string) {
	env, url = stackEnvForVersion()
	m, ferr := fetchVersionFile(ctx, url)
	if ferr != "" {
		errStr = ferr
	}
	var containers []dockerContainer
	dockerOK := false
	if cs, derr := listStackContainers(dockerClient(5 * time.Second)); derr == nil {
		containers, dockerOK = cs, true
	} else if errStr == "" {
		errStr = "docker 查询失败: " + derr.Error()
	}
	for _, comp := range []struct{ name, suffix string }{
		{"node", ""}, {"pccs", "-pccs"}, {"agent", "-agent"},
	} {
		it := VersionItem{Component: comp.name}
		if m != nil {
			it.Latest = lookupVersion(m, env, comp.name)
		}
		if dockerOK {
			st := toContainerStatus(containers, comp.suffix)
			if st.Found {
				it.Deployed = true
				it.Current = st.Image
				it.Outdated = it.Latest != "" && it.Current != it.Latest
			}
		}
		items = append(items, it)
	}
	return env, url, items, errStr
}

// ── GET /api/version-check ────────────────────────────────────────

var handleVersionCheck = func(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	env, url, items, errStr := collectVersionItems(r.Context())
	n := 0
	for _, it := range items {
		if it.Outdated {
			n++
		}
	}
	writeJSON(w, VersionCheckResp{
		OK: errStr == "", URL: url, Env: env, Error: errStr,
		Items: items, Outdated: n, At: time.Now().UTC(),
	})
}

// ── POST /api/upgrade ─────────────────────────────────────────────

var handleUpgrade = func(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req upgradeReq
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
	}
	comp := strings.TrimSpace(req.Component)

	res := upgradeResult{OK: true}
	addStep := func(name, detail string, ok bool) {
		res.Steps = append(res.Steps, nodeinit.Step{Name: name, Detail: detail, OK: ok})
		if !ok {
			res.OK = false
		}
	}
	failNow := func(detail string) {
		res.OK = false // 拒绝路径必须 ok=false：前端据 ok 区分成功/失败 toast
		res.Error = detail
		writeJSON(w, res)
	}

	env, url, items, errStr := collectVersionItems(r.Context())
	if errStr != "" {
		failNow("版本检查失败：" + errStr)
		return
	}
	addStep("版本检查", fmt.Sprintf("env=%s，%d 个组件过期（%s）", env, countOutdated(items), url), true)

	// 目标组件：指定则校验其确实可升级；缺省 = 全部过期组件。
	var targets []VersionItem
	for _, it := range items {
		if !it.Outdated {
			if comp != "" && it.Component == comp {
				failNow(fmt.Sprintf("%s 已是最新（%s），无需升级", comp, it.Current))
				return
			}
			continue
		}
		if comp == "" || it.Component == comp {
			targets = append(targets, it)
		}
	}
	if comp != "" && len(targets) == 0 {
		failNow("版本文件中没有 " + comp + " 组件的可升级项")
		return
	}
	if len(targets) == 0 {
		res.Hint = "所有已部署组件都是最新镜像，无需升级"
		writeJSON(w, res)
		return
	}

	// 写 .env：node → TEE_NODE_TAG（仓库校验）；pccs/agent → 完整镜像引用。
	envPath := filepath.Join(composeDir, ".env")
	content, rerr := os.ReadFile(envPath)
	if rerr != nil {
		failNow("读取 .env 失败: " + rerr.Error())
		return
	}
	text := string(content)
	for _, it := range targets {
		repo, tag := splitImageRef(it.Latest)
		switch it.Component {
		case "node":
			if repo != nodeImageRepo {
				failNow(fmt.Sprintf("版本文件的 node 镜像仓库 %q 与 compose 模板固定的 %q 不一致，无法只升级 tag", repo, nodeImageRepo))
				return
			}
			text = setupSetEnvAlways(text, "TEE_NODE_TAG", tag)
			addStep("更新 .env", fmt.Sprintf("TEE_NODE_TAG=%s（%s → %s）", tag, it.Current, it.Latest), true)
		case "pccs":
			text = setupSetEnvAlways(text, "PCCS_IMAGE", it.Latest)
			addStep("更新 .env", fmt.Sprintf("PCCS_IMAGE=%s（%s → %s）", it.Latest, it.Current, it.Latest), true)
		case "agent":
			text = setupSetEnvAlways(text, "AGENT_IMAGE", it.Latest)
			addStep("更新 .env", fmt.Sprintf("AGENT_IMAGE=%s（%s → %s）", it.Latest, it.Current, it.Latest), true)
		}
	}
	if werr := os.WriteFile(envPath, []byte(text), 0o600); werr != nil {
		failNow("写入 .env 失败: " + werr.Error())
		return
	}

	// compose up -d：镜像引用变化 → 重建对应容器（本地没有新 tag 时自动拉取，tee-provider
	// 镜像较大，超时给到 10 分钟）。
	o := nodeinit.Opts{ComposeDir: composeDir, DataDir: dataDir}
	out, uerr := nodeinit.ComposeRun(r.Context(), o, 10*time.Minute, "up", "-d")
	invalidateVersionCache() // 升级后容器镜像已变，下次检查必须重新对比
	overviewCache.Invalidate()
	detail := tailText(out, 400)
	if uerr != nil {
		addStep("重建容器", fmt.Sprintf("compose up -d 失败: %v %s", uerr, detail), false)
		res.Hint = "容器可能处于旧镜像运行状态，可重试升级或到「资源使用」手动重启"
		writeJSON(w, res)
		return
	}
	addStep("重建容器", "docker compose up -d 完成（新镜像已生效）", true)
	names := make([]string, 0, len(targets))
	for _, it := range targets {
		names = append(names, fmt.Sprintf("%s → %s", it.Component, it.Latest))
	}
	res.Hint = "已升级: " + strings.Join(names, "；")
	writeJSON(w, res)
}

func countOutdated(items []VersionItem) int {
	n := 0
	for _, it := range items {
		if it.Outdated {
			n++
		}
	}
	return n
}
