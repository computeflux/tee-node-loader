// setup.go — 初始化向导（节点未初始化时的首个流程）：
//
//				GET  /api/setup-status  报告 stack 目录是否缺少 docker-compose.yml/.env，附带可选环境与端口默认值
//		  POST /api/setup         从二进制内嵌模板生成 stack 目录：
//		    docker-compose.yml、.env（CHAIN_ENV 选定环境；NP_NODE_ID 等 agent 变量不预置，compose 有默认值兜底），
//	    genesis/<env>.json 直接写入节点运行目录 <DATA_DIR>/token_chain_data/config/genesis.json（无需中转导入）。
//	    端口被占用时自动向下顺延到下一个空闲端口；面板 UI 端口不可设置，按当前监听端口写入 .env。
//	    目录语义：选定的 stack 目录即节点数据根目录——token_chain_data 直接位于其下
//	    （模板默认 DATA_DIR=. ，与 tee-node cache/node0 的扁平布局一致），目录命名不受限制。
//				成功后服务端就地切换目标目录（composeDir/dataDir/GQL/RPC/PCCS URL），无需重启；
//				随后的监控数据一律来自运行中的本地 tee-node（GraphQL/RPC）。
package ui

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/computeflux/tee-node-loader/internal/nodeinit"
	"github.com/computeflux/tee-node-loader/internal/prereq"
	"github.com/computeflux/tee-node-loader/internal/stackstate"
)

// templateAssets 编译进二进制的安装模板（docker-compose.yml / .env.example / genesis/<env>.json），
// 由 main 通过 SetTemplateAssets 注入（embed 只能引用包内/子目录文件，故从 main 传入）。
var templateAssets fs.FS

// SetTemplateAssets 注入安装模板 FS（程序启动时调用一次；未注入时向导报错）。
func SetTemplateAssets(f fs.FS) { templateAssets = f }

// ── GET /api/setup-status ────────────────────────────────────────

type setupEnvInfo struct {
	Key       string `json:"key"`
	Available bool   `json:"available"` // 二进制内已嵌入该环境的 genesis/<key>.json
}

type setupStatusResp struct {
	NeedsSetup    bool           `json:"needs_setup"`    // stack 目录缺 docker-compose.yml 或 .env
	IdentityReady bool           `json:"identity_ready"` // 节点身份密钥已生成（TEE sealed，引导运行过容器）
	NodeStarted   bool           `json:"node_started"`   // tee-node 容器已创建过（compose up 执行过，任意状态）
	DefaultDir    string         `json:"default_dir"`
	DefaultEnv    string         `json:"default_env"` // main 优先（其 genesis 已内嵌时），否则第一个可用环境
	Envs          []setupEnvInfo `json:"envs"`
	Ports         map[string]int `json:"ports"`
}

// nodeStarted reports whether the tee-node container exists (any state) — i.e. `compose up`
// has run at least once. Identity alone must NOT grant console access: after account-init
// but before 「运行节点」, a refresh has to land back in the wizard (stage 3 pending).
// Docker query failures count as not-started (same precedent as handleInit; docker being
// entirely absent is already blocked globally by env-check).
func nodeStarted() bool {
	containers, err := listStackContainers(dockerClient(5 * time.Second))
	if err != nil {
		log.Printf("setup-status: list containers: %v", err)
		return false
	}
	return toContainerStatus(containers, "").Found
}

// stackDataRoot 解析节点数据根：compose 目录 + .env DATA_DIR（缺省 "." = stack 目录本身）。
func stackDataRoot(base string) string {
	rel := readEnvValue(filepath.Join(base, ".env"), "DATA_DIR", ".")
	if !filepath.IsAbs(rel) {
		rel = filepath.Join(base, rel)
	}
	return rel
}

// setupEnvOrder 候选 CHAIN_ENV 顺序；main 排最前 = 默认优先主网。
var setupEnvOrder = []string{"main", "test"}

// genesisEnvs 列出二进制已内嵌 genesis 的环境（genesis/*.json 文件名集合）。
func genesisEnvs() map[string]bool {
	available := map[string]bool{}
	if templateAssets == nil {
		return available
	}
	entries, err := fs.Glob(templateAssets, "genesis/*.json")
	if err != nil {
		return available
	}
	for _, e := range entries {
		available[strings.TrimSuffix(strings.TrimPrefix(e, "genesis/"), ".json")] = true
	}
	return available
}

