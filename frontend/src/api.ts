// /api/* HTTP 客户端——GUI（wails 资产服务器中间件）与 serve 模式（http.Server）
// 共用同一套后端路由，前端只依赖相对路径 fetch。类型与 Go 侧 JSON 标签一一对应。

export interface PartError {
  ok: boolean;
  error?: string;
}

export interface ContainerStatus extends PartError {
  found: boolean;
  running: boolean;
  state?: string;
  status?: string;
  image?: string;
  started_at?: string;
  uptime?: string;
}

export interface BlockRow {
  height: number;
  time: string;
  num_txs: number;
}

export interface ChainInfo extends PartError {
  latest_height: number;
  latest_time?: string;
  total_txs: number;
  total_addresses: number;
  validators?: string[];
  blocks?: BlockRow[];
}

export interface SyncInfo extends PartError {
  latest_block_height?: string;
  catching_up: boolean;
  network?: string;
  moniker?: string;
  peers: number;
}

export interface ContainerStats {
  name: string; // 展示名（去栈前缀：node/pccs/agent）
  container_name: string; // 真实 docker 容器名（每容器重启/停止/启动用）
  state: string; // running / exited / created…（仅 running 有资源统计；停止的也列出供「启动」）
  cpu_pct: number;
  mem_usage: number;
  mem_limit: number;
}

export interface DiskUsage {
  path: string;
  total: number;
  used: number;
  avail: number;
  percent: number;
}

export interface DockerDF {
  layers_size: number;
  image_count: number;
  container_count: number;
  volume_count: number;
  volume_used_bytes: number;
}

export interface Probe {
  configured: boolean;
  reachable: boolean;
  status_code?: number;
  latency_ms?: number;
  error?: string;
}

export interface Overview {
  now: string;
  node: ContainerStatus;
  chain: ChainInfo;
  sync: SyncInfo;
  joined: boolean;
  joined_text: string;
  stats: ContainerStats[] | null;
  data_disk?: DiskUsage;
  docker_df?: DockerDF;
  docker_error?: string;
  pccs_url?: string;
  pccs: Probe;
  agent: ContainerStatus;

  initialized: boolean;
  version: string;
}

export interface InitStep {
  name: string;
  detail?: string;
  ok: boolean;
}

export interface InitResult {
  ok: boolean;
  steps: InitStep[];
  hint?: string;
}

// ── 设置（端口配置）─────────────────────────────────────────────────

/** 节点栈宿主端口（GET 响应与 POST 请求体同构；均为 .env 映射键）。 */
export interface PortSettings {
  p2p: number;
  rpc: number;
  gql: number;
  local_tunnel: number;
  pccs: number;
  ui: number; // 面板端口：仅下次启动生效（当前进程已监听）
}

export interface SettingsResult {
  ok: boolean;
  error?: string;
  detail?: string; // 保存结果说明（compose 输出摘要）
  ports?: PortSettings;
  env_path?: string;
  current_listen?: string; // 面板当前实际监听地址（如 :31000）
}

/** 单容器操作结果（POST /api/restart|/api/stop|/api/start?name=；只允许 running 的栈内容器）。 */
export interface ContainerOpResult {
  ok: boolean;
  error?: string;
  name?: string; // 已成功操作的容器名
}

// ── 基础环境检查（UI 启动门控：docker compose / SGX 硬件）──

export interface EnvCheckItem {
  name: string;
  ok: boolean;
  detail?: string;
}

export interface EnvCheckResult {
  ok: boolean;
  items: EnvCheckItem[];
}

// ── 初始化向导（未初始化时的首个流程）──

export interface SetupEnvInfo {
  key: string;
  available: boolean; // 二进制已内嵌该环境的 genesis/<key>.json
}

// 面板 UI 端口不可设置（后端按当前监听端口写入 .env），故不在列表中
export interface SetupPorts {
  p2p: number;
  rpc: number;
  gql: number;
  local_tunnel: number;
  pccs: number;
}

export interface SetupStatus {
  needs_setup: boolean;
  identity_ready: boolean; // 节点身份密钥已生成（TEE sealed；引导运行过容器）
  node_started: boolean; // tee-node 容器已创建过（compose up 执行过）；未完成第三阶段前刷新仍回向导
  default_dir: string;
  default_env: string; // main 优先（其 genesis 已内嵌时），否则第一个可用环境
  envs: SetupEnvInfo[];
  ports: SetupPorts;
}

