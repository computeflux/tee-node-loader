import TrafficLights from "@/components/TrafficLights";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { Window } from "@wailsio/runtime";
import { MinusIcon, XIcon } from "lucide-react";
import type React from "react";
import { useEffect, useState } from "react";

// 无边框窗口的角部控制（最小化/关闭）：供没有 Sidebar/AppHeader 的全屏状态使用
// （启动 loading / 环境阻断页 / 初始化向导）——Frameless 窗口没有原生标题栏，
// 缺了它这些页面将无法关闭。serve 浏览器模式（无 wails runtime）自动隐藏；
// macOS 桌面改用 TrafficLights（左上角），其余平台为 AppHeader 同款 Minus/X 按钮（右上角）。

const hasRuntime = () => typeof window !== "undefined" && !!(window as unknown as { runtime?: unknown }).runtime;
const sniffMacOS = () => /Mac|iPhone|iPad/i.test(navigator.platform || navigator.userAgent);

const noDrag = { "--wails-draggable": "no-drag" } as React.CSSProperties;

const WindowControls: React.FC<{ className?: string }> = ({ className }) => {
  const [desktop, setDesktop] = useState(false);
  const [isMacOS, setIsMacOS] = useState(false);

  useEffect(() => {
    setDesktop(hasRuntime());
    setIsMacOS(sniffMacOS());
  }, []);

  if (!desktop) return null;

  return (
    <div className={cn("fixed top-3 z-50", isMacOS ? "left-4" : "right-4", className)} style={noDrag}>
      {isMacOS ? (
        <TrafficLights />
      ) : (
        <div className="flex items-center gap-1">
          <Button
            variant="ghost"
            size="icon-sm"
            className="text-sidebar-foreground/70 hover:bg-sidebar-accent hover:text-sidebar-accent-foreground"
            onClick={() => {
              try {
                Window.Minimise();
              } catch {
                /* ignore */
              }
            }}
            aria-label="Minimize"
          >
            <MinusIcon />
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            className="text-sidebar-foreground/70 hover:bg-sidebar-accent hover:text-sidebar-accent-foreground"
            onClick={() => {
              try {
                Window.Close();
              } catch {
                /* ignore */
              }
            }}
            aria-label="Close"
          >
            <XIcon />
          </Button>
        </div>
      )}
    </div>
  );
};

export default WindowControls;