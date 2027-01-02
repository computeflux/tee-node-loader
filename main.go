// tee-node-loader — 单二进制交付：安装、启动、监控 TEE 服务节点。
//
// 用户拿到一个二进制即可部署一个节点：
//
//	./tee-node-loader install     # 写 compose/.env → 前置检查 → docker compose up -d
//	./tee-node-loader ui          # 宿主进程运行监控面板（读 stack 目录 .env 取默认值）
//	./tee-node-loader init        # 一键接入网络（= UI 按钮；genesis 导入 + up tee-node）
//	./tee-node-loader prereqs     # 仅前置检查
//	./tee-node-loader up|down|restart|ps|logs   # docker compose 直通
//
// compose 模板与 .env 模板通过 go:embed 打进二进制，独立分发无需附带任何文件；
// 写出的 stack 目录同时支持纯 docker compose 手动操作（power user 路径）。
package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/computeflux/tee-node-loader/internal/nodeinit"
	"github.com/computeflux/tee-node-loader/internal/prereq"
	"github.com/computeflux/tee-node-loader/internal/stackstate"
	"github.com/computeflux/tee-node-loader/internal/ui"
)

// docker-compose.yml / .env.example / genesis/<env>.json：安装与初始化向导从二进制复制生成。
// genesis 按 CHAIN_ENV 环境区分（main/test/…），文件存在即可用，无需改代码。
//
//go:embed docker-compose.yml .env.example genesis
var assets embed.FS

// 前端构建产物（frontend/ npm run build → dist）；需先跑 scripts/build.sh 或手动
// 在 frontend/ 下 npm install && npm run build，否则 go build 因 embed 无匹配文件报错。
//
//go:embed all:frontend/dist
var distFS embed.FS

// frontendFS 返回前端静态资源根（index.html + assets/）；GUI 资产服务器与 serve 模式共用。
func frontendFS() fs.FS {
	sub, err := fs.Sub(distFS, "frontend/dist")
	if err != nil {
		panic("frontend assets: " + err.Error())
	}
	return sub
}

var version = "dev" // 发布时 -ldflags "-X main.version=vX.Y.Z" 注入

