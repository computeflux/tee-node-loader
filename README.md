# tee-node-loader

**一个二进制，部署并监控一个 TEE 服务节点。** 单文件交付、双运行模式：

- **GUI 桌面应用（Wails v3）**：双击/无参数启动，系统 WebView 窗口内嵌同一套监控面板（安装向导 + 一键接入 + 实时状态），面向桌面用户，可进一步打包成 deb/AppImage 等安装包
- **serve 无头模式**：`tee-node-loader serve` HTTP 面板（`:31000`，stack 目录由当前目录的 state/.env 解析），面向无图形环境的 SGX 服务器

两种模式共享同一套 API/前端/初始化逻辑（GUI 的 `/api/*` 由 wails 资产服务器中间件路由到与 serve 相同的 Handler），行为完全一致。用户无需克隆仓库、无需附带任何配置文件——compose 模板与配置模板都内嵌在二进制里（go:embed）：

```bash
./tee-node-loader install --dir ~/node-stack     # 写配置 → 前置检查 → docker compose up -d
./tee-node-loader                                 # GUI 桌面应用（或 serve 模式 + 浏览器打开 http://<host>:31000）
./tee-node-loader init --dir ~/node-stack        # （或点面板按钮）genesis 导入 + 启动 tee-node
```

栈内服务：**tee-node**（TEE 子网节点，SGX 设备透传）、**PCCS**（compose profile，默认启用）、**agent**（公网接入 nodeproxy sidecar，profile 可选）。监控 UI 以宿主进程运行（`loader ui`），聚合 Docker API / GraphQL / CometBFT RPC 数据。

```
                     ┌───────────────────────────── 宿主（Intel SGX DCAP）─────────────────────────────┐
 公网客户端 ─► VPS nodeproxy server ◄─QUIC/TCP 隧道─ agent(可选) ─► tee-node :30152 (GQL /gql, /api/logs) │
                     │                                          │ :30151 RPC · :30150 P2P · :19000 tunnel│
                     │  pccs(profile) :8081 ── SGX provisioning 缓存                                     │
                     │  loader ui（宿主进程）:31000 ── Docker API + GraphQL + RPC 聚合监控 / 一键接入      │
                     └──────────────────────────────────────────────────────────────────────────────────┘
```

## 功能

- **一键安装**：`install` 写出 `docker-compose.yml` + `.env`（内嵌模板，flags 覆盖）→ 前置检查（docker/compose、SGX 设备、端口、数据目录）→ `compose up -d`；可选 `--systemd` 把面板常驻化
- **监控 UI**（`loader ui`，`:31000`）：
  - 节点状态：容器运行/时长、同步状态（catching_up）、peer 数、网络名
  - 区块状态：最新高度/出块时间、总交易/地址数、validators、最近区块（GraphQL `chain_overview`）
  - 硬盘使用：数据盘 statfs + Docker `/system/df`（镜像层/容器/卷）
  - CPU 使用：每容器 CPU% + 内存（Docker Engine API stats）
  - PCCS 状态：可达性 + 延迟探测（`PCCS_URL`，支持指向宿主已有 PCCS）
  - 节点日志：直读 tee-node 容器 Docker 日志（不依赖 LOG_API_TOKEN；容器停止/崩溃后仍可查历史）
