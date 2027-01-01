import { LanguageMenu } from "@/components/LanguageMenu";
import { ThemeMenu } from "@/components/ThemeMenu";
import { Button } from "@/components/ui/button";
import { Window } from "@wailsio/runtime";
import { MinusIcon, XIcon } from "lucide-react";
import type React from "react";
import { useEffect, useState } from "react";

// 与 token-client AppHeader 同构：透明 sticky 顶栏 + 拖拽区，右侧仅菜单与窗口按钮。
// 差异：无登录用户区（loader 无 auth）；serve 浏览器模式（无 wails runtime）时
// 窗口按钮自动隐藏；macOS 桌面同样隐藏（侧栏顶部用 TrafficLights）。

const noDrag = { "--wails-draggable": "no-drag" } as React.CSSProperties;

const hasRuntime = () => typeof window !== "undefined" && !!(window as unknown as { runtime?: unknown }).runtime;
const sniffMacOS = () => /Mac|iPhone|iPad/i.test(navigator.platform || navigator.userAgent);

const AppHeader: React.FC = () => {
  const [desktop, setDesktop] = useState(false);
  const [isMacOS, setIsMacOS] = useState(false);

  useEffect(() => {
    setDesktop(hasRuntime());
    setIsMacOS(sniffMacOS());
  }, []);

  return (
    <header
      className="sticky top-0 z-50 flex h-14 shrink-0 text-sidebar-foreground backdrop-blur"
      style={{ "--wails-draggable": "drag" } as React.CSSProperties}
    >
      <div className="mx-auto flex h-full w-full items-center gap-2 px-2">
        <div className="flex min-w-0 flex-1 items-center gap-2" />

        <div className="flex shrink-0 items-center gap-1" style={noDrag}>
          <LanguageMenu />
          <ThemeMenu />

          {desktop && !isMacOS ? (
            <>
              <Button
                variant="ghost"
                size="icon-sm"
                className="hover:bg-sidebar-accent hover:text-sidebar-accent-foreground dark:hover:bg-sidebar-accent"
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
                className="hover:bg-sidebar-accent hover:text-sidebar-accent-foreground dark:hover:bg-sidebar-accent"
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
            </>
          ) : null}
        </div>
      </div>
    </header>
  );
};

export default AppHeader;
