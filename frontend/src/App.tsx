import { api, type EnvCheckResult, type SetupStatus } from "@/api";
import EnvBlocked from "@/components/EnvBlocked";
import Layout from "@/components/Layout";
import WindowControls from "@/components/WindowControls";
import PageRouter from "@/components/PageRouter";
import Setup from "@/pages/Setup";
import { ThemeProvider } from "@/components/theme-provider";
import { Toaster } from "@/components/ui/sonner";
import { Spinner } from "@/components/ui/spinner";
import { NavigationProvider } from "@/contexts/NavigationContext";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

// 启动门控：loading 阶段并行做两项探测——
//   ① 基础环境检查（docker compose / SGX 硬件）：失败 → 红色报警阻断页，无法进行任何操作；
//   ② stack 目录是否已初始化且节点已启动过：缺文件 / 身份未就绪 / 容器从未创建
//     （needs_setup || !identity_ready || !node_started）→ 全屏初始化向导（Setup）；
//     全部满足 → 控制台（账户初始化完成但未「运行节点」时刷新仍回向导）。
//   env-check 请求本身异常（如旧后端无此端点）时不阻断，按既有逻辑继续。
type Boot =
  | { state: "loading" }
  | { state: "blocked"; check: EnvCheckResult }
  | { state: "setup"; status: SetupStatus }
  | { state: "app" };

function AppRoot() {
  const { t } = useTranslation();
  const [boot, setBoot] = useState<Boot>({ state: "loading" });

  useEffect(() => {
    let alive = true;
    Promise.allSettled([api.envCheck(), api.setupStatus()]).then(([eRes, sRes]) => {
      if (!alive) return;
      // 环境检查失败（docker/compose 未装、SGX 缺失）→ 阻断页，不提供任何操作
      if (eRes.status === "fulfilled" && !eRes.value.ok) {
        setBoot({ state: "blocked", check: eRes.value });
        return;
      }
      if (sRes.status === "fulfilled") {
        const s = sRes.value;
        // 门控：缺 stack 文件 / 身份未就绪 / 节点从未启动过 → 初始化向导；
        // 三者都满足才进控制台（账户初始化完成但未「运行节点」时刷新不得跳过第三阶段）
        setBoot(s.needs_setup || !s.identity_ready || !s.node_started ? { state: "setup", status: s } : { state: "app" });
      } else {
        // 探测失败（如状态接口异常）回落控制台，由面板自身报错
        setBoot({ state: "app" });
      }
    });
    return () => {
      alive = false;
    };
  }, []);

  if (boot.state === "loading") {
    return (
      // 启动加载态直接落在 body 的 sidebar 底色上（无卡片承载），文字用 sidebar-foreground 系；
      // 无边框窗口需自带最小化/关闭入口，否则加载期间无法关窗
      <div className="flex h-screen flex-col items-center justify-center gap-3 text-sidebar-foreground">
        <WindowControls />
        <Spinner className="size-6" />
        <p className="text-sm text-sidebar-foreground/60">{t("common.loading")}</p>
      </div>
    );
  }

  if (boot.state === "blocked") {
    return <EnvBlocked check={boot.check} />;
  }

  if (boot.state === "setup") {
    return <Setup initial={boot.status} onDone={() => window.location.reload()} />;
  }

  return (
    <NavigationProvider>
      <Layout>
        <Toaster />
        <PageRouter />
      </Layout>
    </NavigationProvider>
  );
}

function App() {
  return (
    <ThemeProvider defaultTheme="light" defaultPalette="aubergine" storageKey="tee-node-loader-theme">
      <AppRoot />
    </ThemeProvider>
  );
}

export default App;