- **首次运行初始化向导**：stack 目录缺 `docker-compose.yml`/`.env` 时，面板与 GUI 启动后进入向导页（loading → 表单）：选目录、链环境（CHAIN_ENV，默认 main）、宿主端口（被占用/重复时自动向下顺延到下一个空闲端口；面板 UI 端口不可设置，按当前监听端口写入 .env）→ 从二进制内嵌模板生成 `docker-compose.yml` + `.env`（agent 的 NP_NODE_ID/NP_LOCAL_TARGET/NP_FORWARD_TARGETS 不预置，compose `${VAR:-默认}` 兜底），并按环境把内嵌 genesis（`genesis/<env>.json`）**直接写入节点运行目录** `<DATA_DIR>/token_chain_data/config/genesis.json`。**选定目录即节点数据根目录**：模板默认 `DATA_DIR=.`，token_chain_data 直接位于其下（与 tee-node cache/node0 扁平布局一致，不再套 data 层），与容器挂载路径一一对应、无需中转导入→ 完成后服务端就地切换目标目录，监控数据一律读自运行中的本地 tee-node（GraphQL/RPC）
- **节点启动**：初始化向导第三阶段「运行节点」= `loader init`（控制台不再提供接入按钮）= 导入 genesis/配置（`data/import/` 或 `GENESIS_URL`；向导生成的已直接位于运行目录，自动跳过导入）→ 补齐运行默认文件（只补缺不覆盖：`config/config.toml`——tee-node 不读、供 v2 目录一致性与宿主 cometbft CLI 调试；`data/priv_validator_state.json` + `data/` 目录——节点签名状态的持久化位置，对齐 v2 布局）→ `compose up -d tee-node` → 轮询 peers/同步状态判定「已接入」，幂等可重复执行
- **compose 直通**：`up / down / restart / ps / logs` 子命令；写出的 stack 目录也支持手动 `docker compose` 操作
- **GUI 桌面模式**（Wails v3）：单实例锁、窗口内嵌面板；Linux 需 GTK4 + WebKitGTK 6.0 运行时（见下）

## 前置条件

| 项 | 要求 |
|---|---|
| 硬件 | Intel SGX（DCAP 驱动 + `/dev/sgx_enclave`/`sgx_provision`）；无 SGX 只能 `--simulation` 模拟（见 FAQ） |
| 软件 | Docker ≥ 20.10（含 compose v2）、curl |
| 镜像 | `wetee/tee-provider:<tag>` 可从 registry 拉取（tee-node 仓库 `hack/build.sh` 构建推送）；默认钉扎 `2026-12-31-19_37`（`.env` 的 `TEE_NODE_TAG` / `install --tag` 可覆盖） |
| genesis | 二进制按环境内嵌（`genesis/main.json` / `genesis/test.json`，向导选择 CHAIN_ENV 生成；main 为默认环境——chain_id `computeflux-main`，3 validators + runtime.wasm + sudo）；也可用运营方文件（`data/import/`）或 `GENESIS_URL` 覆盖。⚠️ 内嵌 genesis 的 validators 目前是 cometbft init 密钥（占位）：TEE 节点首次启动会在 enclave 内随机生成真实签名密钥并打印到日志（PrintValidatorForGenesis），不一致则不出块——首启后需按日志重写 validators（三节点字节一致）再重启，详见 tee-node docs/init_chain.md |

跑 `./tee-node-loader prereqs --dir <stack目录>` 可随时体检。

## UI（复用 token-client 设计系统）

前端是从 [Query-Web3/token-client](../../../Query-Web3/token-client) 移植的 React 18 + Vite 6 + TS + Tailwind 4 工程，保留其 shadcn/Radix 组件库、主题体系（多 palette + 深浅色）、i18next（中/英）、无边框窗口拖拽区（透明 AppHeader + macOS TrafficLights，浏览器模式自动隐藏窗口按钮）与侧栏动态测宽；业务层替换为 loader 自己的页面（启动时先探测初始化状态：未初始化 → 全屏向导，已初始化 → 控制台）：

| 页面 | 内容 |
|---|---|
| 初始化向导 Setup | 首次运行且 stack 目录未初始化时进入：选目录/环境/端口 → POST /api/setup 从二进制生成 genesis/compose/.env（分步结果展示）→ 账户初始化（充值门控）→ 运行节点 → 进入控制台 |
| 节点监控 Dashboard | StatCard 状态行（节点/高度/Peers/磁盘）+ 区块交易数柱状图（每块 tx 数；后端 blockLimit=30 初始窗口，客户端跨轮询累积最近 120 块）+ 资源使用（每容器 CPU・内存 + 数据盘 + Docker 磁盘）+ PCCS・Agent，5s 轮询 |
| 链上操作 Subnet | owner 账户（.env OWNER_SEED）直接签名提交 Subnet 合约业务操作（secret 注册/更新/质押/解冻/注销；validator 加入/移出仅 gov，不提供），状态经 contractDryRun 读取 |
| 接入 Agent | 公网接入 sidecar（profile=agent）：容器启停（compose up/stop agent）+ 隧道状态（连接/信道 QUIC\TCP/服务端/会话时长/累计注册）+ 流量（累计与实时速率、活跃/累计连接、请求数、端口转发上下行），5s 轮询；统计拉自 agent 容器 /stats 端点（NP_STATS_ADDR） |
| 节点日志 | 直读 tee-node 容器 Docker 日志（stdout+stderr，容器停止后仍可查）+ 时间窗口 + 30s 自动刷新 |