func main() {
	ui.SetAssets(frontendFS())
	ui.SetTemplateAssets(assets)
	if len(os.Args) < 2 {
		// 无参数 = GUI 桌面模式（双击启动）；无头服务器用 serve 子命令
		if err := runGUI(nil); err != nil {
			fmt.Fprintln(os.Stderr, "ERROR:", err)
			fmt.Fprintln(os.Stderr, "（无图形环境？请用: tee-node-loader serve）")
			os.Exit(1)
		}
		return
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	if strings.HasPrefix(cmd, "-") {
		// flag 风格首参（如 --gql URL）→ 按 GUI 模式处理，全部参数透传
		if gerr := runGUI(os.Args[1:]); gerr != nil {
			fmt.Fprintln(os.Stderr, "ERROR:", gerr)
			os.Exit(1)
		}
		return
	}
	switch cmd {
	case "gui":
		err = runGUI(args)
	case "install":
		err = cmdInstall(args)
	case "ui", "serve": // serve 是 ui 的别名：无头服务器模式（同一功能）
		err = cmdUI(args)
	case "init":
		err = cmdInit(args)
	case "account-init":
		err = cmdAccountInit(args)
	case "prereqs":
		err = cmdPrereqs(args)
	case "up", "down", "restart", "ps":
		err = cmdCompose(cmd, args)
	case "logs":
		err = cmdLogs(args)
	case "version", "--version", "-v":
		fmt.Println("tee-node-loader", version)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `tee-node-loader %s — TEE 服务节点单二进制部署器

用法: tee-node-loader [command] [flags]

无命令 = GUI 桌面模式（Wails 窗口内嵌同一套监控面板；需图形环境）。
无头服务器用 serve（= ui）子命令：HTTP 面板 + CLI 全套能力，单二进制双模式。

命令:
  gui        启动 GUI 桌面应用（默认；同无参数运行，stack 目录由当前目录的 state 文件解析）
  install    一键安装：写 docker-compose.yml/.env → 前置检查 → docker compose up -d
  ui/serve   前台运行监控面板（默认 :31000，读 stack .env 取端口/地址默认值）
  init       一键接入网络：导入 genesis/配置 → up tee-node → 汇报状态
  account-init
             初始化节点账户：一次性容器运行 tee-node 账户模式（TEE_NODE_ACCOUNT_INIT=1），
             生成/加载 TEE 密封身份并输出 Ed25519 中继链账户供充值；成功后记录 stack 目录
  prereqs    仅执行部署前置检查（docker/compose、SGX 设备、端口、数据目录）
  up/down/restart/ps
             docker compose 直通（--dir 指定 stack 目录）
  logs       查看节点日志（--tail N，-f 跟随；默认最近 200 行）
  version    显示版本

install 常用 flags:
  --dir DIR          stack 目录（默认当前目录）
  --tag TAG          TEE_NODE_TAG 镜像 tag
  --chain-env ENV    CHAIN_ENV: local/test/main（默认 test）
  --genesis-url URL  genesis.json 下载地址（写入 .env；亦可事后放 data/import/）
  --with-agent       同时启用公网接入 agent（profile=agent；需 AGENT_IMAGE 与证书）
  --no-pccs          不启用容器化 PCCS（宿主已有 PCCS 时用，PCCS_URL 仍指向它监控）
  --simulation       模拟模式：OE_SIMULATION=1 并自动注释 compose 的 SGX devices 段
  --systemd          以 systemd 常驻运行监控 UI（需 root）
  --no-start         只写配置 + 前置检查，不启动容器
  --force            覆盖已存在的 docker-compose.yml / .env

示例:
  ./tee-node-loader                                        # GUI 桌面应用（双击/无参数）
  ./tee-node-loader install --dir ~/node-stack --tag 2026-12-31-19_37 --genesis-url https://op.example/genesis.json
  ./tee-node-loader init --dir ~/node-stack                # 或打开 UI 点「一键接入网络」
  cd ~/node-stack && ./tee-node-loader serve               # 无头面板: http://<host>:31000（读当前目录 .env / state）
`, version)
}

// ── install ──────────────────────────────────────────────────────

func cmdInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	dir := fs.String("dir", ".", "stack 目录（docker-compose.yml/.env/data/ 写入处）")
	tag := fs.String("tag", "", "TEE_NODE_TAG 镜像 tag（空 = 模板默认）")
	chainEnv := fs.String("chain-env", "", "CHAIN_ENV: local/test/main（空 = 模板默认 main）")
	genesisURL := fs.String("genesis-url", "", "GENESIS_URL：genesis.json 下载地址")
	withAgent := fs.Bool("with-agent", false, "启用公网接入 agent（profile=agent）")
	noPCCS := fs.Bool("no-pccs", false, "不启用容器化 PCCS")
	simulation := fs.Bool("simulation", false, "OE_SIMULATION=1 模拟模式（自动注释 compose devices 段）")
	systemd := fs.Bool("systemd", false, "安装 UI systemd 服务（需 root）")
	noStart := fs.Bool("no-start", false, "只写配置 + 检查，不启动容器")
	force := fs.Bool("force", false, "覆盖已存在的 docker-compose.yml / .env")
	uiPort := fs.Int("ui-port", 31000, "监控面板默认端口（写入 .env UI_PORT）")
	fs.Parse(args)

	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return fmt.Errorf("创建 stack 目录 %s: %w", absDir, err)
	}

	// stack 身份名（compose 项目名/容器名前缀）：按目录名派生并写入 .env STACK_NAME，
	// 同机多 stack 并行时互相隔离（详见 internal/nodeinit/stackname.go）。
	stack := nodeinit.SanitizeStackName(absDir)
	if stack == "" {
		return fmt.Errorf("无法从 %s 派生合法 stack 名（需以字母或数字开头，仅 a-z 0-9 - _）——请换一个目录名", absDir)
	}

	// 1. docker-compose.yml（模板 + stack 身份渲染 + 可选 simulation 处理）
	composePath := filepath.Join(absDir, "docker-compose.yml")
	composeRegenerated := false
	if fileExists(composePath) && !*force {
		fmt.Printf("· docker-compose.yml 已存在，保留（--force 覆盖）: %s\n", composePath)
	} else {
		compose, rerr := assets.ReadFile("docker-compose.yml")
		if rerr != nil {
			return rerr
		}
		compose = nodeinit.RenderComposeStack(compose, stack)
		if *simulation {
			compose = stripDevicesBlock(compose)
		}
		if werr := os.WriteFile(composePath, compose, 0o644); werr != nil {
			return werr
		}
		composeRegenerated = true
		fmt.Printf("✓ 写入 %s（项目名/容器名前缀: %s）%s\n", composePath, stack, map[bool]string{true: "（simulation：已移除 SGX devices 段）", false: ""}[*simulation])
	}

	// 2. .env（模板 + flags 覆盖）
	envPath := filepath.Join(absDir, ".env")
	if fileExists(envPath) && !*force {
		fmt.Printf("· .env 已存在，保留（--force 覆盖；手动改端口/镜像 tag 请直接编辑）: %s\n", envPath)
	} else {
		env, rerr := assets.ReadFile(".env.example")
		if rerr != nil {
			return rerr
		}
		content := string(env)
		// STACK_NAME：compose 保留未重新生成时沿用其项目名（旧 stack 兼容），否则用目录派生名
		stackID := stack
		if !composeRegenerated {
			if n := nodeinit.ReadComposeProjectName(composePath); n != "" {
				stackID = n
			}
		}
		content = setEnvLineAlways(content, "STACK_NAME", stackID)
		content = setEnvLine(content, "TEE_NODE_TAG", *tag)
		content = setEnvLine(content, "CHAIN_ENV", *chainEnv)
		content = setEnvLine(content, "GENESIS_URL", *genesisURL)
		content = setEnvLine(content, "OE_SIMULATION", boolEnv(*simulation))
		content = setEnvLine(content, "UI_PORT", strconv.Itoa(*uiPort))
		profiles := []string{}
		if !*noPCCS {
			profiles = append(profiles, "pccs")
		}
		if *withAgent {
			profiles = append(profiles, "agent")
		}
		content = setEnvLineAlways(content, "COMPOSE_PROFILES", strings.Join(profiles, ","))
		// 「链上操作」owner 账户种子：生成随机值写入 .env（loader 用它签名 Subnet 合约交易）。
		if seed := ui.GenOwnerSeed(); seed != "" {
			content = setEnvLine(content, "OWNER_SEED", seed)
		}
		if werr := os.WriteFile(envPath, []byte(content), 0o600); werr != nil {
			return werr
		}
		fmt.Printf("✓ 写入 %s（profiles=%q）\n", envPath, strings.Join(profiles, ","))
	}

	// .env.example 同步落盘（nodeinit 在 .env 缺失时的兑底模板；已存在则保留）
	if examplePath := filepath.Join(absDir, ".env.example"); !fileExists(examplePath) {
		if tpl, rerr := assets.ReadFile(".env.example"); rerr == nil {
			os.WriteFile(examplePath, tpl, 0o644)
		}
	}

	// 记录 stack 目录（当前目录 tee-node-loader-state.json，或 TEE_NODE_LOADER_STATE 指定）：
	// gui/serve 下次启动直接复用
	if serr := stackstate.Save(absDir); serr != nil {
		fmt.Printf("! 记录 stack 目录失败: %v\n", serr)
	}

	// 3. 前置检查
	report := prereq.Run(prereq.Opts{Dir: absDir, Simulation: *simulation, ExtraPorts: []int{*uiPort}})
	printReport(report)
	if report.Fails > 0 {
		return fmt.Errorf("前置检查 %d 项 FAIL，已停止（修复后重跑 install，或 --no-start 先看配置）", report.Fails)
	}

	// 4. 启动容器
	if *noStart {
		fmt.Println("\n✓ 配置就绪（--no-start 未启动容器）。下一步: loader init 或直接 docker compose up -d")
		return nil
	}
	fmt.Println("\n== 启动容器（首次会拉取镜像，可能较慢）==")
	if err := composeUp(absDir); err != nil {
		return fmt.Errorf("docker compose up 失败: %w（可重试: loader up --dir %s）", err, absDir)
	}

	// 5. systemd UI（可选）
	if *systemd {
		if err := installSystemService(absDir, *uiPort); err != nil {
			fmt.Fprintf(os.Stderr, "! systemd UI 安装失败: %v\n", err)
		}
	}

	// 6. 总结
	// 节点数据根 = DATA_DIR（模板默认 . = stack 目录本身）；genesis 就位判定同路径契约
	dataRel := "."
	if envMap := prereq.ReadEnv(absDir); envMap != nil {
		if v := strings.TrimSpace(envMap["DATA_DIR"]); v != "" {
			dataRel = v
		}
	}
	genesisRoot := dataRel
	if !filepath.IsAbs(genesisRoot) {
		genesisRoot = filepath.Join(absDir, genesisRoot)
	}
	genesisReady := fileExists(filepath.Join(genesisRoot, "token_chain_data", "config", "genesis.json"))
	fmt.Printf(`
== 安装完成 ==
  stack 目录 : %s
  监控面板   : cd %s && ./tee-node-loader ui   （启动后访问 http://<host>:%d）
  genesis    : %s
`, absDir, absDir, *uiPort, map[bool]string{true: "已就绪", false: "未导入——把运营方配置放入 data/import/ 或 .env 设 GENESIS_URL，然后执行 loader init（或面板「一键接入网络」）"}[genesisReady])
	return nil
}