func handleSetupStatus(w http.ResponseWriter, _ *http.Request) {
	avail := genesisEnvs()
	envs := make([]setupEnvInfo, 0, len(setupEnvOrder))
	defaultEnv := ""
	for _, key := range setupEnvOrder {
		ok := avail[key]
		envs = append(envs, setupEnvInfo{Key: key, Available: ok})
		if ok && defaultEnv == "" {
			defaultEnv = key
		}
	}
	writeJSON(w, setupStatusResp{
		NeedsSetup: !fileExists(filepath.Join(composeDir, "docker-compose.yml")) ||
			!fileExists(filepath.Join(composeDir, ".env")),
		// 身份就绪判定：引导运行过容器 = 账户初始化阶段已完成过。两个判据取或：
		//   ① loader 自落的标记文件（数据根 .account-init-done）——容器以 root 运行可能把
		//      config/ 锁成 0700，非 root 的 loader 无法 stat sealed 密钥，标记是可靠兜底；
		//   ② TEE sealed 验证者密钥存在（目录可读时直接判定，兼容旧 stack）。
		IdentityReady: fileExists(filepath.Join(stackDataRoot(composeDir), nodeinit.MarkerName)) ||
			fileExists(filepath.Join(stackDataRoot(composeDir), "token_chain_data", "config", "validator_dkg_key.sealed")),
		NodeStarted: nodeStarted(),
		DefaultDir:  composeDir,
		DefaultEnv:  defaultEnv,
		Envs:        envs,
		// 面板 UI 端口不在向导中设置（不可配置），故不返回
		Ports: map[string]int{
			"p2p":          30150,
			"rpc":          30151,
			"gql":          30152,
			"local_tunnel": 19000,
			"pccs":         8081,
		},
	})
}

// ── GET /api/env-check — 启动基础环境检查（docker compose / SGX 硬件）──

// handleEnvCheck UI 在启动 loading 阶段与 setup-status 并行调用：
// 任一失败（docker/compose 未安装、SGX 设备缺失）→ ok=false，
// 前端据此显示红色报警页并阻断全部操作（修复后刷新重检）。
func handleEnvCheck(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, prereq.RunBase())
}

// ── POST /api/setup ──────────────────────────────────────────────

type setupReq struct {
	Dir      string `json:"dir"`
	ChainEnv string `json:"chain_env"`
	Ports    struct {
		P2P         int `json:"p2p"`
		RPC         int `json:"rpc"`
		GQL         int `json:"gql"`
		LocalTunnel int `json:"local_tunnel"`
		PCCS        int `json:"pccs"`
	} `json:"ports"`
}

func handleSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req setupReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, nodeinit.Result{OK: false, Steps: []nodeinit.Step{{Name: "请求解析", Detail: err.Error()}}})
		return
	}

	res := nodeinit.Result{OK: true}
	add := func(name, detail string, ok bool) {
		detail = strings.ReplaceAll(strings.TrimSpace(detail), "\n", " ")
		if len(detail) > 800 {
			detail = detail[:800] + "…"
		}
		res.Steps = append(res.Steps, nodeinit.Step{Name: name, Detail: detail, OK: ok})
		if !ok {
			res.OK = false
		}
	}
	fail := func(name, detail string) {
		add(name, detail, false)
		writeJSON(w, res)
	}

	// 端口检查：范围合法后逐个探测占用，被占用/重复则向下顺延到下一个空闲端口
	taken := map[int]bool{}
	findFree := func(start int) (int, bool) {
		for p := start; p < 65535; p++ {
			if taken[p] || !portFree(p) {
				continue
			}
			taken[p] = true
			return p, true
		}
		return 0, false
	}
	assigns := []struct {
		name string
		dst  *int
	}{
		{"P2P_PORT", &req.Ports.P2P}, {"RPC_PORT", &req.Ports.RPC},
		{"GQL_PORT", &req.Ports.GQL}, {"LOCAL_TUNNEL_PORT", &req.Ports.LocalTunnel},
		{"PCCS_PORT", &req.Ports.PCCS},
	}
	var shifts []string
	for _, a := range assigns {
		if *a.dst < 1 || *a.dst > 65535 {
			fail("端口校验", fmt.Sprintf("%s=%d 超出 1-65535", a.name, *a.dst))
			return
		}
		orig := *a.dst
		p, ok := findFree(orig)
		if !ok {
			fail("端口校验", fmt.Sprintf("%s: %d 起无可用端口", a.name, orig))
			return
		}
		if p != orig {
			shifts = append(shifts, fmt.Sprintf("%s %d→%d", a.name, orig, p))
		}
		*a.dst = p
	}
	// AGENT_STATS_PORT（agent 统计回环发布端口，不在向导表单中）：默认 9601，被占用
	// 自动顺延——同机多栈都启用 agent 时不能抢同一个宿主端口。
	const defaultAgentStatsPort = 9601
	agentStats := defaultAgentStatsPort
	if p, ok := findFree(agentStats); ok {
		if p != agentStats {
			shifts = append(shifts, fmt.Sprintf("AGENT_STATS_PORT %d→%d", agentStats, p))
		}
		agentStats = p
	} else {
		fail("端口校验", fmt.Sprintf("AGENT_STATS_PORT: %d 起无可用端口", defaultAgentStatsPort))
		return
	}
	if len(shifts) > 0 {
		add("端口检查", strings.Join(shifts, "；")+"（原端口被占用/重复，已自动顺延）", true)
	}

	// 0. 模板必须已注入（main 启动时 SetTemplateAssets）
	if templateAssets == nil {
		fail("检查", "二进制未注入安装模板（internal/ui.SetTemplateAssets 未调用）")
		return
	}

	// 1. 目录
	dir := strings.TrimSpace(req.Dir)
	if dir == "" {
		fail("目录", "dir 不能为空")
		return
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		fail("目录", err.Error())
		return
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		fail("目录", "创建 "+absDir+": "+err.Error())
		return
	}
	add("目录", absDir, true)

	// stack 身份名（compose 项目名 / 容器名前缀）：按目录名派生并写入 .env STACK_NAME。
	// 同一台机器并行跑多个 stack 时，项目名/容器名/compose 网络名全部以此隔离，
	// 互不顶掉（历史教训：模板硬编码 tee-node-loader，第二个栈 up 时会与第一个栈冲突）。
	stack := nodeinit.SanitizeStackName(absDir)
	if stack == "" {
		fail("目录名", fmt.Sprintf("无法从 %s 派生合法 stack 名（需以字母或数字开头，仅 a-z 0-9 - _，其它字符按分隔符处理）——请换一个目录名", absDir))
		return
	}

	// 2. 环境校验 + 读内嵌 genesis（第 5 步直接写入节点运行目录）
	avail := genesisEnvs()
	env := strings.TrimSpace(req.ChainEnv)
	if env == "" {
		for _, k := range setupEnvOrder {
			if avail[k] {
				env = k
				break
			}
		}
	}
	if env == "" || !avail[env] {
		fail("环境", fmt.Sprintf("没有可用的内嵌 genesis：已嵌入 %v；%q 缺失时请把运营方创世文件放到 genesis/%s.json 重新编译",
			availKeys(avail), env, env))
		return
	}
	genesisData, err := fs.ReadFile(templateAssets, "genesis/"+env+".json")
	if err != nil {
		fail("genesis", fmt.Sprintf("读取内嵌 genesis/<%s>.json: %v", env, err))
		return
	}

	// 3. docker-compose.yml（已存在则保留，不覆盖用户改动）；新生成时按 stack 身份名
	//    改写项目名/容器名，实现同机多栈隔离。
	composePath := filepath.Join(absDir, "docker-compose.yml")
	composeExists := fileExists(composePath)
	if composeExists {
		add("docker-compose.yml", "已存在，保留："+composePath, true)
	} else {
		compose, rerr := fs.ReadFile(templateAssets, "docker-compose.yml")
		if rerr != nil {
			fail("docker-compose.yml", rerr.Error())
			return
		}
		compose = nodeinit.RenderComposeStack(compose, stack)
		if werr := os.WriteFile(composePath, compose, 0o644); werr != nil {
			fail("docker-compose.yml", werr.Error())
			return
		}
		add("生成 docker-compose.yml", fmt.Sprintf("%s（项目名/容器名前缀: %s）", composePath, stack), true)
	}

	// 4. .env（已存在则保留）：CHAIN_ENV=选定环境 + 端口；NP_NODE_ID/NP_LOCAL_TARGET/
	//    NP_FORWARD_TARGETS 不预置（compose ${VAR:-默认} 兜底，部署时按证书 CN 自行覆盖）
	envPath := filepath.Join(absDir, ".env")
	if fileExists(envPath) {
		add(".env", "已存在，保留："+envPath, true)
	} else {
		tpl, rerr := fs.ReadFile(templateAssets, ".env.example")
		if rerr != nil {
			fail(".env", rerr.Error())
			return
		}
		content := setupSetEnv(string(tpl), "CHAIN_ENV", env)
		content = setupSetEnv(content, "P2P_PORT", strconv.Itoa(req.Ports.P2P))
		content = setupSetEnv(content, "RPC_PORT", strconv.Itoa(req.Ports.RPC))
		content = setupSetEnv(content, "GQL_PORT", strconv.Itoa(req.Ports.GQL))
		content = setupSetEnv(content, "LOCAL_TUNNEL_PORT", strconv.Itoa(req.Ports.LocalTunnel))
		content = setupSetEnv(content, "PCCS_PORT", strconv.Itoa(req.Ports.PCCS))
		content = setupSetEnv(content, "AGENT_STATS_PORT", strconv.Itoa(agentStats))
		// STACK_NAME（stack 身份名）：compose 已存在时沿用其项目名（旧 stack 兼容，
		// 避免与已生成 compose 的容器名脱节），否则用目录派生名。
		stackID := stack
		if composeExists {
			if n := nodeinit.ReadComposeProjectName(composePath); n != "" {
				stackID = n
			}
		}
		content = setupSetEnvAlways(content, "STACK_NAME", stackID)
		// UI_PORT 不可设置：写入当前面板监听端口（下次启动 loader 的默认值）
		content = setupSetEnv(content, "UI_PORT", strconv.Itoa(listenPortOrDefault(listenAddr, 31000)))
		content = setupSetEnvAlways(content, "COMPOSE_PROFILES", "pccs")
		// 「链上操作」owner 账户种子：首次生成随机值写入 .env（loader 用它签名 Subnet 合约交易）。
		// 仅在此处（.env 不存在 → 新建）生成，已有 .env 不会被改动。
		if seed := GenOwnerSeed(); seed != "" {
			content = setupSetEnvAlways(content, "OWNER_SEED", seed)
		}
		if werr := os.WriteFile(envPath, []byte(content), 0o600); werr != nil {
			fail(".env", werr.Error())
			return
		}
		add("生成 .env", fmt.Sprintf("CHAIN_ENV=%s，端口 %d/%d/%d/%d（P2P/RPC/GQL/隧道）", env, req.Ports.P2P, req.Ports.RPC, req.Ports.GQL, req.Ports.LocalTunnel), true)
	}

	// 5. genesis 直接写入节点运行目录 <DATA_DIR>/token_chain_data/config/genesis.json：
	//    与容器挂载路径一一对应，后续「一键接入」无需再导入。DATA_DIR 从 .env 解析，
	//    缺省 "."（模板默认）= stack 目录本身——token_chain_data 不再套 data 层；
	//    旧 stack 显式写了 DATA_DIR=./data 时仍按其解析。
	resolvedData := stackDataRoot(absDir)
	cfgDir := filepath.Join(resolvedData, "token_chain_data", "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		fail("生成 genesis.json", err.Error())
		return
	}
	genesisPath := filepath.Join(cfgDir, "genesis.json")
	if err := os.WriteFile(genesisPath, genesisData, 0o644); err != nil {
		detail := err.Error()
		// 容器以 root 运行时会把 token_chain_data/config 锁成 0700 root——非 root 的 loader
		// 写不进去；给出可操作指引而不是裸权限错误。
		if strings.Contains(detail, "permission denied") {
			detail += fmt.Sprintf("：目录被容器以 root 锁定，请执行 sudo chown -R %d:%d %s（或停容器后删除该目录重新初始化）", os.Getuid(), os.Getgid(), cfgDir)
		}
		fail("生成 genesis.json", detail)
		return
	}
	add("生成 genesis.json", fmt.Sprintf("CHAIN_ENV=%s → %s（%d 字节，来自二进制，已就位于节点运行目录）", env, genesisPath, len(genesisData)), true)

	// 5.5 补齐运行默认文件（data/priv_validator_state.json + config.toml，只补缺不覆盖；
	//     缺失时共识首次签名会 panic / 宿主 cometbft CLI 调试报错，详见 nodeinit/defaults.go）：
	if created, derr := nodeinit.EnsureRuntimeDefaults(filepath.Join(resolvedData, "token_chain_data")); derr != nil {
		fail("准备默认配置", derr.Error())
		return
	} else if len(created) > 0 {
		add("准备默认配置", "已生成: "+strings.Join(created, ", ")+"（已有文件不覆盖）", true)
	}

	// 6. 就地切换服务端目标目录/地址：后续 overview、init、logs 都指向新 stack，无需重启；
	//    并持久化到当前目录的 tee-node-loader-state.json（或 TEE_NODE_LOADER_STATE 指定）——下次 gui/serve
	//    启动直接复用该目录（不再回落到二进制工作目录导致向导重复出现）。
	composeDir = absDir
	dataDir = resolvedData
	if serr := stackstate.Save(absDir); serr != nil {
		log.Printf("stackstate: save %s: %v", absDir, serr)
	}
	nodeGQLURL = fmt.Sprintf("http://127.0.0.1:%d/gql", req.Ports.GQL)
	nodeRPCURL = fmt.Sprintf("http://127.0.0.1:%d", req.Ports.RPC)
	if req.Ports.PCCS > 0 {
		pccsURL = fmt.Sprintf("http://127.0.0.1:%d", req.Ports.PCCS)
	}
	// stack 身份名就地切换（.env STACK_NAME；旧 stack 无该变量 → 保持当前值）：
	// 后续容器过滤/日志/重启都按新身份查询本栈容器。
	if sn := readEnvValue(envPath, "STACK_NAME", ""); sn != "" {
		stackName = sn
	}
	// 目录/目标地址已变，作废缓存
	overviewCache.Invalidate()
	subnetStatusCache.Invalidate()

	res.Hint = "设置完成：genesis 已写入节点运行目录，无需再导入。点「启动节点」即拉起 tee-node（compose up -d），成功后自动进入控制台；此后监控数据全部读自运行中的本地节点。"
	writeJSON(w, res)
}