前端不走 wails bindings，统一 `fetch('/api/*')`——因此 **GUI 与 serve（浏览器）模式共用同一套页面与 API**；serve 模式下窗口控制按钮/原生 resize 自动降级隐藏。删除了 token-client 特有的页面/上下文（Models、Auth、SmartRouting 等）与 TrafficChart（依赖其 bindings）。

## 从源码构建

```bash
sudo apt install libgtk-4-dev libwebkitgtk-6.0-dev   # Ubuntu/Debian：Wails Linux 构建依赖（CGO）
bash scripts/build.sh          # npm install → vite build → go build → bin/tee-node-loader
bash scripts/dev-server.sh     # 开发面板：serve 模式 + 监听变更自动重建重启（http://127.0.0.1:31000）
```

开发调试用 `scripts/dev-server.sh`（参照 token-client `hack/dev-server.sh` 模式，去掉了 bindings 生成环节）：默认监听 Go 源码、内嵌资产（docker-compose.yml/.env.example）与前端源码变更，自动 vite+go 重建并重启；`--no-watch` 单次运行、`--no-frontend` 复用已有 dist。stack 目录由 config 决定：当前目录的 `tee-node-loader-state.json`（或环境变量 `TEE_NODE_LOADER_STATE` 指定路径），无状态时在启动目录就地初始化；联调真实 stack 就从该目录启动。面板默认监听 0.0.0.0:31000（含 docker 控制能力，公网/不受信网络暴露请自行加防火墙或反代认证；`--host 127.0.0.1` 可收回环）。

- 需要 Node 18+（npm）与 Go ≥ 1.26；`scripts/build.sh` 串联全部步骤（前端 dist 被 `go:embed all:frontend/dist` 内嵌，**必须先于 go build**，直接 `go build` 会因 embed 无匹配文件报错）。
- GUI **运行**时需桌面环境（X11/Wayland）+ WebKitGTK 运行时（`libgtk-4-1`、`libwebkitgtk-6.0-4`；主流桌面发行版一般已预装）。无头服务器直接用 `serve` 模式，不需要这些库。
- Windows/macOS 原生支持 Wails，交叉打包可参考 token-client 的 wails3/docker 方案。
- 产物单文件拷到目标机就能用；stack 配置由 `install` 生成。

## install 常用 flags

| flag | 说明 |
|---|---|
| `--dir DIR` | stack 目录（默认当前目录）；compose/.env/data/ 都在此下 |
| `--tag TAG` / `--chain-env ENV` | 写入 .env 的 TEE_NODE_TAG / CHAIN_ENV（local/test/main） |
| `--genesis-url URL` | genesis.json 下载地址（亦可事后放 `data/import/`） |
| `--with-agent` / `--no-pccs` | profiles 调整（默认 pccs 启用、agent 不启用） |
| `--simulation` | 模拟模式：置 `OE_SIMULATION=1` 并**自动移除 compose 的 SGX devices 段** |
| `--systemd` | 写 `/etc/systemd/system/tee-node-loader-ui.service` 并启动（需 root；非 root 时打印手动安装指引） |
| `--no-start` | 只写配置 + 前置检查，不拉容器 |
| `--force` | 覆盖已存在的 docker-compose.yml / .env |

## 服务与端口（宿主侧映射可在 .env 改）

| 服务 | profile | 容器名 | 宿主端口 |
|---|---|---|---|
| tee-node | 默认 | `tee-node-loader` | 30150 P2P / 30151 RPC / 30152 GQL / 19000 local_tunnel |
| pccs | `pccs`（.env 默认开） | `tee-node-loader-pccs` | 8081 |
| agent | `agent`（可选） | `tee-node-loader-agent` | —（仅出站隧道）；统计端点回环发布 `127.0.0.1:${AGENT_STATS_PORT:-9601}` |
| 监控 UI | —（GUI 窗口或 serve 宿主进程，非容器） | — | serve 模式 31000（`--listen`/`UI_PORT` 可改）；GUI 不监听对外端口 |