// stripDevicesBlock 移除 compose 模板中 tee-node 的 devices: 段（simulation 模式用；
// 无 SGX 设备的宿主带着 devices 段会直接起不来）。按行匹配模板结构，改模板需同步。
func stripDevicesBlock(compose []byte) []byte {
	lines := strings.Split(string(compose), "\n")
	out := make([]string, 0, len(lines))
	skip := false
	for _, ln := range lines {
		if strings.TrimSpace(ln) == "devices:" {
			skip = true
			continue
		}
		if skip {
			if strings.HasPrefix(ln, "      - ") {
				continue
			}
			skip = false
		}
		out = append(out, ln)
	}
	return []byte(strings.Join(out, "\n"))
}

func installSystemService(absDir string, uiPort int) error {
	if os.Geteuid() != 0 {
		exe, _ := os.Executable()
		fmt.Printf("! --systemd 需要 root。手动安装：\n    sudo tee /etc/systemd/system/tee-node-loader-ui.service <<EOF\n[Unit]\nDescription=tee-node-loader UI\nAfter=network-online.target docker.service\nWants=network-online.target\n\n[Service]\nWorkingDirectory=%s\nExecStart=%s ui --listen :%d\nRestart=always\nRestartSec=3\n\n[Install]\nWantedBy=multi-user.target\nEOF\n    sudo systemctl daemon-reload && sudo systemctl enable --now tee-node-loader-ui\n", absDir, exe, uiPort)
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved
	}
	unit := fmt.Sprintf(`[Unit]
Description=tee-node-loader monitoring UI (%s)
After=network-online.target docker.service
Wants=network-online.target

[Service]
WorkingDirectory=%s
ExecStart=%s ui --listen :%d
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
`, absDir, absDir, exe, uiPort)
	unitPath := "/etc/systemd/system/tee-node-loader-ui.service"
	if err := os.WriteFile(unitPath, []byte(unit), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", "tee-node-loader-ui"}} {
		if out, err := exec.Command("systemctl", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl %v: %w (%s)", args, err, strings.TrimSpace(string(out)))
		}
	}
	fmt.Printf("✓ UI systemd 服务已安装并启动: %s（面板 :%d）\n", unitPath, uiPort)
	return nil
}

