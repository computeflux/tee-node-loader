import { api, type PortSettings } from "@/api";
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
import { Skeleton } from "@/components/ui/skeleton";
import { SaveIcon } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

// 设置页 —— 节点栈宿主端口配置（.env 映射键）。保存 = 写 .env → docker compose up -d
// 重建映射变化的容器（数据卷保留）→ 后端把面板 GQL/RPC/PCCS 目标就地切到新端口。
// UI 面板端口特殊：进程已监听旧端口，仅下次启动生效（表单里有提示）。

const FIELDS: { key: keyof PortSettings; labelKey: string; hintKey?: string }[] = [
  { key: "p2p", labelKey: "settings.portP2p" },
  { key: "rpc", labelKey: "settings.portRpc" },
  { key: "gql", labelKey: "settings.portGql" },
  { key: "local_tunnel", labelKey: "settings.portTunnel" },
  { key: "pccs", labelKey: "settings.portPccs" },
  { key: "ui", labelKey: "settings.portUi", hintKey: "settings.portUiHint" },
];

const Settings = () => {
  const { t } = useTranslation();

  const [ports, setPorts] = useState<PortSettings | null>(null);
  const [envPath, setEnvPath] = useState("");
  const [currentListen, setCurrentListen] = useState("");
  const [loadErr, setLoadErr] = useState("");
  const [saving, setSaving] = useState(false);

  const load = useCallback(async () => {
    try {
      const r = await api.settings();
      if (r.ok && r.ports) {
        setPorts(r.ports);
        setEnvPath(r.env_path ?? "");
        setCurrentListen(r.current_listen ?? "");
        setLoadErr("");
      } else {
        setLoadErr(r.error || `HTTP ${r.ok}`);
      }
    } catch (e) {
      setLoadErr(e instanceof Error ? e.message : String(e));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const save = async () => {
    if (!ports || saving) return;
    setSaving(true);
    try {
      const r = await api.saveSettings(ports);
      if (r.ok) {
        toast.success(t("settings.saved"));
        await load(); // 拉回后端确认值（规范化显示）
      } else {
        toast.error(r.error || t("common.error"));
      }
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Page>
      <PageHeader title={t("settings.title")} description={t("settings.description")} />

      <Card size="sm">
        <CardHeader>
          <CardTitle>{t("settings.portsTitle")}</CardTitle>
          {envPath ? (
            <CardDescription className="font-mono text-xs break-all">
              {t("settings.envPath")}: {envPath}
            </CardDescription>
          ) : null}
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {loadErr ? (
            <div className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {t("common.error")}: {loadErr}
            </div>
          ) : null}

          {!ports && !loadErr ? (
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
              {FIELDS.map((f) => (
                <Skeleton key={f.key} className="h-14" />
              ))}
            </div>
          ) : null}

          {ports ? (
            <>
              <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
                {FIELDS.map((f) => (
                  <div key={f.key} className="flex flex-col gap-1.5">
                    <Label
                      htmlFor={`settings-port-${f.key}`}
                      className="text-xs font-normal text-muted-foreground"
                    >
                      {t(f.labelKey)}
                    </Label>
                    <Input
                      id={`settings-port-${f.key}`}
                      type="number"
                      min={1}
                      max={65535}
                      value={ports[f.key]}
                      onChange={(e) => setPorts({ ...ports, [f.key]: Number(e.target.value) || 0 })}
                      disabled={saving}
                      className="h-8 font-mono text-xs tabular-nums"
                    />
                    {f.hintKey ? (
                      <p className="text-xs text-muted-foreground">
                        {t(f.hintKey, { listen: currentListen || "—" })}
                      </p>
                    ) : null}
                  </div>
                ))}
              </div>

              <div className="flex justify-end">
                <AlertDialog>
                  <AlertDialogTrigger asChild>
                    <Button size="sm" disabled={saving}>
                      <SaveIcon data-icon="inline-start" />
                      {saving ? t("settings.saving") : t("settings.save")}
                    </Button>
                  </AlertDialogTrigger>
                  <AlertDialogContent size="sm">
                    <AlertDialogHeader>
                      <AlertDialogTitle>{t("settings.confirmTitle")}</AlertDialogTitle>
                      <AlertDialogDescription>{t("settings.confirmDetail")}</AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                      <AlertDialogCancel size="sm">{t("common.cancel")}</AlertDialogCancel>
                      <AlertDialogAction size="sm" onClick={() => void save()}>
                        {t("settings.save")}
                      </AlertDialogAction>
                    </AlertDialogFooter>
                  </AlertDialogContent>
                </AlertDialog>
              </div>
            </>
          ) : null}
        </CardContent>
      </Card>
    </Page>
  );
};

export default Settings;