## GUI 桌面模式

```bash
./tee-node-loader                          # 无参数 = GUI（stack 目录由当前目录 state/.env 解析；找不到 .env 也能起，面板会提示）
cd ~/node-stack && ./tee-node-loader gui   # 从 stack 目录启动（读其 .env 取地址/token 默认值）
```

- 面板全部能力（监控卡片、一键接入、日志）与 serve 模式完全一致——同一份前端 + 同一份 API Handler；GUI 的 `/api/*` 请求由 wails 资产服务器中间件接管，其余静态资源直接由内嵌 `web/` 提供
- 单实例锁（`compute-flux-tee-node-loader`），重复启动不会开第二个窗口
- 数据源 flags 与 serve 相同：`--gql/--rpc/--pccs-url/--log-token/--genesis-url/--data-dir/--compose-dir`

## 节点初始化（向导 / CLI）

1. genesis 来源：① 初始化向导按 CHAIN_ENV 从二进制内嵌模板直写 `<DATA_DIR>/token_chain_data/config/genesis.json`（首次运行自动生成，已就位则跳过导入）；② 运营方提供的 `genesis.json` / `config.toml` / `node_key.json` 等放入 `<DATA_DIR>/import/`（默认即 stack 目录下的 `import/`）；③ `.env` 设 `GENESIS_URL` 下载地址
2. `./tee-node-loader init --dir <stack>`（或向导第三阶段「运行节点」按钮，同一 /api/init 逻辑）：导入配置 → `compose up -d tee-node` → 汇报 RPC 状态
3. UI 自动轮询：RPC 可达 +（peers > 0 或同步完成）→ 显示「已接入网络」

**边界**：只覆盖「把节点跑起来并组网探测」。完整入网通常还需运营方配合——主链 Subnet 合约注册 boot nodes、genesis validators 收集、首次 DKG 共识（见 [tee-node docs/init_chain.md](../tee-node/docs/init_chain.md)）。长期「运行中但暂无 peer」按该流程排查。

## PCCS

默认使用运营方发布镜像 **`wetee/pccs:250718`**（`.env` 的 `PCCS_IMAGE` 可换为宿主已有 PCCS 或自建镜像）。Docker Hub 没有 Intel 官方 PCCS 镜像；若基于 Intel PCCS 源码自建替换，生产使用前请自行验证。

### PCCS 地址注入（QCNL，两种场景）

EGo/Intel DCAP 的 QCNL 只认固定文件 `/etc/sgx_default_qcnl.conf`（无环境变量覆盖机制），而 ego 基础镜像烘焙的 `pccs_url` 指向 k8s 集群内部地址，普通环境无法解析。本方案按场景注入：

| 场景 | 机制 | 配置 |
|---|---|---|
| ① 栈内 tee-node（compose 内部网络） | tee-node 镜像入口（[tee-node/hack/docker-entrypoint.sh](../tee-node/hack/docker-entrypoint.sh)）启动时按 `PCCS_URL` 环境变量重写容器内 `/etc/sgx_default_qcnl.conf`；compose 默认注入 `https://pccs:8081/sgx/certification/v4/`（本栈 pccs 服务的网络别名），**零配置**。⚠️ `wetee/pccs` 在 8081 提供 **TLS（自签证书）**，故用 https，QCNL 的 `use_secure_cert` 保持 `false` | 外部/宿主已有 PCCS 时：`.env` 设 `PCCS_NODE_URL=<容器内可达地址>`（如 `https://host.docker.internal:8081/sgx/certification/v4/`，compose 已加 `host.docker.internal:host-gateway`；scheme 视对方是否启用 TLS） |
| ② 裸机多节点共享一个 PCCS（本机域名） | [tee-node/hack/pccs-host-config.sh](../tee-node/hack/pccs-host-config.sh) 改写宿主 `/etc/sgx_default_qcnl.conf`（自动备份，`--show`/`--restore`），同机所有 `ego run` 节点进程生效 | 指向本机可解析域名（`/etc/hosts` 条目或局域网 DNS），如 `https://pccs.my.lan:8081/sgx/certification/v4/` |