// ── ui ───────────────────────────────────────────────────────────

func cmdUI(args []string) error {
	fs := flag.NewFlagSet("ui", flag.ExitOnError)
	listen := fs.String("listen", "", "监听地址（默认 :$UI_PORT 或 :31000；如 :31000 或 127.0.0.1:31000）")
	gql := fs.String("gql", "", "节点 GraphQL URL（默认 http://127.0.0.1:$GQL_PORT/gql）")
	rpc := fs.String("rpc", "", "CometBFT RPC URL（默认 http://127.0.0.1:$RPC_PORT）")
	pccsURL := fs.String("pccs-url", "", "PCCS 探测 URL（默认 .env PCCS_URL；compose 网络别名自动改写为 127.0.0.1）")
	agentStatsURL := fs.String("agent-stats-url", "", "Agent 统计 URL（默认 http://127.0.0.1:$AGENT_STATS_PORT/stats）")
	logToken := fs.String("log-token", "", "tee-node /api/logs 的 X-Log-Token（默认 .env LOG_API_TOKEN）")
	genesisURL := fs.String("genesis-url", "", "GENESIS_URL（默认 .env）")
	dataDir := fs.String("data-dir", "", "节点数据目录（磁盘统计/genesis 导入；默认 .env DATA_DIR 解析为绝对路径）")
	composeDir := fs.String("compose-dir", "", "compose 项目目录（一键接入用；默认 stack 目录）")
	fs.Parse(args)

	cfg, err := resolveUIConfig(resolveStackDir(""), uiOverrides{
		GQL: *gql, RPC: *rpc, PCCSURL: *pccsURL, AgentStatsURL: *agentStatsURL, LogToken: *logToken,
		GenesisURL: *genesisURL, DataDir: *dataDir, ComposeDir: *composeDir,
	})
	if err != nil {
		return err
	}
	if *listen != "" {
		cfg.ListenAddr = *listen
	}
	fmt.Printf("tee-node-loader ui (serve) — listen=%s gql=%s rpc=%s pccs=%q data=%s\n",
		cfg.ListenAddr, cfg.NodeGQLURL, cfg.NodeRPCURL, cfg.PCCSURL, cfg.DataDir)
	return ui.Run(cfg)
}

