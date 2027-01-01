import { api, type SubnetStatusResult, peekSubnetStatus } from "@/api";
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
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { cn } from "@/lib/utils";
import { RefreshCwIcon } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

// 链上操作页 —— loader 用 owner 账户（.env OWNER_SEED）直接签名提交 Subnet 合约业务操作。
//
// 权限模型（见 revive-contract/revives/Subnet/src/contract.rs）：
//   - secret_register / update / deposit / unmortgage / delete：owner 门禁（caller==owner）
//   - validator_join / validator_delete：仅 gov / 侧链多签，本页不提供
//   - secret_deposit 为 payable（交易携带原生 value）；unmortgage 会把质押退还给 owner
//
// ⚠️ owner 账户需有原生币余额（手续费 + 质押）。提交后会重新拉取状态，以链上记录为准。

const Subnet = () => {
  const { t } = useTranslation();

  // 先渲染缓存的旧数据，再后台刷新（避免切页/重挂载空白等待）
  const [status, setStatus] = useState<SubnetStatusResult | null>(() => peekSubnetStatus());
  const [loading, setLoading] = useState(() => !peekSubnetStatus());
  // 手动刷新的 loading（与首屏 loading 分开：刷新时保留已渲染内容，只转按钮图标）
  const [refreshing, setRefreshing] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);

  const [name, setName] = useState("");
  const [ip, setIp] = useState("");
  const [port, setPort] = useState(30150);
  const [amount, setAmount] = useState("");

  const load = useCallback(async (force = false) => {
    if (force) setRefreshing(true);
    try {
      const r = await api.subnetStatus(force);
      setStatus(r);
    } catch (e) {
      setStatus({ ok: false, error: e instanceof Error ? e.message : String(e) });
    } finally {
      setLoading(false);
      if (force) setRefreshing(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const rec = status?.record;
  const registered = !!rec?.registered;
  const sid = rec?.id;
  const needId = !registered || sid === undefined;
  const identity = status?.identity;
  // 本节点 owner 不是当前 owner 账户 → 只能查看，下方操作面板置灰禁用
  const notOwner = !!rec && !rec.owned;

  const runOp = async (op: string, params: Record<string, unknown>, successKey: string) => {
    if (busy) return;
    setBusy(op);
    try {
      const r = await api.subnetOp(op, params);
      if (r.ok) {
        toast.success(t(successKey));
        await load();
      } else {
        toast.error(r.error || t("common.error"));
      }
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(null);
    }
  };

  const doRegister = () => {
    if (!name.trim() || !ip.trim()) {
      toast.error(t("subnet.needNameIp"));
      return;
    }
    void runOp("register", { name: name.trim(), ip: ip.trim(), port }, "subnet.registered");
  };

  const doUpdate = () => {
    if (needId || notOwner) return;
    if (!name.trim() || !ip.trim()) {
      toast.error(t("subnet.needNameIp"));
      return;
    }
    void runOp("update", { id: sid, name: name.trim(), ip: ip.trim(), port }, "subnet.updated");
  };

  const doDeposit = () => {
    if (needId || notOwner) return;
    if (!amount.trim()) {
      toast.error(t("subnet.needAmount"));
      return;
    }
    void runOp("deposit", { id: sid, amount: amount.trim() }, "subnet.deposited");
  };

  const doUnmortgage = () => {
    if (needId || notOwner) return;
    if (!amount.trim()) {
      toast.error(t("subnet.needAmount"));
      return;
    }
    void runOp("unmortgage", { id: sid, amount: amount.trim() }, "subnet.unmortgaged");
  };

  const doDelete = () => {
    if (needId || notOwner) return;
    void runOp("delete", { id: sid }, "subnet.deleted");
  };

  const errText = status && !status.ok ? status.error : "";

  return (
    <Page>
      <PageHeader title={t("subnet.title")} description={t("subnet.description")} />

      {/* ── owner / 节点状态 ── */}
      <Card size="sm">
        <CardHeader>
          <div className="flex items-center justify-between gap-2">
            <CardTitle>{t("subnet.statusTitle")}</CardTitle>
            <Button
              variant="ghost"
              size="sm"
              onClick={() => void load(true)}
              disabled={loading || refreshing}
            >
              <RefreshCwIcon
                data-icon="inline-start"
                className={loading || refreshing ? "animate-spin" : ""}
              />
              {t("subnet.refresh")}
            </Button>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {errText ? (
            <div className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {t("common.error")}: {errText}
            </div>
          ) : null}

          {status?.warning ? (
            <div className="rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-sm">
              {status.warning}
            </div>
          ) : null}

          {!loading && !errText && status?.ok ? (
            <>
              <dl className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field label={t("subnet.ownerLabel")} value={status.owner || "—"} mono />
                <Field label={t("subnet.ownerBalance")} value={status.owner_balance || "—"} />
                <Field label={t("subnet.fieldRegistered")} value={registered ? t("subnet.yes") : t("subnet.no")} />
                <Field label={t("subnet.fieldId")} value={registered && rec ? String(rec.id) : "—"} mono />
                <Field label={t("subnet.fieldName")} value={rec?.name || "—"} />
                <Field label={t("subnet.fieldStatus")} value={rec ? String(rec.status) : "—"} mono />
                <Field
                  label={t("subnet.fieldMortgage")}
                  value={status.mortgage_formatted || "0"}
                  mono
                />
                <Field
                  label={t("subnet.fieldValidator")}
                  value={rec ? (rec.is_validator ? t("subnet.yes") : t("subnet.no")) : "—"}
                />
                <Field
                  label={t("subnet.fieldOwned")}
                  value={rec ? (rec.owned ? t("subnet.yes") : t("subnet.no")) : "—"}
                />
              </dl>
              {rec && !rec.owned ? (
                <div className="rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs">
                  {t("subnet.notOwnerHint")}
                </div>
              ) : null}
              <p className="text-xs text-muted-foreground">{t("subnet.ownerTopupHint")}</p>
            </>
          ) : null}
        </CardContent>
      </Card>

      {/* ── 全部节点列表（按 validator_id 定位本节点）── */}
      <Card size="sm">
        <CardHeader>
          <CardTitle>{t("subnet.nodesTitle")}</CardTitle>
          <CardDescription>{t("subnet.nodesDesc")}</CardDescription>
        </CardHeader>
        <CardContent>
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-border/60 text-left text-xs text-muted-foreground">
                  <th className="py-1.5 pr-3 font-medium">{t("subnet.colId")}</th>
                  <th className="py-1.5 pr-3 font-medium">{t("subnet.colName")}</th>
                  <th className="py-1.5 pr-3 font-medium">{t("subnet.colValidatorId")}</th>
                  <th className="py-1.5 pr-3 font-medium">{t("subnet.colAddress")}</th>
                  <th className="py-1.5 pr-3 font-medium">{t("subnet.colStatus")}</th>
                  <th className="py-1.5 font-medium">{t("subnet.colRole")}</th>
                </tr>
              </thead>
              <tbody>
                {(status?.nodes ?? []).map((n) => {
                  const isOwn = !!identity && n.validator_id === identity.ed25519;
                  return (
                    <tr
                      key={n.id}
                      className={cn(
                        "border-b border-border/50 last:border-0",
                        isOwn && "bg-primary/5",
                      )}
                    >
                      <td className="py-1.5 pr-3 font-medium tabular-nums">{n.id}</td>
                      <td className="py-1.5 pr-3">
                        {n.name || "—"}
                        {isOwn ? (
                          <span className="ml-1.5 text-xs text-primary">· {t("subnet.ownBadge")}</span>
                        ) : null}
                      </td>
                      <td className="py-1.5 pr-3 font-mono text-xs">{shortAddr(n.validator_id)}</td>
                      <td className="py-1.5 pr-3 font-mono text-xs">
                        {n.ip || "—"}:{n.port}
                      </td>
                      <td className="py-1.5 pr-3 tabular-nums text-muted-foreground">{n.status}</td>
                      <td className="py-1.5">
                        {n.is_validator
                          ? t("subnet.colRoleValidator")
                          : t("subnet.colRoleNode")}
                      </td>
                    </tr>
                  );
                })}
                {(status?.nodes ?? []).length === 0 ? (
                  <tr>
                    <td className="py-1 text-muted-foreground" colSpan={6}>
                      {t("subnet.nodesEmpty")}
                    </td>
                  </tr>
                ) : null}
              </tbody>
            </table>
          </div>
        </CardContent>
      </Card>

      {/* ── 节点身份（secret_register 入参）── */}
      <Card size="sm">
        <CardHeader>
          <CardTitle>{t("subnet.identityTitle")}</CardTitle>
          <CardDescription>{t("subnet.identityDesc")}</CardDescription>
        </CardHeader>
        <CardContent>
          {identity ? (
            <dl className="grid grid-cols-1 gap-3">
              <Field label={t("subnet.ed25519Label")} value={identity.ed25519 || "—"} mono />
              <Field label={t("subnet.p2pKeyLabel")} value={identity.p2p_key || "—"} mono />
              <Field label={t("subnet.blsLabel")} value={identity.bls || "—"} mono />
            </dl>
          ) : (
            <p className="text-sm text-muted-foreground">{t("subnet.identityMissing")}</p>
          )}
        </CardContent>
      </Card>

      {/* ── 注册 / 更新 ── */}
      <Card size="sm" className={cn(notOwner && "opacity-50")}>
        <CardHeader>
          <CardTitle>{registered ? t("subnet.identityUpdateTitle") : t("subnet.identityRegisterTitle")}</CardTitle>
          <CardDescription>{t("subnet.registerHint")}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="subnet-name" className="text-xs font-normal text-muted-foreground">
                {t("subnet.nameLabel")}
              </Label>
              <Input
                id="subnet-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                disabled={busy !== null || notOwner}
                maxLength={64}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="subnet-ip" className="text-xs font-normal text-muted-foreground">
                {t("subnet.ipLabel")}
              </Label>
              <Input
                id="subnet-ip"
                value={ip}
                onChange={(e) => setIp(e.target.value)}
                disabled={busy !== null || notOwner}
                placeholder="1.2.3.4 / example.com"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="subnet-port" className="text-xs font-normal text-muted-foreground">
                {t("subnet.portLabel")}
              </Label>
              <Input
                id="subnet-port"
                type="number"
                min={1}
                max={65535}
                value={port}
                onChange={(e) => setPort(Number(e.target.value) || 0)}
                disabled={busy !== null || notOwner}
                className="font-mono tabular-nums"
              />
            </div>
          </div>
          <div className="flex justify-end">
            {registered ? (
              <Button size="sm" onClick={doUpdate} disabled={busy !== null || needId || notOwner}>
                {busy === "update" ? <Spinner data-icon="inline-start" /> : null}
                {busy === "update" ? t("subnet.submitting") : t("subnet.update")}
              </Button>
            ) : (
              <Button size="sm" onClick={doRegister} disabled={busy !== null || !identity || notOwner}>
                {busy === "register" ? <Spinner data-icon="inline-start" /> : null}
                {busy === "register" ? t("subnet.submitting") : t("subnet.register")}
              </Button>
            )}
          </div>
          {!identity ? <p className="text-xs text-muted-foreground">{t("subnet.identityMissing")}</p> : null}
        </CardContent>
      </Card>

      {/* ── 质押 / 解冻 / 注销 ── */}
      <Card size="sm" className={cn(notOwner && "opacity-50")}>
        <CardHeader>
          <CardTitle>{t("subnet.stakeTitle")}</CardTitle>
          <CardDescription>{t("subnet.stakeHint")}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="flex flex-col gap-1.5 sm:max-w-xs">
            <Label htmlFor="subnet-amount" className="text-xs font-normal text-muted-foreground">
              {t("subnet.amountLabel")}
            </Label>
            <Input
              id="subnet-amount"
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
              disabled={busy !== null || needId || notOwner}
              placeholder="1.5"
              className="font-mono tabular-nums"
            />
          </div>
          <div className="flex flex-wrap justify-end gap-2">
            <Button size="sm" variant="outline" onClick={doDeposit} disabled={busy !== null || needId || notOwner}>
              {busy === "deposit" ? <Spinner data-icon="inline-start" /> : null}
              {busy === "deposit" ? t("subnet.submitting") : t("subnet.deposit")}
            </Button>
            <AlertDialog>
              <AlertDialogTrigger asChild>
                <Button size="sm" variant="outline" disabled={busy !== null || needId || notOwner}>
                  {busy === "unmortgage" ? <Spinner data-icon="inline-start" /> : null}
                  {busy === "unmortgage" ? t("subnet.submitting") : t("subnet.unmortgage")}
                </Button>
              </AlertDialogTrigger>
              <AlertDialogContent size="sm">
                <AlertDialogHeader>
                  <AlertDialogTitle>{t("subnet.unmortgageConfirmTitle")}</AlertDialogTitle>
                  <AlertDialogDescription>
                    {t("subnet.unmortgageConfirmDetail", { amount })}
                  </AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel size="sm">{t("common.cancel")}</AlertDialogCancel>
                  <AlertDialogAction size="sm" onClick={() => doUnmortgage()}>
                    {t("subnet.unmortgage")}
                  </AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
            <AlertDialog>
              <AlertDialogTrigger asChild>
                <Button size="sm" variant="destructive" disabled={busy !== null || needId || notOwner}>
                  {busy === "delete" ? <Spinner data-icon="inline-start" /> : null}
                  {busy === "delete" ? t("subnet.submitting") : t("subnet.deleteNode")}
                </Button>
              </AlertDialogTrigger>
              <AlertDialogContent size="sm">
                <AlertDialogHeader>
                  <AlertDialogTitle>{t("subnet.deleteConfirmTitle")}</AlertDialogTitle>
                  <AlertDialogDescription>{t("subnet.deleteConfirmDetail")}</AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel size="sm">{t("common.cancel")}</AlertDialogCancel>
                  <AlertDialogAction size="sm" onClick={() => doDelete()}>
                    {t("subnet.deleteNode")}
                  </AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          </div>
          {needId ? <p className="text-xs text-muted-foreground">{t("subnet.needIdHint")}</p> : null}
        </CardContent>
      </Card>
    </Page>
  );
};

// shortAddr 压缩展示用地址（前 8 + … + 后 6）。
function shortAddr(s: string): string {
  if (!s) return "—";
  if (s.length <= 16) return s;
  return `${s.slice(0, 8)}…${s.slice(-6)}`;
}

// Field 状态卡片里的一个「标签 + 值」单元。
function Field({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className={mono ? "text-sm break-all font-mono tabular-nums" : "text-sm"}>{value}</dd>
    </div>
  );
}

export default Subnet;