`.env` 中两个 PCCS 变量的分工：
- **`PCCS_URL`** — 宿主侧面板探测地址（Dashboard 可达性/延迟，默认 `https://127.0.0.1:8081/sgx/certification/v4/`）；compose 网络别名 `pccs` 会被 loader 自动改写为 `127.0.0.1:PCCS_PORT`；探测客户端跳过自签证书校验（仅测可达性，不承担安全验证）；
- **`PCCS_NODE_URL`** — 容器内 QCNL 注入地址（默认即 compose 别名，通常不用设）。

宿主已有 PCCS 时：`install --no-pccs`（不起容器），`.env` 的 `PCCS_URL` 指向它（如 `https://127.0.0.1:8081/sgx/certification/v4/`）供 UI 监控；同时设 `PCCS_NODE_URL` 为容器内可达地址，让 tee-node 的 QCNL 也能取证书。

⚠️ **镜像与模板更新**：入口机制需要含 `hack/docker-entrypoint.sh` 的 tee-node 镜像（跑 `tee-node/hack/build.sh` 产新 tag，更新 `.env` 的 `TEE_NODE_TAG`）；旧镜像会忽略 `PCCS_URL`。compose/.env 模板改动对**已存在的 stack 目录**不自动生效——用 `install --force` 重写，或手动把本仓库根 `docker-compose.yml` 同步过去。

## agent 镜像（公网接入，可选）

`AGENT_IMAGE`（默认 `wetee/proxy-agent:latest`）由运营方用 [tee-node/tools/proxy](../tee-node/tools/proxy) 的 **`Dockerfile`** 构建（多阶段：golang:1.26-alpine 编译静态二进制 → alpine:3.20 + ca-certificates，非 root `agent` 用户运行，**约 17MB**）：

```bash
cd apps/tee-node/tools/proxy
./build-agent-image.sh          # wetee/proxy-agent:<日期 tag> + latest；--push 推送 registry
```

镜像内置**统计端点**：compose 已注入 `NP_STATS_ADDR=:9601`（宿主侧仅以回环发布 `127.0.0.1:${AGENT_STATS_PORT:-9601}`），`GET /stats` 返回隧道状态/连接数/流量字节 JSON——面板侧边栏「接入 Agent」页据此展示转发监控并启停容器。裸机独立部署 agent 时按需设 `NP_STATS_ADDR=127.0.0.1:9601`（空 = 关闭，零暴露）。

部署：证书放 `<stack>/data/agent-certs/`（`ca.pem`、`agent-<NP_NODE_ID>.pem`、`agent-<NP_NODE_ID>.key`，与 nodeproxy CA 体系一致），`.env` 设 `NP_SERVER_URLS`（如 `quic://<VPS>:7000,<VPS>:7000` = UDP 为主 TCP 兜底）与 `NP_NODE_ID`，然后 `COMPOSE_PROFILES=pccs,agent docker compose up -d agent`（或重装时 `install --with-agent --force`）。

## 构建与发布（GitHub Actions）

本地构建：`bash scripts/build.sh [--version vX.Y.Z]` → `bin/tee-node-loader`（GUI 与 serve 双模式同一文件；Linux 需 CGO + GTK4/WebKitGTK 开发库）。

CI 自动构建（**仅 Linux**——本程序只在 Linux/Ubuntu 使用），push `v*` tag 触发：

```bash
./scripts/bump_version.sh            # 推荐：patch/minor/major/X.Y.Z → 更新 scripts/.version + commit + tag + push 一条命令完成
# 等价手动方式：git tag vX.Y.Z && git push origin vX.Y.Z
# 或 Actions → Release → Run workflow 手动触发（版本回落 scripts/.version）
```

版本号优先级：tag（`vX.Y.Z`）> `scripts/.version` > git describe；`bump_version.sh` 把递增结果写回 `scripts/.version` 并随 tag 一起提交，本地 `build.sh` / CI 无 tag 时读它。

`.github/workflows/release.yml` 构建 **linux amd64（x86_64）** 并自动发布 GitHub Release：

| 资产 | 说明 |
|---|---|
| `tee-node-loader-linux-amd64` | 服务端二进制（无头服务：`./tee-node-loader-linux-amd64 serve --listen 0.0.0.0:31000`；常驻可 `install --systemd`） |
| `tee-node-loader_<ver>_amd64.deb` | Ubuntu 安装包（`sudo apt install ./xxx.deb`，带桌面入口「Computeflux Minter」） |
| `SHA256SUMS` | 发布时由 scripts/publish_release.sh 对全部资产重算 |

