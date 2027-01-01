import type { EnvCheckResult } from "@/api";
import Logo from "@/components/Logo";
import WindowControls from "@/components/WindowControls";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { AlertTriangleIcon, CheckCircle2Icon, XCircleIcon } from "lucide-react";
import { useTranslation } from "react-i18next";

interface EnvBlockedProps {
  check: EnvCheckResult;
}

/** 基础环境检查失败的阻断页（docker compose / SGX 硬件缺失）：
 *  红色报警列出缺失项与修复指引，不提供任何操作入口——修复后刷新重检。 */
const EnvBlocked = ({ check }: EnvBlockedProps) => {
  const { t } = useTranslation();

  return (
    // html/body 全局 overflow:hidden（无边框窗口壳），页面自带滚动容器；
    // m-auto：空间有余时居中，内容超出视口时自动退化为顶对齐并出现滚动条
    <div className="flex h-screen flex-col overflow-y-auto p-6">
      {/* 无边框窗口：阻断页没有 AppHeader，自带最小化/关闭入口 */}
      <WindowControls />
      <div className="m-auto flex w-full max-w-xl flex-col gap-5">
        {/* 品牌头（与初始化向导同一套视觉语言） */}
        <div className="flex items-center justify-center gap-3 text-white">
          <span className="relative flex size-20 shrink-0 items-center justify-center border border-sidebar-foreground/25 bg-stripes before:pointer-events-none before:absolute before:inset-x-0 before:top-0 before:h-px before:animate-[brand-scan_1.8s_ease-in-out_infinite_alternate] before:bg-[color-mix(in_oklab,var(--sidebar),white_40%)] before:shadow-[0_0_6px_color-mix(in_oklab,var(--sidebar-foreground)_28%,transparent)] before:content-['']">
            <Logo className="w-14" />
          </span>
          <div className="flex flex-col leading-[1.1]">
            <span className="text-3xl font-semibold tracking-tight">Computeflux</span>
            <span className="text-2xl font-semibold tracking-tight">Minter</span>
          </div>
        </div>

        <Card className="border-destructive/50">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-destructive">
              <AlertTriangleIcon className="size-5 shrink-0" />
              {t("envBlocked.title")}
            </CardTitle>
            <CardDescription>{t("envBlocked.subtitle")}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-1">
            {check.items.map((it) => (
              // 检查项 name 固定且互不重复（prereq RunBase/Run 每项一个名字），作稳定键
              <div
                key={it.name}
                className="flex items-start gap-2 border-b border-dashed py-1.5 text-sm last:border-0"
              >
                {it.ok ? (
                  <CheckCircle2Icon className="mt-0.5 size-4 shrink-0 text-success" />
                ) : (
                  <XCircleIcon className="mt-0.5 size-4 shrink-0 text-destructive" />
                )}
                <div className="min-w-0">
                  <span className={it.ok ? "font-medium" : "font-medium text-destructive"}>
                    {it.name}
                  </span>
                  {it.detail ? (
                    <div className="text-xs break-all whitespace-pre-wrap text-muted-foreground">
                      {it.detail}
                    </div>
                  ) : null}
                </div>
              </div>
            ))}
            <p className="pt-2 text-xs text-muted-foreground">{t("envBlocked.refreshHint")}</p>
          </CardContent>
        </Card>
      </div>
    </div>
  );
};

export default EnvBlocked;
