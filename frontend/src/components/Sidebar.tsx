import { api } from "@/api";
import Logo from "@/components/Logo";
import TrafficLights from "@/components/TrafficLights";
import { Button } from "@/components/ui/button";
import { type Page, useNavigation } from "@/contexts/NavigationContext";
import { cn } from "@/lib/utils";
import { detectWailsDesktop, sniffMacOS } from "@/lib/wails";
import {
  CoinsIcon,
  LayoutDashboardIcon,
  NetworkIcon,
  ScrollTextIcon,
  SettingsIcon,
} from "lucide-react";
import type React from "react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

// 与 token-client Sidebar 同构：顶部 Logo 左 + 应用名右（macOS 加 TrafficLights）、
// ghost Button 导航项、按最长文案动态测宽、底部版本 chip。
// 差异：无 error-log 未读 Badge / 检查更新按钮 / prevent-sleep（loader 无这些能力）；
// 版本号来自 /api/overview 的 version 字段（一次性拉取）。

interface NavItem {
  key: Page;
  icon: React.ElementType;
  labelKey: string;
}

// 节点启动由初始化向导第三阶段 / CLI `loader init` 承担，控制台不再提供「接入网络」入口。
const NAV_ITEMS: NavItem[] = [
  { key: "dashboard", icon: LayoutDashboardIcon, labelKey: "nav.dashboard" },
  { key: "subnet", icon: CoinsIcon, labelKey: "nav.subnet" },
  { key: "agent", icon: NetworkIcon, labelKey: "nav.agent" },
  { key: "node-logs", icon: ScrollTextIcon, labelKey: "nav.nodeLogs" },
  { key: "settings", icon: SettingsIcon, labelKey: "nav.settings" },
];

const SIDEBAR_MIN_WIDTH = 184;
const SIDEBAR_MAX_WIDTH = 240;

// 应用名两行显示（侧栏较窄，单行会截断）；leading 直接设在两行文字自身上，
// 行距收紧到 1.1（leading-tight=1.25 偏松）；品牌名不随语言变化。
function AppName() {
  return (
    <div className="flex min-w-0 flex-col">
      <span className="truncate text-base leading-[1.1] font-semibold tracking-tight">
        Computeflux
      </span>
      <span className="truncate text-sm leading-[1.1] font-semibold tracking-tight text-sidebar-foreground/70">
        Minter
      </span>
    </div>
  );
}

// 品牌区：左右布局——左侧图标砖 size-10：
// 无圆角，斜纹背景（global.css @utility bg-stripes，45° 细线、颜色随
// sidebar-foreground 自适应深浅色）+ 细边框勾勒轮廓；before 伪元素为
// 扫描光束往返扫动（@keyframes brand-scan，HUD 科技感），颜色为 sidebar 底色
// 加白提亮 40%（永远比背景亮一些且保持同色系）；
// 白色标记 w-7 居中；整块为窗口拖拽区。
function Brand({ className }: { className?: string }) {
  return (
    <div
      className={cn("flex shrink-0 items-center gap-3.5 px-4 py-3.5", className)}
      style={{ "--wails-draggable": "drag" } as React.CSSProperties}
    >
      <span className="relative flex size-10 shrink-0 items-center justify-center border border-sidebar-foreground/25 bg-stripes text-white before:pointer-events-none before:absolute before:inset-x-0 before:top-0 before:h-px before:animate-[brand-scan_1.8s_ease-in-out_infinite_alternate] before:bg-[color-mix(in_oklab,var(--sidebar),white_40%)] before:shadow-[0_0_6px_color-mix(in_oklab,var(--sidebar-foreground)_28%,transparent)] before:content-['']">
        <Logo className="w-7" />
      </span>
      <AppName />
    </div>
  );
}