/** 节点身份信息（account-init 返回；tee-node 账户模式生成/加载的 TEE 密封身份）。 */
export interface AccountInfo {
  ed25519: string; // 中继链账户 SS58（充值到此）
  validator?: string; // 子网验证者地址
  eth?: string;
  bls?: string;
  chain_env?: string;
  network_label?: string; // 中继链显示名（充值目标）
}

export interface AccountResult {
  ok: boolean;
  steps: InitStep[];
  info?: AccountInfo;
  hint?: string;
}

/** 中继链余额检测结果（/api/relay-balance，查询 System::Account free）。 */
export interface RelayBalance {
  ok: boolean;
  error?: string;
  balance_raw?: string; // 原始 U128（十进制字符串）；"0" = 尚未收款
  balance_formatted?: string; // 按代币精度换算的展示值
  network?: string; // 中继链显示名
  decimals?: number;
  sufficient?: boolean; // 是否达到 .env RELAY_MIN_BALANCE 门槛（未设门槛恒 true）
  min_formatted?: string; // 门槛展示值（未设门槛时缺省）
}

// ── 链上操作（Subnet 合约，loader 用 owner 账户签名）──

/** 本节点链上记录（按 validator_id 匹配）。 */
export interface SubnetNodeRecord {
  registered: boolean; // 是否已注册身份
  id: number; // 合约分配的 secret id
  name: string; // 注册名
  status: number; // 合约内状态字节
  mortgage: string; // 质押余额（原始单位，十进制字符串）
  is_validator: boolean; // 是否在运行中的验证者集合
  owned: boolean; // owner 是否为本 loader 的 owner 账户（否则无法操作）
}

/** 节点列表中的一条记录（全部节点）。 */
export interface SubnetNodeItem {
  id: number;
  name: string;
  owner: string; // H160
  validator_id: string; // SS58（节点 Ed25519 身份）
  p2p_id: string; // SS58
  ip: string;
  port: number;
  status: number;
  terminal: boolean;
  is_validator: boolean;
}

/** 节点身份（来自账户初始化标记，供 secret_register 入参）。 */
export interface SubnetIdentity {
  ed25519: string; // validator_id（中继链账户 SS58）
  p2p_key: string; // p2p_id（P2P 密钥 SS58）
  bls: string; // BLS12-381 公钥（hex）
}

export interface SubnetStatusResult {
  ok: boolean;
  error?: string;
  warning?: string;
  owner?: string; // owner 账户 SS58（需充值手续费 + 质押）
  owner_balance?: string; // owner 账户原生币余额（展示值）
  network?: string; // 链显示名
  decimals?: number;
  identity?: SubnetIdentity; // 节点身份（来自账户初始化）
  record?: SubnetNodeRecord; // 本节点（按 validator_id 匹配）
  nodes?: SubnetNodeItem[]; // 全部节点
  mortgage_formatted?: string; // 质押余额展示值
}

/** subnet 操作参数（各 op 只用相关字段；amount 为代币单位字符串，如 "1.5"）。 */
export interface SubnetOpParams {
  name?: string;
  ip?: string;
  port?: number;
  id?: number;
  amount?: string;
}

export interface SubnetOpResult {
  ok: boolean;
  error?: string;
}

// ---- Agent 页（公网接入 sidecar，compose profile=agent）----

export interface AgentTunnelStats {
  connected: boolean;
  server?: string;
  transport?: string; // tcp / quic
  session_since?: string;
  sessions: number;
  last_error?: string;
}

export interface AgentConnStats {
  active: number;
  http_active: number;
  forward_active: number;
  total: number;
  requests: number;
}

export interface AgentTrafficStats {
  to_node_bytes: number; // 客户端 → 节点
  to_client_bytes: number; // 节点 → 客户端
  http_req_bytes: number;
  http_resp_bytes: number;
  fwd_up_bytes: number;
  fwd_down_bytes: number;
}

export interface AgentStats {
  started_at: string;
  uptime_s: number;
  tunnel: AgentTunnelStats;
  connections: AgentConnStats;
  traffic: AgentTrafficStats;
}

export interface AgentConfigCheck {
  server_urls_ok: boolean; // .env NP_SERVER_URLS 非空
  node_id: string; // NP_NODE_ID（空 = compose 默认 node-01）
  certs_dir: string; // 宿主侧证书目录绝对路径
  certs_ok: boolean; // ca.pem + agent-<id>.pem/.key 三件齐
  ready: boolean; // 不完整时启动会被后端拒绝（避免崩溃循环）
}

