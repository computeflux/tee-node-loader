import { type Overview, type VersionCheckResult, api, fmtBytes, fmtTime, peekOverview } from "@/api";
import { Page, PageHeader } from "@/components/Page";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Progress } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { UPlotChart } from "@/components/ui/uplot";

import { cn } from "@/lib/utils";
import {
  ActivityIcon,
  HardDriveIcon,
  Loader2Icon,
  NetworkIcon,
  PackageIcon,
  PlayIcon,
  RefreshCwIcon,
  RotateCwIcon,
  ServerIcon,
  ShieldCheckIcon,
  SquareIcon,
  UsersIcon,
} from "lucide-react";
import { type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

// 资源使用的容器名装饰：每服务一个图标 + 色块 chip（展示名为后端去栈前缀后的 node/pccs/agent）
const SERVICE_DECOR: Record<string, { icon: typeof ServerIcon; chip: string }> = {
  node: { icon: ServerIcon, chip: "bg-primary/12 text-primary" },
  pccs: { icon: ShieldCheckIcon, chip: "bg-warning/15 text-warning" },
  agent: { icon: NetworkIcon, chip: "bg-success/15 text-success" },
};
const SERVICE_DECOR_FALLBACK = { icon: PackageIcon, chip: "bg-muted text-muted-foreground" };

// StatCard —— 与 token-client Dashboard 的本地组件同构：
// 大写 eyebrow 标签 + 右上图标框 + 2xl tabular-nums 数值 + 可选 meta。
function StatCard({
  label,
  icon,
  value,
  meta,
}: {
  label: string;
  icon: ReactNode;
  value: ReactNode;
  meta?: ReactNode;
}) {
  return (
    <Card size="sm">
      <CardHeader>
        <CardDescription className="font-heading text-xs font-medium tracking-wider text-muted-foreground uppercase">
          {label}
        </CardDescription>
        <CardAction>
          <span className="flex size-9 items-center justify-center rounded-xl bg-muted text-muted-foreground [&_svg]:size-4">
            {icon}
          </span>
        </CardAction>
        <CardTitle className="font-heading text-2xl font-semibold tracking-tight tabular-nums">
          {value}
        </CardTitle>
      </CardHeader>
      {meta ? (
        <CardContent className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
          {meta}
        </CardContent>
      ) : null}
    </Card>
  );
}

function StatusValue({ on, onText, offText }: { on: boolean; onText: string; offText: string }) {
  return (
    <span className="flex items-center gap-2 text-base font-semibold tracking-tight">
      <span className={cn("size-2 rounded-full", on ? "bg-success" : "bg-warning")} aria-hidden />
      {on ? onText : offText}
    </span>
  );
}

const POLL_MS = 5000;
const TX_BAR_CAP = 120; // 柱状图最多保留最近 120 块（出块间隔分钟级，窗口足够长）

export default function Dashboard() {
  const { t } = useTranslation();

  // 先渲染缓存的旧数据，再后台刷新（避免切页/重挂载空白等待）
  const [ov, setOv] = useState<Overview | null>(() => peekOverview());
  const [refreshing, setRefreshing] = useState(false);
  // 正在操作的容器（每容器单独重启/停止/启动；非空时全部行按钮禁用，避免并发操作风暴）
  const [busy, setBusy] = useState<{ name: string; action: "restart" | "stop" | "start" } | null>(
    null,
  );
  // 待确认停止的容器名（停止不可自动恢复，AlertDialog 二次确认；重启自动回来，不需确认）
  const [stopTarget, setStopTarget] = useState<string | null>(null);
  // 镜像版本检查（独立 60s 轮询；后端对版本文件拉取另有缓存）与升级动作
  const [ver, setVer] = useState<VersionCheckResult | null>(null);
  const [upgrading, setUpgrading] = useState(false);
  const [upgradeAsk, setUpgradeAsk] = useState(false);
  // 每块交易数：客户端跨轮询累积 height→num_txs（后端每次只返回最近 N 块，无历史接口）
  const txMapRef = useRef<Map<number, number>>(new Map());

  const load = useCallback(async (force = false) => {
    try {
      const d = await api.overview(force);
      setOv(d);
      if (d.chain.ok) {
        const m = txMapRef.current;
        for (const b of d.chain.blocks ?? []) m.set(b.height, b.num_txs); // 同高度取最新读值
        if (m.size > TX_BAR_CAP) {
          const hs = [...m.keys()].sort((x, y) => x - y);
          for (const h of hs.slice(0, hs.length - TX_BAR_CAP)) m.delete(h);
        }
      }
    } catch {
      /* 轮询失败保留上次数据 */
    }
  }, []);

  useEffect(() => {
    void load();
    const id = setInterval(load, POLL_MS);
    return () => clearInterval(id);
  }, [load]);

  // 版本检查独立轮询（60s）：失败静默，不打扰主面板；升级完成后立即重拉
  useEffect(() => {
    let alive = true;
    const poll = async () => {
      try {
        const v = await api.versionCheck();
        if (alive) setVer(v);
      } catch {
        /* 静默：下次轮询再试 */
      }
    };
    void poll();
    const id = setInterval(poll, 60_000);
    return () => {
      alive = false;
      clearInterval(id);
    };
  }, []);

  const handleRefresh = async () => {
    setRefreshing(true);
    await load(true); // 显式刷新：跳过后端缓存同步重新聚合
    setRefreshing(false);
  };

  // 重启/停止/启动单个容器：优雅窗口 35s，请求可能耗时数十秒；完成后靠 5s 轮询自然刷新状态
  const runContainerOp = async (containerName: string, action: "restart" | "stop" | "start") => {
    if (!containerName || busy) return;
    setBusy({ name: containerName, action });
    try {
      const calls = { restart: api.restart, stop: api.stop, start: api.start } as const;
      const okKeys = {
        restart: "dashboard.restarted",
        stop: "dashboard.stopDone",
        start: "dashboard.started",
      } as const;
      const r = await calls[action](containerName);
      if (!r.ok) {
        toast.error(r.error || t("common.error"));
      } else {
        toast.success(t(okKeys[action], { name: containerName }));
      }
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(null);
    }
  };

  // 一键升级（全部过期组件）：后端写 .env + compose up -d，含镜像拉取可能耗时数分钟；
  // 完成后重拉版本检查并强刷 overview（容器已按新镜像重建）
  const doUpgrade = async () => {
    if (upgrading) return;
    setUpgrading(true);
    try {
      const r = await api.upgrade();
      if (!r.ok) {
        toast.error(r.error || t("common.error"));
      } else {
        toast.success(r.hint || t("dashboard.versionDone"));
        try {
          setVer(await api.versionCheck());
        } catch {
          /* 下次轮询补上 */
        }
        void load(true);
      }
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setUpgrading(false);
      setUpgradeAsk(false);
    }
  };

  // 每块交易数柱状图：x=区块高度（数值轴），每块一个点（uPlot 原生 bars 构建器逐点画柱）。
  // biome-ignore lint/correctness/useExhaustiveDependencies: ov 不在体内直接读取，但它是轮询刷新触发器——load 把新 blocks 累积进 txMapRef 后需随每次 ov 更新重算柱阵
  const chartData = useMemo<[number[], number[]]>(() => {
    const m = txMapRef.current;
    const xs: number[] = [];
    const ys: number[] = [];
    for (const h of [...m.keys()].sort((a, b) => a - b)) {
      xs.push(h);
      ys.push(m.get(h) ?? 0);
    }
    return [xs, ys];
  }, [ov]);

  const dash = t("common.dash");
  const node = ov?.node;
  const chain = ov?.chain;
  const sync = ov?.sync;

  return (
    <Page>
      {/* 页头不再放状态/版本 eyebrow：接入状态看下方状态卡，版本在侧栏底部 chip */}
      <PageHeader title={t("nav.dashboard")} description={t("dashboard.description")}>
        <Button variant="outline" size="sm" disabled={refreshing} onClick={handleRefresh}>
          {refreshing ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <RefreshCwIcon data-icon="inline-start" />
          )}
          {t("dashboard.refresh")}
        </Button>
      </PageHeader>

      {!ov ? (
        <div className="flex flex-col gap-3">
          <Skeleton className="h-48 w-full" />
          <div className="grid grid-cols-1 gap-3 @md/page:grid-cols-2 @3xl/page:grid-cols-4">
            <Skeleton className="h-32" />
            <Skeleton className="h-32" />
            <Skeleton className="h-32" />
            <Skeleton className="h-32" />
          </div>
        </div>
      ) : (
        <>
          {/* 每块交易数柱状图（置顶图表卡，同 token-client Activity 卡位） */}
          <Card>
            <CardHeader>
              <CardTitle>{t("dashboard.chartTitle")}</CardTitle>
              <CardDescription>
                {chain?.ok ? t("dashboard.currentHeight", { count: chain.latest_height }) : dash}
              </CardDescription>
              <CardAction>
                <Badge variant="secondary" className="font-mono font-normal tabular-nums">
                  {chain?.ok ? t("dashboard.totalTxs", { count: chain.total_txs }) : dash}
                </Badge>
              </CardAction>
            </CardHeader>
            {/* 仅负 bottom margin 抵消卡片底部内边距：左右保留内边距，图表贴住卡片底边 */}
            <div className="-mb-(--card-spacing)">
              <UPlotChart
                data={chartData}
                variant="bars"
                className="aspect-[1/0.35] max-h-64 min-h-32 w-full"
              />
            </div>
          </Card>

          {/* Stats row */}
          <div className="grid grid-cols-1 gap-3 @md/page:grid-cols-2 @3xl/page:grid-cols-4">
            <StatCard
              label={t("dashboard.statNode")}
              icon={<ServerIcon />}
              value={
                node?.found ? (
                  <StatusValue
                    on={node.running}
                    onText={t("dashboard.running")}
                    offText={t("dashboard.stopped")}
                  />
                ) : (
                  <span className="text-base font-semibold text-muted-foreground">
                    {t("dashboard.notDeployed")}
                  </span>
                )
              }
              meta={
                node?.found && node.uptime
                  ? t("dashboard.uptimeMeta", { uptime: node.uptime })
                  : undefined
              }
            />
            <StatCard
              label={t("dashboard.latestHeight")}
              icon={<ActivityIcon />}
              value={chain?.ok ? chain.latest_height.toLocaleString() : dash}
              meta={
                chain?.ok && chain.latest_time ? (
                  <Badge variant="secondary" className="font-normal">
                    {fmtTime(chain.latest_time)}
                  </Badge>
                ) : undefined
              }
            />
            <StatCard
              label={t("dashboard.peers")}
              icon={<UsersIcon />}
              value={sync?.ok ? sync.peers : dash}
              meta={
                sync?.ok ? (
                  <span className="flex items-center gap-2 text-sm">
                    <StatusValue
                      on={!sync.catching_up}
                      onText={t("dashboard.synced")}
                      offText={t("dashboard.syncing")}
                    />
                    {sync.network ? (
                      <Badge variant="secondary" className="font-normal">
                        {sync.network}
                      </Badge>
                    ) : null}
                  </span>
                ) : undefined
              }
            />
            <StatCard
              label={t("dashboard.statDisk")}
              icon={<HardDriveIcon />}
              value={ov.data_disk ? `${ov.data_disk.percent.toFixed(1)}%` : dash}
              meta={
                ov.data_disk
                  ? `${fmtBytes(ov.data_disk.used)} / ${fmtBytes(ov.data_disk.total)}`
                  : undefined
              }
            />
          </div>

          {/* 镜像版本：本栈容器实际镜像 vs 运营方版本文件推荐（按 CHAIN_ENV）；过期可一键升级重建 */}
          <Card size="sm">
            <CardHeader>
              <CardTitle>{t("dashboard.versionTitle")}</CardTitle>
              <CardAction className="flex items-center gap-2">
                {ver ? (
                  <>
                    <Badge variant="secondary" className="font-normal">
                      {ver.env}
                    </Badge>
                    {ver.outdated > 0 ? (
                      <Badge className="bg-warning/15 font-normal text-warning">
                        {t("dashboard.versionOutdated", { count: ver.outdated })}
                      </Badge>
                    ) : (
                      <Badge variant="secondary" className="font-normal">
                        {t("dashboard.versionUpToDate")}
                      </Badge>
                    )}
                  </>
                ) : null}
                <AlertDialog open={upgradeAsk} onOpenChange={setUpgradeAsk}>
                  <AlertDialogTrigger asChild>
                    <Button
                      size="sm"
                      variant={ver && ver.outdated > 0 ? "default" : "outline"}
                      disabled={upgrading || !ver || ver.outdated === 0}
                    >
                      {upgrading ? (
                        <Loader2Icon className="animate-spin" />
                      ) : (
                        <PackageIcon />
                      )}
                      {t("dashboard.versionUpgrade")}
                    </Button>
                  </AlertDialogTrigger>
                  <AlertDialogContent size="sm">
                    <AlertDialogHeader>
                      <AlertDialogTitle>{t("dashboard.versionConfirmTitle")}</AlertDialogTitle>
                      <AlertDialogDescription>
                        {t("dashboard.versionConfirmDetail", {
                          list: (ver?.items ?? [])
                            .filter((i) => i.outdated)
                            .map((i) => `${i.component}: ${i.current} → ${i.latest}`)
                            .join("；"),
                        })}
                      </AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                      <AlertDialogCancel size="sm">{t("common.cancel")}</AlertDialogCancel>
                      <AlertDialogAction size="sm" onClick={() => void doUpgrade()}>
                        {t("dashboard.versionUpgrade")}
                      </AlertDialogAction>
                    </AlertDialogFooter>
                  </AlertDialogContent>
                </AlertDialog>
              </CardAction>
            </CardHeader>
            <CardContent className="flex flex-col gap-1.5 text-sm">
              {ver?.error ? (
                <div className="text-xs break-all text-destructive">
                  {t("dashboard.versionCheckFailed")}: {ver.error}
                </div>
              ) : null}
              {!ver?.error && (ver?.items ?? []).filter((i) => i.deployed).length === 0 ? (
                <div className="text-xs text-muted-foreground">{t("dashboard.versionNone")}</div>
              ) : null}
              {(ver?.items ?? [])
                .filter((i) => i.deployed)
                .map((i) => (
                  <div key={i.component} className="flex items-center gap-2 text-xs">
                    <span className="w-14 shrink-0 font-semibold">{i.component}</span>
                    <span
                      className={cn(
                        "truncate font-mono",
                        i.outdated ? "text-muted-foreground line-through" : "text-muted-foreground",
                      )}
                      title={i.current}
                    >
                      {i.current}
                    </span>
                    {i.outdated ? (
                      <>
                        <span aria-hidden>→</span>
                        <span className="truncate font-mono text-warning" title={i.latest}>
                          {i.latest}
                        </span>
                      </>
                    ) : null}
                  </div>
                ))}
            </CardContent>
          </Card>

          {/* 详情：资源使用 + PCCS/Agent */}
          <div className="grid grid-cols-1 gap-3 @3xl/page:grid-cols-2">
            <Card size="sm">
              <CardHeader>
                <CardTitle>{t("dashboard.resTitle")}</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                {(ov.stats ?? []).map((s) => {
                  const running = s.state === "running";
                  const decor = SERVICE_DECOR[s.name] ?? SERVICE_DECOR_FALLBACK;
                  const DecorIcon = decor.icon;
                  return (
                    <div key={s.container_name} className="flex items-center gap-3">
                      <span
                        className="flex w-24 shrink-0 items-center gap-1.5"
                        title={s.container_name}
                      >
                        <span
                          className={cn(
                            "flex size-5 shrink-0 items-center justify-center rounded-md",
                            decor.chip,
                          )}
                        >
                          <DecorIcon className="size-3" />
                        </span>
                        <span className="truncate text-xs font-semibold text-foreground">
                          {s.name}
                        </span>
                      </span>
                      {running ? (
                        <>
                          <Progress
                            value={Math.min(100, s.cpu_pct)}
                            className={cn(
                              "h-2 flex-1",
                              s.cpu_pct > 90 && "[&>[data-slot=progress-indicator]]:bg-destructive",
                              s.cpu_pct > 70 &&
                                s.cpu_pct <= 90 &&
                                "[&>[data-slot=progress-indicator]]:bg-warning",
                            )}
                          />
                          <span className="flex w-44 shrink-0 flex-col items-end font-mono text-xs tabular-nums text-muted-foreground">
                            <span>
                              {t("dashboard.cpuLabel")} {s.cpu_pct.toFixed(1)}%
                            </span>
                            <span>
                              {t("dashboard.memLabel")} {fmtBytes(s.mem_usage)}/
                              {fmtBytes(s.mem_limit)}
                            </span>
                          </span>
                        </>
                      ) : (
                        <>
                          <div className="flex-1" aria-hidden />
                          <span
                            className="w-44 shrink-0 truncate text-right font-mono text-xs text-muted-foreground/70"
                            title={s.state}
                          >
                            {s.state}
                          </span>
                        </>
                      )}
                      <span className="flex shrink-0 items-center gap-1">
                        {running ? (
                          <>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="size-7 text-muted-foreground [&_svg]:size-3.5"
                              title={t("dashboard.restart")}
                              aria-label={`${t("dashboard.restart")} ${s.name}`}
                              disabled={busy !== null}
                              onClick={() => void runContainerOp(s.container_name, "restart")}
                            >
                              {busy?.name === s.container_name && busy.action === "restart" ? (
                                <Loader2Icon className="animate-spin" />
                              ) : (
                                <RotateCwIcon />
                              )}
                            </Button>
                            <AlertDialog
                              open={stopTarget === s.container_name}
                              onOpenChange={(o) => setStopTarget(o ? s.container_name : null)}
                            >
                              <AlertDialogTrigger asChild>
                                <Button
                                  variant="ghost"
                                  size="icon"
                                  className="size-7 text-muted-foreground [&_svg]:size-3.5"
                                  title={t("dashboard.stop")}
                                  aria-label={`${t("dashboard.stop")} ${s.name}`}
                                  disabled={busy !== null}
                                >
                                  {busy?.name === s.container_name && busy.action === "stop" ? (
                                    <Loader2Icon className="animate-spin" />
                                  ) : (
                                    <SquareIcon className="fill-current" />
                                  )}
                                </Button>
                              </AlertDialogTrigger>
                              <AlertDialogContent size="sm">
                                <AlertDialogHeader>
                                  <AlertDialogTitle>{t("dashboard.stopConfirm")}</AlertDialogTitle>
                                  <AlertDialogDescription>
                                    {t("dashboard.stopConfirmDetail", { name: s.name })}
                                  </AlertDialogDescription>
                                </AlertDialogHeader>
                                <AlertDialogFooter>
                                  <AlertDialogCancel size="sm">
                                    {t("common.cancel")}
                                  </AlertDialogCancel>
                                  <AlertDialogAction
                                    variant="destructive"
                                    size="sm"
                                    onClick={() => {
                                      setStopTarget(null);
                                      void runContainerOp(s.container_name, "stop");
                                    }}
                                  >
                                    {t("dashboard.stop")}
                                  </AlertDialogAction>
                                </AlertDialogFooter>
                              </AlertDialogContent>
                            </AlertDialog>
                          </>
                        ) : (
                          <Button
                            variant="ghost"
                            size="icon"
                            className="size-7 text-muted-foreground [&_svg]:size-3.5"
                            title={t("dashboard.start")}
                            aria-label={`${t("dashboard.start")} ${s.name}`}
                            disabled={busy !== null}
                            onClick={() => void runContainerOp(s.container_name, "start")}
                          >
                            {busy?.name === s.container_name && busy.action === "start" ? (
                              <Loader2Icon className="animate-spin" />
                            ) : (
                              <PlayIcon />
                            )}
                          </Button>
                        )}
                      </span>
                    </div>
                  );
                })}
                {(ov.stats ?? []).length === 0 ? (
                  <div className="text-sm text-muted-foreground">{t("dashboard.noStats")}</div>
                ) : null}
                {ov.docker_df ? (
                  <div className="border-t pt-2 text-xs text-muted-foreground">
                    {t("dashboard.dockerSummary", {
                      layers: fmtBytes(ov.docker_df.layers_size),
                      images: ov.docker_df.image_count,
                      containers: ov.docker_df.container_count,
                      volumes: `${ov.docker_df.volume_count} (${fmtBytes(ov.docker_df.volume_used_bytes)})`,
                    })}
                  </div>
                ) : null}
                {ov.docker_error ? (
                  <div className="text-xs text-destructive">{ov.docker_error}</div>
                ) : null}
              </CardContent>
            </Card>

            <Card size="sm">
              <CardHeader>
                <CardTitle>{t("dashboard.pccsAgent")}</CardTitle>
                <CardDescription>{t("dashboard.agentHint")}</CardDescription>
              </CardHeader>
              <CardContent className="flex flex-col gap-3 text-sm">
                <div className="flex items-center justify-between gap-3">
                  <span className="text-xs font-medium tracking-wider text-muted-foreground uppercase">
                    PCCS
                  </span>
                  {!ov.pccs.configured ? (
                    <Badge variant="secondary" className="font-normal">
                      {t("dashboard.notConfigured")}
                    </Badge>
                  ) : ov.pccs.reachable ? (
                    <StatusValue
                      on
                      onText={`${t("dashboard.reachable")} · ${ov.pccs.latency_ms ?? "-"} ms`}
                      offText=""
                    />
                  ) : (
                    <StatusValue on={false} onText="" offText={t("dashboard.unreachable")} />
                  )}
                </div>
                {ov.pccs.error ? (
                  <div className="text-xs break-all text-destructive">{ov.pccs.error}</div>
                ) : null}
                <div className="flex items-center justify-between gap-3 border-t pt-3">
                  <span className="text-xs font-medium tracking-wider text-muted-foreground uppercase">
                    Agent
                  </span>
                  {!ov.agent.found ? (
                    <Badge variant="secondary" className="font-normal">
                      {t("dashboard.notDeployed")}
                    </Badge>
                  ) : ov.agent.running ? (
                    <StatusValue
                      on
                      onText={`${t("dashboard.running")} · ${ov.agent.uptime ?? ""}`}
                      offText=""
                    />
                  ) : (
                    <StatusValue
                      on={false}
                      onText=""
                      offText={`${ov.agent.state} · ${ov.agent.status}`}
                    />
                  )}
                </div>
                {!ov.agent.found ? (
                  <div className="text-xs text-muted-foreground">
                    {t("dashboard.agentNotDeployed")}
                  </div>
                ) : null}
              </CardContent>
            </Card>
          </div>

          {/* 最近区块 */}
          <Card size="sm">
            <CardHeader>
              <CardTitle>{t("dashboard.recentBlocks")}</CardTitle>
              {chain && !chain.ok && chain.error ? (
                <CardAction>
                  <span className="max-w-md text-xs break-all text-destructive">{chain.error}</span>
                </CardAction>
              ) : null}
            </CardHeader>
            <CardContent>
              {/* blockLimit=30 后行数变多：限高滚动，卡片不致过长 */}
              <div className="max-h-72 overflow-y-auto">
                <table className="w-full text-sm">
                  <tbody>
                    {(chain?.blocks ?? []).map((b) => (
                      <tr key={b.height} className="border-b border-border/50 last:border-0">
                        <td className="py-1.5 pr-3 font-medium tabular-nums">
                          {b.height.toLocaleString()}
                        </td>
                        <td className="py-1.5 pr-3 text-muted-foreground">{fmtTime(b.time)}</td>
                        <td className="py-1.5 text-right tabular-nums text-muted-foreground">
                          {b.num_txs} tx
                        </td>
                      </tr>
                    ))}
                    {chain?.ok && (chain.blocks ?? []).length === 0 ? (
                      <tr>
                        <td className="py-1 text-muted-foreground">{t("dashboard.noBlocks")}</td>
                      </tr>
                    ) : null}
                  </tbody>
                </table>
              </div>
            </CardContent>
          </Card>
        </>
      )}
    </Page>
  );
}