// ── init / prereqs ───────────────────────────────────────────────

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	dir := fs.String("dir", ".", "stack 目录")
	force := fs.Bool("force", false, "已初始化时仍强制重新导入并 up")
	genesisURL := fs.String("genesis-url", "", "GENESIS_URL（覆盖 .env）")
	fs.Parse(args)

	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	env := prereq.ReadEnv(absDir)
	get := func(k, def string) string {
		if env != nil {
			if v := strings.TrimSpace(env[k]); v != "" {
				return v
			}
		}
		return def
	}
	dataDir := get("DATA_DIR", ".")
	if !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(absDir, dataDir)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	res := nodeinit.Run(ctx, nodeinit.Opts{
		DataDir:    dataDir,
		ComposeDir: absDir,
		GenesisURL: firstNonEmpty(*genesisURL, get("GENESIS_URL", "")),
		Force:      *force,
	})
	printInitResult(res)
	if !res.OK {
		return fmt.Errorf("初始化未完全成功（见上方步骤）")
	}
	// 记录 stack 目录：gui/serve 下次启动直接复用
	if serr := stackstate.Save(absDir); serr != nil {
		fmt.Printf("! 记录 stack 目录失败: %v\n", serr)
	}
	return nil
}

// ── account-init ────────────────────────────────────────────────

// cmdAccountInit 初始化节点账户（向导第二阶段的 CLI 入口）：提取 TEE 密封身份、
// 展示中继链账户供充值；主链连接未成功时停止容器避免崩溃循环空转。
func cmdAccountInit(args []string) error {
	fs := flag.NewFlagSet("account-init", flag.ExitOnError)
	dir := fs.String("dir", "", "stack 目录（缺省：上次记录的目录，其次当前目录）")
	fs.Parse(args)

	absDir, err := filepath.Abs(resolveStackDir(*dir))
	if err != nil {
		return err
	}
	env := prereq.ReadEnv(absDir)
	get := func(k, def string) string {
		if env != nil {
			if v := strings.TrimSpace(env[k]); v != "" {
				return v
			}
		}
		return def
	}
	dataDir := get("DATA_DIR", ".")
	if !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(absDir, dataDir)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	res := nodeinit.AccountBootstrap(ctx, nodeinit.Opts{DataDir: dataDir, ComposeDir: absDir})

	fmt.Println("== 初始化节点账户 ==")
	for _, st := range res.Steps {
		mark := "✓"
		if !st.OK {
			mark = "✗"
		}
		fmt.Printf("  [%s] %s\n", mark, st.Name)
		if st.Detail != "" {
			fmt.Printf("      %s\n", strings.ReplaceAll(st.Detail, "\n", "\n      "))
		}
	}
	if res.Info != nil {
		i := res.Info
		fmt.Printf(`
  中继链账户（Ed25519 · 充值到此）: %s
  验证者地址                     : %s
  ETH 地址                       : %s
  链环境 / 中继链                : %s %s
`, i.Ed25519, i.Validator, i.ETH, i.ChainEnv, i.NetworkLabel)
	}
	if res.Hint != "" {
		fmt.Printf("\n→ %s\n", res.Hint)
	}
	if !res.OK {
		return fmt.Errorf("初始化节点账户未完全成功（见上方步骤）")
	}
	// 记录 stack 目录：gui/serve 下次启动直接复用
	if serr := stackstate.Save(absDir); serr != nil {
		fmt.Printf("! 记录 stack 目录失败: %v\n", serr)
	}
	return nil
}

