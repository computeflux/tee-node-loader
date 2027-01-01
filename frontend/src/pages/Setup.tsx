import {
  type AccountInfo,
  type AccountResult,
  type InitResult,
  type RelayBalance,
  type SetupPorts,
  type SetupStatus,
  api,
} from "@/api";
import Logo from "@/components/Logo";
import WindowControls from "@/components/WindowControls";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import {
  AlertTriangleIcon,
  CheckCircle2Icon,
  CheckIcon,
  CopyIcon,
  WalletIcon,
  XCircleIcon,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

// 端口字段顺序 = 后端顺延处理顺序；面板 UI 端口不可设置，不在列表中
const PORT_FIELDS: { key: keyof SetupPorts; labelKey: string }[] = [
  { key: "p2p", labelKey: "setup.portP2p" },
  { key: "rpc", labelKey: "setup.portRpc" },
  { key: "gql", labelKey: "setup.portGql" },
  { key: "local_tunnel", labelKey: "setup.portTunnel" },
  { key: "pccs", labelKey: "setup.portPccs" },
];

// 向导三阶段：配置参数 → 初始化节点账户（充值门控）→ 运行节点
type Stage = "config" | "account" | "start";
const STAGE_ORDER: Stage[] = ["config", "account", "start"];

interface SetupProps {
  initial: SetupStatus;
  /** setup 成功后回调（整页 reload 重新走门控进入控制台） */
  onDone: () => void;
}

/** 初始化向导：节点未初始化/身份未就绪时的首个页面。
 *  ① 配置参数：选目录/环境/端口，从二进制生成 genesis.json + docker-compose.yml + .env；
 *  ② 初始化节点账户：引导运行容器提取 TEE 密封的节点身份（Ed25519 中继链账户），
 *     主链注册交易（map_account）需要余额——展示账户并提示充值，未充值则停止容器等待；
 *  ③ 运行节点：compose up -d 拉起 tee-node，成功后进入控制台。 */
const Setup = ({ initial, onDone }: SetupProps) => {
  const { t } = useTranslation();
  // stack 文件已生成但身份未就绪（中途重开）→ 直接从账户阶段继续
  const [stage, setStage] = useState<Stage>(initial.needs_setup ? "config" : "account");
  const [dir, setDir] = useState(initial.default_dir || ".");
  const [env, setEnv] = useState(initial.default_env || "");
  const [ports, setPorts] = useState<SetupPorts>({ ...initial.ports });
  const [submitting, setSubmitting] = useState(false);
  const [result, setResult] = useState<InitResult | null>(null);
  const [accLoading, setAccLoading] = useState(false);
  const [accResult, setAccResult] = useState<AccountResult | null>(null);
  const [starting, setStarting] = useState(false);
  const [initResult, setInitResult] = useState<InitResult | null>(null);

  const anyAvailable = initial.envs.some((e) => e.available);
  const stageIdx = STAGE_ORDER.indexOf(stage);

  const submit = async () => {
    setSubmitting(true);
    try {
      const r = await api.setup({ dir, chain_env: env, ports });
      setResult(r);
    } catch (e) {
      setResult({
        ok: false,
        steps: [
          {
            name: t("common.error"),
            detail: e instanceof Error ? e.message : String(e),
            ok: false,
          },
        ],
      });
    } finally {
      setSubmitting(false);
    }
  };

  /** 第二阶段「初始化节点账户」：引导运行容器提取 TEE 密封身份（耗时较长：enclave 加载 + 主链连接观察） */
  const initAccount = useCallback(async () => {
    setAccLoading(true);
    try {
      const r = await api.accountInit();
      setAccResult(r);
    } catch (e) {
      setAccResult({
        ok: false,
        steps: [
          {
            name: t("common.error"),
            detail: e instanceof Error ? e.message : String(e),
            ok: false,
          },
        ],
      });
    } finally {
      setAccLoading(false);
    }
  }, [t]);

  // 刷新回到「节点账户」阶段：身份已存在时自动重跑 account-init（秒级——直接加载
  // sealed 密钥，不重新生成），立即恢复地址与余额轮询展示，无需手动再点按钮。
  // ref 护栏防 React.StrictMode 双调用重复触发 compose run。
  const autoInitRan = useRef(false);
  useEffect(() => {
    if (stage !== "account" || !initial.identity_ready || accResult) return;
    if (autoInitRan.current) return;
    autoInitRan.current = true;
    void initAccount();
  }, [stage, initial.identity_ready, accResult, initAccount]);

  /** 第三阶段「启动节点」：复用 /api/init（genesis 已就位 → compose up -d tee-node）；成功直接进控制台 */
  const startNode = async () => {
    setStarting(true);
    try {
      const r = await api.init();
      if (r.ok) {
        onDone();
        return;
      }
      setInitResult(r);
    } catch (e) {
      setInitResult({
        ok: false,
        steps: [
          {
            name: t("common.error"),
            detail: e instanceof Error ? e.message : String(e),
            ok: false,
          },
        ],
      });
    } finally {
      setStarting(false);
    }
  };

  const stepRows = (r: InitResult) => (
    <>
      {r.steps.map((s) => (
        // 步骤名各阶段固定且不重复（nodeinit/handleSetup 逐个 add），作稳定键
        <div
          key={s.name}
          className="flex items-start gap-2 border-b border-dashed py-1.5 text-sm last:border-0"
        >
          {s.ok ? (
            <CheckCircle2Icon className="mt-0.5 size-4 shrink-0 text-success" />
          ) : (
            <XCircleIcon className="mt-0.5 size-4 shrink-0 text-destructive" />
          )}
          <div className="min-w-0">
            <span className="font-medium">{s.name}</span>
            {s.detail ? (
              <div className="text-xs break-all whitespace-pre-wrap text-muted-foreground">
                {s.detail}
              </div>
            ) : null}
          </div>
        </div>
      ))}
      {r.hint ? <div className="text-xs text-muted-foreground">{r.hint}</div> : null}
    </>
  );

  /** 身份条目行：标签 + 等宽值 + 复制按钮 */
  const identityRow = (label: string, value?: string) =>
    value ? (
      <div className="flex flex-col gap-0.5">
        <span className="text-xs text-muted-foreground">{label}</span>
        <CopyValue value={value} />
      </div>
    ) : null;

  const info = accResult?.info;

  // 中继链余额检测：「节点账户」阶段停留期间轮询链上 free 余额（~15s），
  // 充值到账自动刷新；达到 .env RELAY_MIN_BALANCE 门槛后才放行「运行节点」。
  const [relayBal, setRelayBal] = useState<RelayBalance | null>(null);
  const [relayErr, setRelayErr] = useState("");
  const relayAddr = info?.ed25519;
  useEffect(() => {
    if (!relayAddr || stage !== "account") return;
    let alive = true;
    const poll = async () => {
      try {
        const r = await api.relayBalance(relayAddr);
        if (!alive) return;
        if (r.ok) {
          setRelayBal(r);
          setRelayErr("");
        } else {
          setRelayErr(r.error || "unknown error");
        }
      } catch (e) {
        if (alive) setRelayErr(e instanceof Error ? e.message : String(e));
      }
    };
    void poll();
    const timer = window.setInterval(poll, 15000);
    return () => {
      alive = false;
      window.clearInterval(timer);
    };
  }, [relayAddr, stage]);

  return (
    // html/body 全局 overflow:hidden（无边框窗口壳），页面自带滚动容器；
    // m-auto：空间有余时居中，内容超出视口时自动退化为顶对齐并出现滚动条（顶部不会被裁掉）
    <div className="flex h-screen flex-col overflow-y-auto p-6">
      {/* 无边框窗口：向导页没有 AppHeader，自带最小化/关闭入口 */}
      <WindowControls />
      <div className="m-auto flex w-full max-w-xl flex-col gap-5">
        {/* 品牌头（与控制台侧栏同一套视觉语言）：整块 text-white，右侧两行文字与 logo 标记同色；
            砖带扫描光束（与侧栏同一 @keyframes brand-scan，百分比行程自适应砖高） */}
        <div className="flex items-center justify-center gap-3 text-white">
          <span className="relative flex size-20 shrink-0 items-center justify-center border border-sidebar-foreground/25 bg-stripes before:pointer-events-none before:absolute before:inset-x-0 before:top-0 before:h-px before:animate-[brand-scan_1.8s_ease-in-out_infinite_alternate] before:bg-[color-mix(in_oklab,var(--sidebar),white_40%)] before:shadow-[0_0_6px_color-mix(in_oklab,var(--sidebar-foreground)_28%,transparent)] before:content-['']">
            <Logo className="w-14" />
          </span>
          <div className="flex flex-col leading-[1.1]">
            <span className="text-3xl font-semibold tracking-tight">Computeflux</span>
            <span className="text-2xl font-semibold tracking-tight">Minter</span>
          </div>
        </div>

        {/* 阶段指示器：① 配置参数 → ② 节点账户 → ③ 运行节点。
            指示器在卡片外、直接落在 body 的 sidebar 底色上——必须用 sidebar-foreground 系
            token（前景色系 text-foreground/text-primary 在浅色主题下是黑/同色紫，会隐形） */}
        <div className="flex items-center gap-2" aria-hidden>
          {STAGE_ORDER.map((s, i) => (
            <div key={s} className="flex flex-1 items-center gap-2 last:flex-none">
              <span
                className={`flex size-6 shrink-0 items-center justify-center rounded-full border text-xs font-medium ${
                  i < stageIdx
                    ? "border-sidebar-foreground/45 bg-sidebar-foreground/10 text-sidebar-foreground"
                    : i === stageIdx
                      ? "border-sidebar-foreground bg-sidebar-foreground text-sidebar"
                      : "border-sidebar-foreground/25 text-sidebar-foreground/55"
                }`}
              >
                {i < stageIdx ? <CheckIcon className="size-3.5" /> : i + 1}
              </span>
              <span
                className={`text-xs whitespace-nowrap ${
                  i === stageIdx
                    ? "font-medium text-sidebar-foreground"
                    : "text-sidebar-foreground/60"
                }`}
              >
                {t(`setup.stage.${s}`)}
              </span>
              {i < STAGE_ORDER.length - 1 ? (
                <span className="h-px flex-1 bg-sidebar-foreground/15" />
              ) : null}
            </div>
          ))}
        </div>

        <Card>
          {stage === "config" && (
            <>
              <CardHeader>
                <CardTitle>{t("setup.title")}</CardTitle>
                <CardDescription>{t("setup.subtitle")}</CardDescription>
              </CardHeader>
              <CardContent className="flex flex-col gap-4">
                {/* 目录 */}
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="setup-dir">{t("setup.dir")}</Label>
                  <Input
                    id="setup-dir"
                    value={dir}
                    onChange={(e) => setDir(e.target.value)}
                    disabled={submitting || result?.ok}
                    spellCheck={false}
                    className="font-mono text-xs"
                  />
                  <p className="text-xs text-muted-foreground">{t("setup.dirHint")}</p>
                </div>

                {/* 环境（CHAIN_ENV；genesis 按环境内嵌在二进制里） */}
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="setup-env">{t("setup.env")}</Label>
                  <Select value={env} onValueChange={setEnv} disabled={submitting || result?.ok}>
                    <SelectTrigger id="setup-env" className="w-full">
                      <SelectValue placeholder={t("setup.env")} />
                    </SelectTrigger>
                    <SelectContent>
                      {initial.envs.map((e) => (
                        <SelectItem key={e.key} value={e.key} disabled={!e.available}>
                          {t(`setup.envLabel.${e.key}`, { defaultValue: e.key })}
                          {e.available ? null : ` · ${t("setup.envUnavailable")}`}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  {!anyAvailable ? (
                    <p className="text-xs text-destructive">{t("setup.noGenesis")}</p>
                  ) : null}
                </div>

                {/* 端口 */}
                <div className="flex flex-col gap-2">
                  <Label>{t("setup.portsTitle")}</Label>
                  <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
                    {PORT_FIELDS.map((f) => (
                      <div key={f.key} className="flex flex-col gap-1">
                        <Label
                          htmlFor={`setup-port-${f.key}`}
                          className="text-xs font-normal text-muted-foreground"
                        >
                          {t(f.labelKey)}
                        </Label>
                        <Input
                          id={`setup-port-${f.key}`}
                          type="number"
                          min={1}
                          max={65535}
                          value={ports[f.key]}
                          onChange={(e) =>
                            setPorts({ ...ports, [f.key]: Number(e.target.value) || 0 })
                          }
                          disabled={submitting || result?.ok}
                          className="h-8 font-mono text-xs tabular-nums"
                        />
                      </div>
                    ))}
                  </div>
                </div>

                {/* 提交 / 结果 */}
                {!result ? (
                  <Button
                    className="w-full"
                    onClick={submit}
                    disabled={submitting || !env || !anyAvailable}
                  >
                    {submitting ? (
                      <>
                        <Spinner data-icon="inline-start" />
                        {t("setup.submitting")}
                      </>
                    ) : (
                      t("setup.submit")
                    )}
                  </Button>
                ) : (
                  <div className="flex flex-col gap-3 border-t pt-3">
                    {stepRows(result)}
                    {result.ok ? (
                      <Button className="w-full" onClick={() => setStage("account")}>
                        {t("setup.nextAccount")}
                      </Button>
                    ) : (
                      <Button
                        variant="outline"
                        className="w-full"
                        onClick={() => setResult(null)}
                        disabled={submitting}
                      >
                        {t("setup.retry")}
                      </Button>
                    )}
                  </div>
                )}
              </CardContent>
            </>
          )}

          {stage === "account" && (
            <>
              <CardHeader>
                <CardTitle>{t("setup.accountTitle")}</CardTitle>
                <CardDescription>{t("setup.accountDesc")}</CardDescription>
              </CardHeader>
              <CardContent className="flex flex-col gap-4">
                {!accResult ? (
                  <Button className="w-full" onClick={initAccount} disabled={accLoading}>
                    {accLoading ? (
                      <>
                        <Spinner data-icon="inline-start" />
                        {t("setup.accountRunning")}
                      </>
                    ) : (
                      t("setup.initAccount")
                    )}
                  </Button>
                ) : (
                  <div className="flex flex-col gap-3">
                    {stepRows(accResult)}
                    {info ? (
                      <>
                        {/* 身份面板：中继链账户（充值到此）+ 验证者/ETH/BLS 地址 */}
                        <div className="flex flex-col gap-2.5 rounded-lg border bg-muted/40 p-3">
                          {identityRow(t("setup.relayAccount"), info.ed25519)}
                          {identityRow(t("setup.validatorAddress"), info.validator)}
                          {identityRow(t("setup.ethAddress"), info.eth)}
                          {identityRow(
                            t("setup.chainEnv"),
                            [info.chain_env, info.network_label].filter(Boolean).join(" · "),
                          )}
                        </div>

                        {/* 中继链余额：轮询 on-chain free 余额，充值到账自动刷新；门槛未达到时禁用下一步 */}
                        <div
                          className={`flex items-start gap-2 rounded-lg border p-3 text-sm ${
                            relayErr
                              ? "border-destructive/40 bg-destructive/10"
                              : relayBal && relayBal.balance_raw !== "0" && relayBal.sufficient
                                ? "border-success/40 bg-success/10"
                                : "border-warning/40 bg-warning/10"
                          }`}
                        >
                          <WalletIcon className="mt-0.5 size-4 shrink-0" />
                          <div className="flex min-w-0 flex-col gap-0.5 text-xs">
                            <span className="text-sm font-medium">
                              {t("setup.balanceLabel")}
                              {relayBal ? `：${relayBal.balance_formatted}` : ""}
                            </span>
                            <span className="text-muted-foreground">
                              {relayErr
                                ? t("setup.balanceError", { error: relayErr })
                                : !relayBal
                                  ? t("setup.balanceQuerying")
                                  : relayBal.balance_raw === "0"
                                    ? t("setup.balanceZero")
                                    : !relayBal.sufficient
                                      ? t("setup.balanceInsufficient", {
                                          min: relayBal.min_formatted ?? "",
                                        })
                                      : t("setup.balanceOk", { network: relayBal.network ?? "" })}
                            </span>
                          </div>
                        </div>

                        {/* 充值门控：主链注册交易（map_account）需要账户余额；正式「启动节点」时自动提交 */}
                        <div className="flex items-start gap-2 rounded-lg border border-warning/40 bg-warning/10 p-3 text-sm">
                          <AlertTriangleIcon className="mt-0.5 size-4 shrink-0 text-warning" />
                          <div className="flex flex-col gap-1 text-xs">
                            <span className="text-sm font-medium text-warning">
                              {t("setup.topupRequired")}
                            </span>
                            <span className="text-muted-foreground">
                              {t("setup.topupHint", {
                                chain: info.network_label || info.chain_env || "",
                              })}
                            </span>
                          </div>
                        </div>

                        <Button
                          className="w-full"
                          onClick={() => setStage("start")}
                          disabled={!!relayBal && !relayBal.sufficient}
                        >
                          {t("setup.toStart")}
                        </Button>
                      </>
                    ) : (
                      <Button
                        variant="outline"
                        className="w-full"
                        onClick={initAccount}
                        disabled={accLoading}
                      >
                        {t("setup.retry")}
                      </Button>
                    )}
                  </div>
                )}
              </CardContent>
            </>
          )}

          {stage === "start" && (
            <>
              <CardHeader>
                <CardTitle>{t("setup.startTitle")}</CardTitle>
                <CardDescription>{t("setup.startDesc")}</CardDescription>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                {result?.steps ? stepRows(result) : null}
                {!initResult ? (
                  <Button className="w-full" onClick={startNode} disabled={starting}>
                    {starting ? (
                      <>
                        <Spinner data-icon="inline-start" />
                        {t("setup.starting")}
                      </>
                    ) : (
                      t("setup.startNode")
                    )}
                  </Button>
                ) : (
                  <>
                    {stepRows(initResult)}
                    {/* 启动失败：只能重试，不提供跳过入口——节点启动成功后才自动进控制台 */}
                    <Button className="w-full" onClick={startNode} disabled={starting}>
                      {starting ? (
                        <>
                          <Spinner data-icon="inline-start" />
                          {t("setup.starting")}
                        </>
                      ) : (
                        t("setup.retry")
                      )}
                    </Button>
                  </>
                )}
              </CardContent>
            </>
          )}
        </Card>
      </div>
    </div>
  );
};

/** 等宽地址值 + 复制按钮（复制成功短暂显示 ✓） */
const CopyValue = ({ value }: { value: string }) => {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      /* webview 剪贴板不可用时静默失败——值仍可选中复制 */
    }
  };
  return (
    <div className="flex items-start gap-1.5">
      <code className="min-w-0 flex-7 font-mono text-xs break-all select-all">{value}</code>
      <Button
        variant="ghost"
        size="icon"
        className="size-6 shrink-0"
        title={copied ? t("setup.copied") : t("setup.copy")}
        aria-label={t("setup.copy")}
        onClick={copy}
      >
        {copied ? (
          <CheckIcon className="size-3.5 text-success" />
        ) : (
          <CopyIcon className="size-3.5" />
        )}
      </Button>
    </div>
  );
};

export default Setup;
