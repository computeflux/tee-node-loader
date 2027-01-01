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
  name: string; // 展示名（去栈前缀：(node)/pccs/agent）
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

export const api = {
  overview: () => getJSON<Overview>("/api/overview"),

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
    const resp = await fetch(`/api/relay-balance?addr=${encodeURIComponent(addr)}`, { cache: "no-store" });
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
    const resp = await fetch(`/api/logs?since=${encodeURIComponent(since)}&limit=${limit}`, { cache: "no-store" });
    return { status: resp.status, contentType: resp.headers.get("content-type") ?? "", text: await resp.text() };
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
