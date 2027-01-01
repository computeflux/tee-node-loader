import AppHeader from "@/components/AppHeader";
import ResizeHandles from "@/components/ResizeHandles";
import Sidebar from "@/components/Sidebar";
import { cn } from "@/lib/utils";
import type React from "react";
import { useEffect, useState } from "react";

// 与 token-client Layout 同构：ResizeHandles + Sidebar + (AppHeader | main 内容区)。
// 差异：token-client 用 GetPlatform binding + serverMode 判断 Linux 边框/阴影，
// loader 改为 UA 嗅探 + wails runtime 探测（serve 浏览器模式无窗口装饰）。

/** 桌面应用判定：wails 会向页面注入 window.runtime；serve 模式（浏览器）没有。 */
const detectDesktop = () => typeof window !== "undefined" && !!(window as unknown as { runtime?: unknown }).runtime;
const detectLinux = () =>
  typeof navigator !== "undefined" && /Linux/i.test(navigator.platform || navigator.userAgent) && !/Android/i.test(navigator.userAgent);

interface LayoutProps {
  children: React.ReactNode;
}

const Layout: React.FC<LayoutProps> = ({ children }) => {
  const [linux, setLinux] = useState(false);
  const [desktop, setDesktop] = useState(false);

  useEffect(() => {
    setLinux(detectLinux());
    setDesktop(detectDesktop());
  }, []);

  return (
    <div
      className={cn(
        "flex h-screen overflow-hidden",
        desktop && linux && "shadow-2xl",
        desktop && linux && "border border-window-border",
      )}
    >
      {/* 原生 resize 手柄（最小宽高由 Go 端 MinWidth/MinHeight 约束）；浏览器模式调用被 try/catch 吞掉 */}
      <ResizeHandles />
      <Sidebar />
      <div className="flex min-w-0 flex-1 flex-col">
        <AppHeader />
        <main className="relative m-2 mt-0 min-h-0 flex-1 overflow-y-auto rounded-[15px] bg-background">
          <div className="relative min-h-full">{children}</div>
        </main>
      </div>
    </div>
  );
};

export default Layout;