export interface AgentStatusResult {
  container: ContainerStatus; // found=false → 容器尚未创建（profile 未启用/未启动过）
  stats_url: string;
  stats?: AgentStats; // 缺省 = 统计端点不可达/未开启
  stats_error?: string;
  docker_error?: string;
  config?: AgentConfigCheck;
}

export interface AgentActionResult {
  ok: boolean;
  error?: string;
  detail?: string;
}

// ── 镜像版本检查与升级 ──────────────────────────────────────

export interface VersionItem {
  component: string; // node / pccs / agent
  current?: string; // 本栈容器实际镜像（空 = 未部署或 docker 查询失败）
  latest?: string; // 版本文件对该 CHAIN_ENV 的推荐镜像（空 = 文件未提供）
  deployed: boolean;
  outdated: boolean;
}

export interface VersionCheckResult {
  ok: boolean;
  url: string;
  env: string; // stack .env CHAIN_ENV（选版本文件的列）
  error?: string; // 版本文件拉取/解析失败（不阻塞面板其余功能）
  items: VersionItem[];
  outdated: number;
  at: string;
}

export interface UpgradeResult {
  ok: boolean;
  error?: string;
  steps?: InitStep[];
  hint?: string;
  detail?: string; // compose 输出尾部
}

async function getJSON<T>(url: string): Promise<T> {
  const resp = await fetch(url, { cache: "no-store" });
  if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
  return (await resp.json()) as T;
}

export interface LogsResponse {
  status: number;
  contentType: string;
  text: string;
}

// 最近一次成功响应（内存缓存）：页面重新挂载时先渲染旧值再后台刷新，避免每次切页都空白等待。
let lastOverview: Overview | null = null;
let lastSubnetStatus: SubnetStatusResult | null = null;
export const peekOverview = (): Overview | null => lastOverview;
export const peekSubnetStatus = (): SubnetStatusResult | null => lastSubnetStatus;