// portFree 探测 TCP 端口是否空闲（回环绑定试探；能绑上即认为可用）。
func portFree(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// listenPortOrDefault 从监听地址（":31000" / "127.0.0.1:31050"）解析端口；失败回落默认值。
func listenPortOrDefault(addr string, def int) int {
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		if p, err := strconv.Atoi(strings.TrimSpace(addr[i+1:])); err == nil && p > 0 && p < 65536 {
			return p
		}
	}
	return def
}

// readEnvValue 从 .env 文件读键值（简单行扫描；缺失/空值回落 def）。
func readEnvValue(path, key, def string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return def
	}
	for _, ln := range strings.Split(string(data), "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, key+"=") {
			if v := strings.TrimSpace(strings.TrimPrefix(ln, key+"=")); v != "" {
				return v
			}
		}
	}
	return def
}

func availKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// setupSetEnv 覆盖 .env 模板中已有行；value 为空时不改动（与 CLI install 同语义）。
func setupSetEnv(content, key, value string) string {
	if strings.TrimSpace(value) == "" {
		return content
	}
	return setupSetEnvAlways(content, key, value)
}

// setupSetEnvAlways 无条件覆盖（缺失则追加）。
func setupSetEnvAlways(content, key, value string) string {
	lines := strings.Split(content, "\n")
	for i, ln := range lines {
		if strings.HasPrefix(ln, key+"=") {
			lines[i] = key + "=" + value
			return strings.Join(lines, "\n")
		}
	}
	return content + fmt.Sprintf("\n%s=%s\n", key, value)
}