const Sidebar: React.FC = () => {
  const { t } = useTranslation();
  const { currentPage, setCurrentPage } = useNavigation();

  const [desktop, setDesktop] = useState(false);
  const [isMacOS, setIsMacOS] = useState(false);
  const [version, setVersion] = useState("dev");
  const [sidebarWidth, setSidebarWidth] = useState<number | null>(null);
  const rowRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const navRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    let alive = true;
    detectWailsDesktop().then((d) => {
      if (alive) setDesktop(d);
    });
    return () => {
      alive = false;
    };
  }, []);

  useEffect(() => {
    setIsMacOS(sniffMacOS() && desktop);
    api
      .overview()
      .then((d) => setVersion(d.version || "dev"))
      .catch(() => {});
  }, [desktop]);

  const measureItems = NAV_ITEMS.map((item) => ({
    key: item.key,
    icon: item.icon,
    label: t(item.labelKey),
  }));
  const measureKey = measureItems.map((item) => `${item.key}:${item.label}`).join("\u0000");

  // 根据当前语言最长导航文案动态微调侧栏宽度，避免英文截断，中文等略窄。
  // biome-ignore lint/correctness/useExhaustiveDependencies: measureKey 触发语言变化后的重新测量
  useLayoutEffect(() => {
    const updateWidth = () => {
      const maxRowWidth = Math.max(
        0,
        ...rowRefs.current.map((el) => (el ? el.getBoundingClientRect().width : 0)),
      );
      if (maxRowWidth <= 0) return;
      const navStyle = navRef.current ? getComputedStyle(navRef.current) : null;
      const navPadding = navStyle
        ? Number.parseFloat(navStyle.paddingLeft) + Number.parseFloat(navStyle.paddingRight)
        : 16;
      const nextWidth = Math.min(
        SIDEBAR_MAX_WIDTH,
        Math.max(SIDEBAR_MIN_WIDTH, Math.ceil(maxRowWidth + navPadding)),
      );
      setSidebarWidth(nextWidth);
    };
    updateWidth();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(updateWidth);
    for (const el of rowRefs.current) {
      if (el) observer.observe(el);
    }
    return () => observer.disconnect();
  }, [measureKey]);

  return (
    <aside
      className="relative flex w-50 shrink-0 flex-col bg-sidebar text-sidebar-foreground"
      style={sidebarWidth ? { width: sidebarWidth } : undefined}
    >
      {/* 隐藏测量行：预渲染各导航文案取最大宽度 */}
      <div
        aria-hidden="true"
        className="pointer-events-none invisible absolute top-0 left-0 flex w-max flex-col items-start"
      >
        {measureItems.map((item, index) => {
          const Icon = item.icon;
          return (
            <Button
              key={item.key}
              ref={(el) => {
                rowRefs.current[index] = el;
              }}
              variant="ghost"
              tabIndex={-1}
              className="h-9 justify-start gap-2 rounded-xl px-2 font-medium"
            >
              <Icon />
              <span className="truncate">{item.label}</span>
            </Button>
          );
        })}
      </div>

      {isMacOS ? (
        <div className="shrink-0" style={{ "--wails-draggable": "drag" } as React.CSSProperties}>
          <div className="flex h-7 items-center px-4 mt-2">
            <TrafficLights />
          </div>
          <Brand />
        </div>
      ) : (
        <Brand className="pt-4" />
      )}

      <nav
        ref={navRef}
        className="flex flex-1 flex-col gap-1 overflow-y-auto py-3 px-2"
        aria-label="Main"
      >
        {NAV_ITEMS.map((item) => {
          const Icon = item.icon;
          const active = currentPage === item.key;
          return (
            <Button
              key={item.key}
              variant="ghost"
              className={cn(
                "h-9 w-full justify-start gap-2 rounded-xl px-2 font-medium",
                active
                  ? "bg-sidebar-accent text-sidebar-accent-foreground hover:bg-sidebar-accent hover:text-sidebar-accent-foreground dark:bg-sidebar-accent dark:text-sidebar-accent-foreground dark:hover:bg-sidebar-accent"
                  : "hover:bg-sidebar-accent hover:text-sidebar-accent-foreground dark:hover:bg-sidebar-accent",
              )}
              aria-current={active ? "page" : undefined}
              onClick={() => setCurrentPage(item.key)}
            >
              <Icon />
              <span className="truncate">{t(item.labelKey)}</span>
            </Button>
          );
        })}
      </nav>

      <div className="flex flex-col gap-2 p-3">
        <div className="flex items-center justify-between gap-2 rounded-lg border border-sidebar-foreground/15 bg-sidebar-foreground/10 px-2.5 py-2">
          <span className="min-w-0 flex-1 truncate font-mono text-xs font-medium leading-tight text-sidebar-foreground">
            v{version}
          </span>
        </div>
      </div>
    </aside>
  );
};

export default Sidebar;