export const api = {
  overview: async (fresh = false): Promise<Overview> => {
    const d = await getJSON<Overview>(`/api/overview${fresh ? "?fresh=1" : ""}`);
    lastOverview = d;
    return d;
  },

  /** 基础环境检查：docker/compose、SGX 设备；失败时启动页阻断全部操作。 */
  envCheck: () => getJSON<EnvCheckResult>("/api/env-check"),

  /** 初始化节点账户：引导运行容器提取 TEE 密封身份；主链连接未成功时停容器等充值。
   *  耗时较长（含 enclave 加载 + 主链连接观察，最坏数分钟）。 */
  accountInit: async (): Promise<AccountResult> => {
    const resp = await fetch("/api/account-init", { method: "POST" });
    return (await resp.json()) as AccountResult;
  },

  /** 中继链余额检测：轮询账户 SS58 地址的链上原生余额（充值到账自动展示）。 */
  relayBalance: async (addr: string): Promise<RelayBalance> => {
    const resp = await fetch(`/api/relay-balance?addr=${encodeURIComponent(addr)}`, {
      cache: "no-store",
    });
    return (await resp.json()) as RelayBalance;
  },

  setupStatus: () => getJSON<SetupStatus>("/api/setup-status"),

  /** 从二进制模板生成 stack 目录（genesis/compose/.env）；成功后服务端就地切换目标目录。 */
  setup: async (p: { dir: string; chain_env: string; ports: SetupPorts }): Promise<InitResult> => {
    const resp = await fetch("/api/setup", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(p),
    });
    return (await resp.json()) as InitResult;
  },

  init: async (): Promise<InitResult> => {
    const resp = await fetch("/api/init", { method: "POST" });
    return (await resp.json()) as InitResult;
  },

  /** 重启本栈的单个容器（Docker API 直连；优雅窗口 35s，可能耗时数十秒）。 */
  restart: async (name: string): Promise<ContainerOpResult> => {
    const resp = await fetch(`/api/restart?name=${encodeURIComponent(name)}`, { method: "POST" });
    return (await resp.json()) as ContainerOpResult;
  },

  /** 停止本栈的单个容器（unless-stopped 策略下停止后保持退出，需面板「启动」或 CLI 恢复）。 */
  stop: async (name: string): Promise<ContainerOpResult> => {
    const resp = await fetch(`/api/stop?name=${encodeURIComponent(name)}`, { method: "POST" });
    return (await resp.json()) as ContainerOpResult;
  },

  /** 启动本栈的单个已停止容器（要求非 running；已运行后端会拒绝）。 */
  start: async (name: string): Promise<ContainerOpResult> => {
    const resp = await fetch(`/api/start?name=${encodeURIComponent(name)}`, { method: "POST" });
    return (await resp.json()) as ContainerOpResult;
  },

  /** 镜像版本检查：本栈容器实际镜像 vs 运营方版本文件推荐值（按 CHAIN_ENV 选列）。 */
  versionCheck: () => getJSON<VersionCheckResult>("/api/version-check"),

  /** 一键升级：写 .env 新镜像引用 → docker compose up -d 重建容器。
   *  component 缺省 = 升级全部过期组件；含镜像拉取可能耗时数分钟。 */
  upgrade: async (component?: string): Promise<UpgradeResult> => {
    const resp = await fetch("/api/upgrade", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ component: component ?? "" }),
    });
    return (await resp.json()) as UpgradeResult;
  },

  /** Agent 页：容器状态 + 隧道/流量统计聚合（统计拉自 agent 容器的 /stats 端点）。 */
  agent: () => getJSON<AgentStatusResult>("/api/agent"),

  /** Agent 启停：后端走 docker compose up/stop agent（profile 服务；首次启动可能拉镜像，较慢）。 */
  agentAction: async (action: "start" | "stop"): Promise<AgentActionResult> => {
    const resp = await fetch("/api/agent/action", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action }),
    });
    return (await resp.json()) as AgentActionResult;
  },

  /** 读取端口设置（.env 当前值，缺失回落模板默认）。 */
  settings: () => getJSON<SettingsResult>("/api/settings"),

  /** 保存端口设置并应用：写 .env → docker compose up -d 重建变化容器 → 面板监控目标就地切换。 */
  saveSettings: async (p: PortSettings): Promise<SettingsResult> => {
    const resp = await fetch("/api/settings", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ports: p }),
    });
    return (await resp.json()) as SettingsResult;
  },

  /** 读取 tee-node 容器 Docker 日志（后端直读 docker logs，容器停止后仍可用）；
   *  成功为 text/plain，失败为 JSON {ok:false,error}。 */
  logs: async (sinceMinutes: number, limit = 1200): Promise<LogsResponse> => {
    const since = new Date(Date.now() - sinceMinutes * 60_000).toISOString();
    const resp = await fetch(`/api/logs?since=${encodeURIComponent(since)}&limit=${limit}`, {
      cache: "no-store",
    });
    return {
      status: resp.status,
      contentType: resp.headers.get("content-type") ?? "",
      text: await resp.text(),
    };
  },

  /** 查询本节点在中继链 subnet 合约上的业务记录（只读，用于展示 + 操作后校验）。 */
  subnetStatus: async (fresh = false): Promise<SubnetStatusResult> => {
    const d = await getJSON<SubnetStatusResult>(`/api/subnet/status${fresh ? "?fresh=1" : ""}`);
    lastSubnetStatus = d;
    return d;
  },

  /** 发起一个 subnet 业务操作（白名单 op：register/update/deposit/unmortgage/join/delete）。
   *  提交可能等待上链而耗时数十秒；实际结果以 subnetStatus 回查为准。 */
  subnetOp: async (op: string, p: SubnetOpParams = {}): Promise<SubnetOpResult> => {
    const resp = await fetch("/api/subnet/op", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ op, ...p }),
    });
    return (await resp.json()) as SubnetOpResult;
  },
};

// ── 展示格式化 ────────────────────────────────────────────────────

export function fmtBytes(n?: number): string {
  if (n === undefined || n === null) return "—";
  let v = Number(n);
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${i === 0 ? v : v.toFixed(v >= 100 ? 0 : 1)} ${units[i]}`;
}

export function fmtTime(s?: string): string {
  if (!s) return "—";
  const t = new Date(s);
  if (Number.isNaN(t.getTime())) return s;
  const p2 = (n: number) => String(n).padStart(2, "0");
  return `${t.getFullYear()}-${p2(t.getMonth() + 1)}-${p2(t.getDate())} ${p2(t.getHours())}:${p2(t.getMinutes())}:${p2(t.getSeconds())}`;
}
