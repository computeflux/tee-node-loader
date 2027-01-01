import { api, type Overview, fmtBytes, fmtTime } from "@/api";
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
  PlayIcon,
  RefreshCwIcon,
  RotateCwIcon,
  ServerIcon,
  SquareIcon,
  UsersIcon,
} from "lucide-react";
import { type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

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
      <span
        className={cn("size-2 rounded-full", on ? "bg-success" : "bg-warning")}
        aria-hidden
      />
      {on ? onText : offText}
    </span>
  );
}

const POLL_MS = 5000;
const HISTORY_CAP = 288; // ~24 分钟 @5s

export default function Dashboard() {
  const { t } = useTranslation();

  const [ov, setOv] = useState<Overview | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  // 正在操作的容器（每容器单独重启/停止/启动；非空时全部行按钮禁用，避免并发操作风暴）
  const [busy, setBusy] = useState<{ name: string; action: "restart" | "stop" | "start" } | null>(null);
  // 待确认停止的容器名（停止不可自动恢复，AlertDialog 二次确认；重启自动回来，不需确认）
  const [stopTarget, setStopTarget] = useState<string | null>(null);
  // 区块高度走势：客户端按轮询累积（后端无历史序列接口）
  const historyRef = useRef<{ xs: number[]; ys: number[] }>({ xs: [], ys: [] });

  const load = useCallback(async () => {
    try {
      const d = await api.overview();
      setOv(d);
      if (d.chain.ok && d.chain.latest_height > 0) {
        const h = historyRef.current;
        const last = h.ys.length > 0 ? h.ys[h.ys.length - 1] : null;
        if (last !== d.chain.latest_height) {
          h.xs.push(Date.now() / 1000);
          h.ys.push(d.chain.latest_height);
          if (h.xs.length > HISTORY_CAP) {
            h.xs.shift();
            h.ys.shift();
          }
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

  const handleRefresh = async () => {
    setRefreshing(true);
    await load();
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

  const chartData = useMemo<[number[], number[]]>(() => {
    const h = historyRef.current;
    if (h.xs.length >= 2) return [h.xs, h.ys];
    const now = Date.now() / 1000;
    const v = ov?.chain.ok ? ov.chain.latest_height : 0;
    return [
      [now - 10, now],
      [v, v],
    ];
  }, [ov]);

  const dash = t("common.dash");
  const node = ov?.node;
  const chain = ov?.chain;
  const sync = ov?.sync;
  const joined = !!ov?.joined;

  return (
    <Page>
      <PageHeader
        title={t("nav.dashboard")}
        description={t("dashboard.description")}
        eyebrow={
          <Badge variant="outline" className="gap-1.5 font-mono text-xs font-normal">
            <span
              className={cn("size-1.5 rounded-full", node?.found ? (joined ? "bg-success" : "bg-warning") : "bg-muted-foreground/40")}
              aria-hidden
            />
            <span>
              {node?.found ? (joined ? t("dashboard.joined") : t("dashboard.notJoined")) : t("dashboard.notDeployed")}
            </span>
            <span aria-hidden>·</span>
            <span>v{ov?.version || "dev"}</span>
          </Badge>
        }
      >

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
          {/* 区块高度走势（置顶图表卡，同 token-client Activity 卡位） */}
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
                  <StatusValue on={node.running} onText={t("dashboard.running")} offText={t("dashboard.stopped")} />
                ) : (
                  <span className="text-base font-semibold text-muted-foreground">{t("dashboard.notDeployed")}</span>
                )
              }
              meta={node?.found && node.uptime ? t("dashboard.uptimeMeta", { uptime: node.uptime }) : undefined}
            />
            <StatCard
              label={t("dashboard.latestHeight")}
              icon={<ActivityIcon />}
              value={chain?.ok ? chain.latest_height.toLocaleString() : dash}
              meta={
                chain?.ok && chain.latest_time ? (
                  <Badge variant="secondary" className="font-normal">{fmtTime(chain.latest_time)}</Badge>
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
                    <StatusValue on={!sync.catching_up} onText={t("dashboard.synced")} offText={t("dashboard.syncing")} />
                    {sync.network ? <Badge variant="secondary" className="font-normal">{sync.network}</Badge> : null}
                  </span>
                ) : undefined
              }
            />
            <StatCard
              label={t("dashboard.statDisk")}
              icon={<HardDriveIcon />}
              value={ov.data_disk ? `${ov.data_disk.percent.toFixed(1)}%` : dash}
              meta={ov.data_disk ? `${fmtBytes(ov.data_disk.used)} / ${fmtBytes(ov.data_disk.total)}` : undefined}
            />
          </div>

          {/* 详情：资源使用 + PCCS/Agent */}
          <div className="grid grid-cols-1 gap-3 @3xl/page:grid-cols-2">
            <Card size="sm">
              <CardHeader>
                <CardTitle>{t("dashboard.resTitle")}</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                {(ov.stats ?? []).map((s) => {
                  const running = s.state === "running";
                  return (
                    <div key={s.container_name} className="flex items-center gap-3">
                      <span className="w-20 shrink-0 truncate text-xs font-medium text-muted-foreground" title={s.name}>
                        {s.name}
                      </span>
                      {running ? (
                        <>
                          <Progress
                            value={Math.min(100, s.cpu_pct)}
                            className={cn(
                              "h-2 flex-1",
                              s.cpu_pct > 90 && "[&>[data-slot=progress-indicator]]:bg-destructive",
                              s.cpu_pct > 70 && s.cpu_pct <= 90 && "[&>[data-slot=progress-indicator]]:bg-warning",
                            )}
                          />
                          <span className="flex w-44 shrink-0 flex-col items-end font-mono text-xs tabular-nums text-muted-foreground">
                            <span>
                              {t("dashboard.cpuLabel")} {s.cpu_pct.toFixed(1)}%
                            </span>
                            <span>
                              {t("dashboard.memLabel")} {fmtBytes(s.mem_usage)}/{fmtBytes(s.mem_limit)}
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
                                  <AlertDialogCancel size="sm">{t("common.cancel")}</AlertDialogCancel>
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
                {ov.docker_error ? <div className="text-xs text-destructive">{ov.docker_error}</div> : null}
              </CardContent>
            </Card>

            <Card size="sm">
              <CardHeader>
                <CardTitle>{t("dashboard.pccsAgent")}</CardTitle>
                <CardDescription>{t("dashboard.agentHint")}</CardDescription>
              </CardHeader>
              <CardContent className="flex flex-col gap-3 text-sm">
                <div className="flex items-center justify-between gap-3">
                  <span className="text-xs font-medium tracking-wider text-muted-foreground uppercase">PCCS</span>
                  {!ov.pccs.configured ? (
                    <Badge variant="secondary" className="font-normal">{t("dashboard.notConfigured")}</Badge>
                  ) : ov.pccs.reachable ? (
                    <StatusValue on onText={`${t("dashboard.reachable")} · ${ov.pccs.latency_ms ?? "-"} ms`} offText="" />
                  ) : (
                    <StatusValue on={false} onText="" offText={t("dashboard.unreachable")} />
                  )}
                </div>
                {ov.pccs.error ? (
                  <div className="text-xs break-all text-destructive">{ov.pccs.error}</div>
                ) : null}
                <div className="flex items-center justify-between gap-3 border-t pt-3">
                  <span className="text-xs font-medium tracking-wider text-muted-foreground uppercase">Agent</span>
                  {!ov.agent.found ? (
                    <Badge variant="secondary" className="font-normal">{t("dashboard.notDeployed")}</Badge>
                  ) : ov.agent.running ? (
                    <StatusValue on onText={`${t("dashboard.running")} · ${ov.agent.uptime ?? ""}`} offText="" />
                  ) : (
                    <StatusValue on={false} onText="" offText={`${ov.agent.state} · ${ov.agent.status}`} />
                  )}
                </div>
                {!ov.agent.found ? (
                  <div className="text-xs text-muted-foreground">{t("dashboard.agentNotDeployed")}</div>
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
              <table className="w-full text-sm">
                <tbody>
                  {(chain?.blocks ?? []).map((b) => (
                    <tr key={b.height} className="border-b border-border/50 last:border-0">
                      <td className="py-1.5 pr-3 font-medium tabular-nums">{b.height.toLocaleString()}</td>
                      <td className="py-1.5 pr-3 text-muted-foreground">{fmtTime(b.time)}</td>
                      <td className="py-1.5 text-right tabular-nums text-muted-foreground">{b.num_txs} tx</td>
                    </tr>
                  ))}
                  {chain?.ok && (chain.blocks ?? []).length === 0 ? (
                    <tr>
                      <td className="py-1 text-muted-foreground">{t("dashboard.noBlocks")}</td>
                    </tr>
                  ) : null}
                </tbody>
              </table>
            </CardContent>
          </Card>
        </>
      )}
    </Page>
  );
}