⚠️ deb 的 `Depends: libgtk-4-1, libwebkitgtk-6.0-4`：GUI 与 serve 同一二进制、都链接 GTK/WebKit（wails v3），**裸服务器跑 serve 也需这两个运行库**（deb 安装会自动拉取；直接拷二进制则需自行 apt install）。

相关脚本：`scripts/bump_version.sh [patch|minor|major|X.Y.Z] [--dry-run]`（版本递增 + commit/tag/push）、`scripts/package_deb.sh <二进制> <版本> <输出目录> [架构]`（dpkg-deb 打包）、`scripts/publish_release.sh <assets> <tag> <owner/repo> <token>`（纯 curl REST API 发布，幂等上传）。

## 安全说明

- **UI 默认监听所有网卡的 `:31000`**：仅暴露给可信内网；必须公网访问时前置反向代理加认证或防火墙限源（可用 `--listen 127.0.0.1:31000` 只绑回环）。UI 进程与安装用户同权限（需读 docker.sock、执行 docker compose）——等价宿主该用户的 docker 权限，不要给不可信用户。
- `LOG_API_TOKEN`：仅控制 tee-node 自身的 /api/logs 端点（UI 日志面板已直读 Docker 容器日志，不再依赖它）；留空 = 端点关闭（零暴露）。
- `.env` 与 `data/`（genesis、节点密钥、agent 私钥）已 gitignore，**严禁提交**。
- 早期版本的「UI 容器挂 docker.sock（rw）」方案已移除——面板改宿主进程后不再有容器逃逸面。

## FAQ

**无 SGX 硬件的机器能跑吗？**
`./tee-node-loader install --simulation ...`：自动置 `OE_SIMULATION=1` 并移除 compose 的 devices 段。模拟节点**不能**作为生产验证者使用。

**端口冲突？**
改 `.env` 的 `P2P_PORT/RPC_PORT/GQL_PORT/LOCAL_TUNNEL_PORT`（只影响宿主映射，容器内固定 30150-30152）后 `loader up --dir <stack>`；UI 端口用 `--listen :PORT` 或 `.env UI_PORT`。

**镜像拉不下来？**
`TEE_NODE_TAG` 必须是运营方已推送的 tag（tee-node `hack/.version` / `hack/build.sh`）；私有 registry 先 `docker login`。

**重置节点数据？**
`loader down --dir <stack>` 后 `rm -rf <stack>/token_chain_data`（DATA_DIR 默认 `.`；自定义时按 DATA_DIR 解析）（⚠️ 销毁链数据与 enclave 密封密钥，不可恢复），再重新 `init`。

**UI 显示「运行中但暂无 peer」？**
进程正常但未组网：检查主链注册 / boot peers / persistent_peers（tee-node `hack/node-v2-deploy-docker.sh` 头注释与 `docs/init_chain.md`）。

## 仓库结构

```
tee-node-loader/
├── main.go                    # CLI：install/ui(serve)/init/prereqs/up/down/restart/ps/logs/version；无参数=GUI
├── gui.go                     # Wails v3 GUI 入口（资产服务器中间件把 /api/* 路由到内部 ui 包）
├── docker-compose.yml         # 内嵌模板（install 写出；亦可独立使用）
├── .env.example               # 内嵌配置模板（同上）
├── scripts/build.sh           # 一键构建：npm → vite → go build → bin/tee-node-loader
├── frontend/                  # React + Vite + TS + Tailwind 4（移植自 token-client，见上「UI」节）
│   ├── src/pages/             # Dashboard / NodeLogs
│   ├── src/components/        # Layout/Sidebar/AppHeader/Logo/TrafficLights + ui/（shadcn 组件库，原样复用）
│   └── src/{api.ts,i18n,contexts}
└── internal/
    ├── ui/                    # 面板 API 服务端（/api/overview|init|logs；静态资源由宿主注入）
    ├── nodeinit/              # 一键接入逻辑（CLI init 与 UI /api/init 共用）
    └── prereq/                # 前置检查（docker/compose、SGX 设备、端口、数据目录）
```