func cmdPrereqs(args []string) error {
	fs := flag.NewFlagSet("prereqs", flag.ExitOnError)
	dir := fs.String("dir", ".", "stack 目录")
	simulation := fs.Bool("simulation", false, "按模拟模式检查（SGX 设备缺失降级为 WARN）")
	uiPort := fs.Int("ui-port", 31000, "额外检查的 UI 端口")
	fs.Parse(args)

	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	report := prereq.Run(prereq.Opts{Dir: absDir, Simulation: *simulation, ExtraPorts: []int{*uiPort}})
	printReport(report)
	if report.Fails > 0 {
		return fmt.Errorf("前置检查 %d 项 FAIL", report.Fails)
	}
	return nil
}

// ── compose 直通 ─────────────────────────────────────────────────

func composeArgs(dir string, extra []string) []string {
	base := []string{"compose", "--project-directory", dir, "-f", filepath.Join(dir, "docker-compose.yml"), "--env-file", filepath.Join(dir, ".env")}
	return append(base, extra...)
}

func composeUp(dir string) error {
	if !fileExists(filepath.Join(dir, "docker-compose.yml")) {
		return fmt.Errorf("%s 下没有 docker-compose.yml（先执行 install）", dir)
	}
	cmd := exec.Command("docker", composeArgs(dir, []string{"up", "-d"})...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	return cmd.Run()
}

func cmdCompose(name string, args []string) error {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	dir := fs.String("dir", ".", "stack 目录")
	fs.Parse(args)
	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	if !fileExists(filepath.Join(absDir, "docker-compose.yml")) {
		return fmt.Errorf("%s 下没有 docker-compose.yml（先执行 install）", absDir)
	}
	rest := fs.Args()
	cmd := exec.Command("docker", composeArgs(absDir, append([]string{name}, rest...))...)
	cmd.Dir = absDir
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	return cmd.Run()
}

func cmdLogs(args []string) error {
	fs := flag.NewFlagSet("logs", flag.ExitOnError)
	dir := fs.String("dir", ".", "stack 目录")
	tail := fs.Int("tail", 200, "最近 N 行")
	follow := fs.Bool("f", false, "持续跟随")
	fs.Parse(args)
	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	if !fileExists(filepath.Join(absDir, "docker-compose.yml")) {
		return fmt.Errorf("%s 下没有 docker-compose.yml（先执行 install）", absDir)
	}
	extra := []string{"logs", "--tail", strconv.Itoa(*tail)}
	if *follow {
		extra = append(extra, "-f")
	}
	extra = append(extra, fs.Args()...) // 可指定服务名（默认 tee-node）
	cmd := exec.Command("docker", composeArgs(absDir, extra)...)
	cmd.Dir = absDir
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	return cmd.Run()
}

// ── 输出与工具 ───────────────────────────────────────────────────

func printReport(r *prereq.Report) {
	fmt.Println("== 前置检查 ==")
	for _, it := range r.Items {
		fmt.Printf("  [%s] %s\n", it.Level, it.Msg)
	}
	if r.Fails == 0 && r.Warnings > 0 {
		fmt.Printf("  → 通过（%d 项 WARN）\n", r.Warnings)
	} else if r.Fails == 0 {
		fmt.Println("  → 全部通过")
	}
}

func printInitResult(res nodeinit.Result) {
	for _, s := range res.Steps {
		mark := "✗"
		if s.OK {
			mark = "✓"
		}
		fmt.Printf("  %s %s", mark, s.Name)
		if s.Detail != "" {
			fmt.Printf(" — %s", s.Detail)
		}
		fmt.Println()
	}
	if res.Hint != "" {
		fmt.Println("  →", res.Hint)
	}
}

func setEnvLine(content, key, value string) string {
	if value == "" {
		return content
	}
	return setEnvLineAlways(content, key, value)
}

func setEnvLineAlways(content, key, value string) string {
	lines := strings.Split(content, "\n")
	for i, ln := range lines {
		if strings.HasPrefix(ln, key+"=") {
			lines[i] = key + "=" + value
			return strings.Join(lines, "\n")
		}
	}
	return content + fmt.Sprintf("\n%s=%s\n", key, value)
}

func boolEnv(b bool) string {
	if b {
		return "1"
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
