import { type AgentStatusResult, api, fmtBytes } from "@/api";
import { Page, PageHeader } from "@/components/Page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import { Loader2Icon, NetworkIcon, PlayIcon, RefreshCwIcon, SquareIcon } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

// Agent 页 —— 公网接入 sidecar（compose profile=agent）：容器启停 + 隧道/流量监控。
//
// 数据源：GET /api/agent（后端聚合 Docker 容器状态 + agent 容器 NP_STATS_ADDR 的
// /stats JSON，tools/proxy internal/proxyagent/stats.go）。启停走 docker compose
// （profile 服务容器未创建时 Docker API 无从操作）。5s 轮询；实时速率由前端对
// 累计字节做采样差分得出（后端只存累计值）。

const POLL_MS = 5000;

/** 秒数 → 人类时长（45s / 12m 3s / 5h 20m / 3d 4h） */
function fmtDur(sec?: number): string {
  if (sec === undefined || sec === null || !Number.isFinite(sec) || sec < 0) return "—";
  const s = Math.floor(sec);
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${s % 60}s`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h ${m % 60}m`;
  return `${Math.floor(h / 24)}d ${h % 24}h`;
}

const Agent = () => {
  const { t } = useTranslation();
  const [data, setData] = useState<AgentStatusResult | null>(null);
  const [loadErr, setLoadErr] = useState<string | null>(null);
  const [busy, setBusy] = useState<"start" | "stop" | null>(null);
  // 手动刷新 loading（仅按钮触发的 load 置位；5s 轮询不转图标，避免周期闪烁）
  const [refreshing, setRefreshing] = useState(false);

  // 实时速率采样：上次轮询的累计字节 + 时刻 → 差分算 B/s
  const prevSample = useRef<{ at: number; up: number; down: number } | null>(null);
  const [rate, setRate] = useState<{ up: number; down: number } | null>(null);

  const load = useCallback(async (manual = false) => {
    if (manual) setRefreshing(true);
    try {
      const d = await api.agent();
      setData(d);
      setLoadErr(d.docker_error || null);
      const tr = d.stats?.traffic;
      const now = Date.now();
      if (tr) {
        const p = prevSample.current;
        if (p && now - p.at >= 1000) {
          const dt = (now - p.at) / 1000;
          setRate({
            up: Math.max(0, (tr.to_node_bytes - p.up) / dt),
            down: Math.max(0, (tr.to_client_bytes - p.down) / dt),
          });
        }
        prevSample.current = { at: now, up: tr.to_node_bytes, down: tr.to_client_bytes };
      } else {
        prevSample.current = null;
        setRate(null);
      }
    } catch (e) {
      setLoadErr(e instanceof Error ? e.message : String(e));
    } finally {
      if (manual) setRefreshing(false);
    }
  }, []);

  useEffect(() => {
    void load();
    const id = setInterval(load, POLL_MS);
    return () => clearInterval(id);
  }, [load]);

  const act = async (action: "start" | "stop") => {
    if (busy) return;
    setBusy(action);
    try {
      const r = await api.agentAction(action);
      if (r.ok) {
        toast.success(t(action === "start" ? "agent.startOk" : "agent.stopOk"));
      } else {
        toast.error(r.error || t("common.error"));
      }
      await load();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(null);
    }
  };

  const c = data?.container;
  const found = !!c?.found;
  const running = !!c?.running;
  const cfg = data?.config;
  // 配置不全（NP_SERVER_URLS/证书缺失）时启动必崩溃循环 → 禁用启动按钮（后端同样拒绝）
  const startBlocked = !running && !!cfg && !cfg.ready;
  const st = data?.stats;
  const tun = st?.tunnel;
  const conn = st?.connections;
  const traf = st?.traffic;
  const sessionUpS =
    tun?.connected && tun.session_since
      ? (Date.now() - new Date(tun.session_since).getTime()) / 1000
      : undefined;

  return (
    <Page>
      <PageHeader title={t("agent.title")} description={t("agent.desc")}>
        <Button
          variant="ghost"
          size="icon"
          className="size-8 text-muted-foreground [&_svg]:size-4"
          onClick={() => void load(true)}
          disabled={refreshing}
          aria-label={t("common.refresh")}
          title={t("common.refresh")}
        >
          <RefreshCwIcon className={refreshing ? "animate-spin" : ""} />
        </Button>
      </PageHeader>

      {loadErr ? (
        <Card size="sm" className="border-destructive/40">
          <CardContent className="flex items-center gap-2 py-3 text-sm text-destructive">
            <NetworkIcon className="size-4 shrink-0" />
            <span className="min-w-0 break-all">{loadErr}</span>
          </CardContent>
        </Card>
      ) : null}

      {cfg && !cfg.ready ? (
        <Card size="sm" className="border-warning/40 bg-warning/10">
          <CardContent className="flex flex-col gap-2 py-3 text-sm">
            <span className="font-medium text-warning">{t("agent.notReady")}</span>
            <div className="grid grid-cols-1 gap-1 font-mono text-xs sm:grid-cols-2">
              <span
                className={cn(
                  "flex items-center gap-1.5",
                  cfg.server_urls_ok ? "text-success" : "text-destructive",
                )}
              >
                {cfg.server_urls_ok ? "✓" : "✗"} NP_SERVER_URLS
              </span>
              <span className="flex items-center gap-1.5 text-muted-foreground">
                NP_NODE_ID={cfg.node_id}
              </span>
              <span
                className={cn(
                  "flex min-w-0 items-center gap-1.5 truncate",
                  cfg.certs_ok ? "text-success" : "text-destructive",
                )}
                title={cfg.certs_dir}
              >
                {cfg.certs_ok ? "✓" : "✗"} {cfg.certs_dir}
              </span>
            </div>
            <span className="text-xs text-muted-foreground">{t("agent.notReadyHint")}</span>
          </CardContent>
        </Card>
      ) : null}

      <div className="grid grid-cols-1 gap-3 @2xl/page:grid-cols-3">
        {/* ── 容器状态 + 启停 ── */}
        <Card size="sm">
          <CardHeader>
            <CardTitle className="flex items-center justify-between gap-2">
              <span>{t("agent.container")}</span>
              <Badge variant={running ? "default" : found ? "secondary" : "outline"}>
                {running ? c?.state : found ? c?.state : t("agent.notCreated")}
              </Badge>
            </CardTitle>
            {c?.image ? (
              <CardDescription className="truncate font-mono text-xs">{c.image}</CardDescription>
            ) : null}
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <div className="flex items-center gap-2 text-sm text-muted-foreground">
              <span
                className={cn(
                  "size-2 shrink-0 rounded-full",
                  running ? "bg-success" : found ? "bg-warning" : "bg-muted-foreground/40",
                )}
              />
              <span className="min-w-0 truncate">
                {running ? c?.status || c?.state : found ? c?.state : t("agent.notCreated")}
              </span>
            </div>
            <Button
              variant={running ? "outline" : "default"}
              size="sm"
              className="w-full"
              disabled={busy !== null || startBlocked}
              title={startBlocked ? t("agent.notReady") : undefined}
              onClick={() => void act(running ? "stop" : "start")}
            >
              {busy ? (
                <Loader2Icon className="animate-spin" />
              ) : running ? (
                <SquareIcon />
              ) : (
                <PlayIcon />
              )}
              {busy
                ? t(busy === "start" ? "agent.starting" : "agent.stopping")
                : running
                  ? t("agent.stop")
                  : t("agent.start")}
            </Button>
          </CardContent>
        </Card>

        {/* ── 隧道状态 ── */}
        <Card size="sm">
          <CardHeader>
            <CardTitle className="flex items-center justify-between gap-2">
              <span>{t("agent.tunnel")}</span>
              {tun?.transport ? (
                <Badge variant="secondary">{tun.transport.toUpperCase()}</Badge>
              ) : null}
            </CardTitle>
            <CardDescription>
              {st ? (
                <>
                  {t("agent.uptime")} {fmtDur(st.uptime_s)} · {t("agent.sessions")}{" "}
                  {tun?.sessions ?? 0}
                </>
              ) : (
                "—"
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-2 text-sm">
            <div className="flex items-center gap-2">
              <span
                className={cn(
                  "size-2 shrink-0 rounded-full",
                  tun?.connected ? "bg-success" : "bg-warning",
                )}
              />
              <span className={cn("font-medium", tun?.connected ? "text-success" : "text-warning")}>
                {tun?.connected ? t("agent.connected") : t("agent.disconnected")}
              </span>
              {tun?.connected && sessionUpS !== undefined ? (
                <span className="ml-auto font-mono text-xs text-muted-foreground tabular-nums">
                  {fmtDur(sessionUpS)}
                </span>
              ) : null}
            </div>
            {tun?.server ? (
              <div
                className="min-w-0 truncate font-mono text-xs text-muted-foreground"
                title={tun.server}
              >
                {t("agent.server")}: {tun.server}
              </div>
            ) : null}
          </CardContent>
        </Card>

        {/* ── 流量 ── */}
        <Card size="sm">
          <CardHeader>
            <CardTitle>{t("agent.traffic")}</CardTitle>
            <CardDescription>
              {conn
                ? `${t("agent.activeConns")} ${conn.active}（HTTP ${conn.http_active} · ${t("agent.fwdShort")} ${conn.forward_active}）`
                : "—"}
            </CardDescription>
          </CardHeader>
          <CardContent className="grid grid-cols-2 gap-3">
            {(
              [
                { label: t("agent.inbound"), total: traf?.to_node_bytes, live: rate?.up },
                { label: t("agent.outbound"), total: traf?.to_client_bytes, live: rate?.down },
              ] as const
            ).map((col) => (
              <div key={col.label} className="min-w-0">
                <div className="truncate text-xs text-muted-foreground" title={col.label}>
                  {col.label}
                </div>
                <div className="font-mono text-lg font-semibold tabular-nums">
                  {fmtBytes(col.total)}
                </div>
                <div className="font-mono text-xs text-success tabular-nums">
                  {col.live !== undefined ? `↓ ${fmtBytes(col.live)}/s` : "—"}
                </div>
              </div>
            ))}
          </CardContent>
        </Card>
      </div>

      {/* ── 明细行：连接/请求累计 ── */}
      {conn ? (
        <Card size="sm">
          <CardContent className="grid grid-cols-2 gap-3 py-3 text-sm sm:grid-cols-4">
            <div>
              <div className="text-xs text-muted-foreground">{t("agent.totalConns")}</div>
              <div className="font-mono font-semibold tabular-nums">{conn.total}</div>
            </div>
            <div>
              <div className="text-xs text-muted-foreground">{t("agent.requests")}</div>
              <div className="font-mono font-semibold tabular-nums">{conn.requests}</div>
            </div>
            <div>
              <div className="text-xs text-muted-foreground">{t("agent.fwdUp")}</div>
              <div className="font-mono font-semibold tabular-nums">
                {fmtBytes(traf?.fwd_up_bytes)}
              </div>
            </div>
            <div>
              <div className="text-xs text-muted-foreground">{t("agent.fwdDown")}</div>
              <div className="font-mono font-semibold tabular-nums">
                {fmtBytes(traf?.fwd_down_bytes)}
              </div>
            </div>
          </CardContent>
        </Card>
      ) : null}

      {/* ── 异常/提示 ── */}
      {tun?.last_error ? (
        <Card size="sm" className="border-warning/40 bg-warning/10">
          <CardContent className="py-3 text-sm">
            <span className="font-medium text-warning">{t("agent.lastError")}: </span>
            <span className="break-all text-muted-foreground">{tun.last_error}</span>
          </CardContent>
        </Card>
      ) : null}

      {!found ? (
        <Card size="sm">
          <CardContent className="py-3 text-sm text-muted-foreground">
            {t("agent.notCreatedHint")}
          </CardContent>
        </Card>
      ) : running && data?.stats_error ? (
        <Card size="sm" className="border-warning/40">
          <CardContent className="flex flex-col gap-1 py-3 text-sm">
            <span className="font-medium text-warning">{t("agent.statsUnreachable")}</span>
            <span className="break-all text-xs text-muted-foreground">
              {data.stats_url} — {data.stats_error}
            </span>
            <span className="text-xs text-muted-foreground">{t("agent.statsHint")}</span>
          </CardContent>
        </Card>
      ) : null}
    </Page>
  );
};

export default Agent;
