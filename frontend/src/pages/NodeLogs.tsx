import { api } from "@/api";
import { Page, PageHeader } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { parseAnsi } from "@/lib/ansi";
import { RefreshCwIcon } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

const WINDOWS: { mins: number; labelKey: string }[] = [
  { mins: 15, labelKey: "nodeLogs.w15" },
  { mins: 60, labelKey: "nodeLogs.w1h" },
  { mins: 360, labelKey: "nodeLogs.w6h" },
  { mins: 1440, labelKey: "nodeLogs.w24" },
];

const NodeLogs = () => {
  const { t } = useTranslation();

  const [windowMins, setWindowMins] = useState(60);
  const [auto, setAuto] = useState(false);
  const [loading, setLoading] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [out, setOut] = useState("");
  const [err, setErr] = useState("");
  const preRef = useRef<HTMLPreElement>(null);

  // ANSI 颜色/修饰解析（docker 日志带 tee-node 的彩色转义码）；仅在日志文本变化时重解析
  const segments = useMemo(() => parseAnsi(out), [out]);

  const load = useCallback(async () => {
    setLoading(true);
    setErr("");
    try {
      const r = await api.logs(windowMins);
      // 失败时后端返回 JSON {ok:false,error}；成功为 text/plain 日志行
      if (r.contentType.includes("json")) {
        try {
          const j = JSON.parse(r.text) as { ok?: boolean; error?: string };
          setErr(j.error || `HTTP ${r.status}`);
          setOut("");
        } catch {
          setErr(`HTTP ${r.status}: ${r.text.slice(0, 300)}`);
          setOut("");
        }
      } else if (r.status !== 200) {
        setErr(`HTTP ${r.status}`);
        setOut(r.text.slice(0, 2000));
      } else {
        setOut(r.text || t("nodeLogs.noLines"));
      }
      setLoaded(true);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
      // 拉取后滚到底部（最新日志）
      requestAnimationFrame(() => {
        const el = preRef.current;
        if (el) el.scrollTop = el.scrollHeight;
      });
    }
    // load 依赖窗口大小与文案：windowMins 变化 → load 标识变化 → 定时器重建（与原行为一致）
  }, [windowMins, t]);

  useEffect(() => {
    if (!auto) return;
    void load();
    const id = setInterval(load, 30_000);
    return () => clearInterval(id);
  }, [auto, load]);

  return (
    <Page>
      <PageHeader title={t("nodeLogs.title")} description={t("nodeLogs.description")}>
        <Select value={String(windowMins)} onValueChange={(v) => setWindowMins(Number(v))}>
          <SelectTrigger className="w-36" aria-label={t("nodeLogs.window")}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {WINDOWS.map((w) => (
              <SelectItem key={w.mins} value={String(w.mins)}>
                {t(w.labelKey)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <span className="flex items-center gap-2 text-sm text-muted-foreground">
          <Switch id="node-logs-auto" checked={auto} onCheckedChange={setAuto} />
          {/* label 显式关联 Switch（button 型控件），点文字也能开关 */}
          <label htmlFor="node-logs-auto" className="cursor-pointer">
            {t("nodeLogs.auto")}
          </label>
        </span>
        <Button variant="outline" size="sm" onClick={load} disabled={loading}>
          {loading ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <RefreshCwIcon data-icon="inline-start" />
          )}
          {t("nodeLogs.load")}
        </Button>
      </PageHeader>

      <Card>
        <CardContent className="flex flex-col gap-3">
          {err ? (
            <div className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {t("common.error")}: {err}
            </div>
          ) : null}

          {!loaded && !err ? (
            <div className="rounded-lg border bg-muted/40 px-4 py-8 text-center text-sm text-muted-foreground">
              {t("nodeLogs.empty")}
            </div>
          ) : null}

          {out ? (
            // 终端视口：固定深色底 + 浅色前景，与 ANSI 调色板（按深色终端设计）匹配，
            // 不受面板浅/深主题影响；其余 UI 仍随主题
            <pre
              ref={preRef}
              className="max-h-[62vh] overflow-auto rounded-lg border bg-[#0c0d12] p-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap text-[#e8e8e8] selection:bg-white/25"
            >
              {segments.map((s, i) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: 解析产物顺序稳定，随 out 整体重建，索引键安全
                <span key={i} style={s.style}>
                  {s.text}
                </span>
              ))}
            </pre>
          ) : null}
        </CardContent>
      </Card>
    </Page>
  );
};

export default NodeLogs;
