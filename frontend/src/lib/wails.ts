import { Window } from "@wailsio/runtime";

// Wails v3 不注入 window.runtime 全局（JS↔Go 走 fetch POST /wails/runtime，
// 见 @wailsio/runtime/dist/runtime.js），无法同步判断桌面模式——用一次无害的
// runtime 调用做探测：GUI 模式正常 resolve；serve/浏览器模式下该请求打到面板
// FileServer 得 404/405 → reject → false。结果缓存，全应用只探测一次。

let cached: Promise<boolean> | null = null;

export function detectWailsDesktop(): Promise<boolean> {
  if (!cached) {
    cached = Window.IsFullscreen()
      .then(() => true)
      .catch(() => false);
  }
  return cached;
}

export const sniffMacOS = () => /Mac|iPhone|iPad/i.test(navigator.platform || navigator.userAgent);