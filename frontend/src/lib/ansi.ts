// ansi.ts — ANSI 转义解析：把 docker 日志里的颜色/文字修饰序列（SGR）渲染成终端样式。
//
// tee-node 的日志函数（LogWithRed/Yellow/…）直接向 stdout 写 ANSI 码，docker 原样捕获；
// 面板若按纯文本插值会把转义码显成乱码或整段吞掉。这里做有损但保真的终端还原：
//   - SGR：前景/背景色（16 色、256 色、真彩）、bold/faint/italic/underline/strike/hidden；
//   - 其余 CSI/OSC/字符集序列（光标移动、清屏、超链接、标题等）一律剥除，不显示原文；
//   - reverse(7) 与 blink(5/25) 不做视觉变化（日志场景罕见），hidden 渲染为全透明。
// 调色板按深色终端设计——日志视口因此固定深色底（见 NodeLogs.tsx），保证任何主题下颜色保真。

import type { CSSProperties } from "react";

export interface AnsiSegment {
  text: string;
  style?: CSSProperties;
}

// 基础 16 色（xterm/vt100 经典调色板，按深色终端底设计；日志视口固定深色底保证颜色保真）
const PALETTE_16 = [
  "#000000", "#cd0000", "#00cd00", "#cdcd00", "#0000ee", "#cd00cd", "#00cdcd", "#e5e5e5",
  "#7f7f7f", "#ff0000", "#00ff00", "#ffff00", "#5c5cff", "#ff00ff", "#00ffff", "#ffffff",
];

const rgb = (r: number, g: number, b: number) => `rgb(${r},${g},${b})`;

const clamp255 = (v: number) => Math.max(0, Math.min(255, Math.round(v)));

// xterm 256 色：0-15 基础色 / 16-231 6×6×6 色立方 / 232-255 灰度坡
function xterm256(n: number): string {
  if (!Number.isFinite(n) || n < 0 || n > 255) return "";
  if (n < 16) return PALETTE_16[n];
  if (n < 232) {
    const i = n - 16;
    const levels = [0, 95, 135, 175, 215, 255];
    return rgb(levels[Math.floor(i / 36) % 6], levels[Math.floor(i / 6) % 6], levels[i % 6]);
  }
  const g = 8 + (n - 232) * 10;
  return rgb(g, g, g);
}

interface AnsiState {
  bold: boolean;
  faint: boolean;
  italic: boolean;
  underline: boolean;
  strike: boolean;
  hidden: boolean;
  fg: string | null;
  bg: string | null;
}

const freshState = (): AnsiState => ({
  bold: false, faint: false, italic: false, underline: false, strike: false, hidden: false,
  fg: null, bg: null,
});

function styleOf(s: AnsiState): CSSProperties | undefined {
  if (s.hidden) return { color: "transparent", backgroundColor: "transparent" };
  const st: CSSProperties = {};
  if (s.fg) st.color = s.fg;
  if (s.bg) st.backgroundColor = s.bg;
  if (s.bold) st.fontWeight = 700;
  else if (s.faint) {
    st.fontWeight = 300;
    st.opacity = 0.65;
  }
  if (s.italic) st.fontStyle = "italic";
  const deco: string[] = [];
  if (s.underline) deco.push("underline");
  if (s.strike) deco.push("line-through");
  if (deco.length) st.textDecoration = deco.join(" ");
  return Object.keys(st).length ? st : undefined;
}

const isNum = (v: number | undefined): v is number => typeof v === "number" && Number.isFinite(v);

export function parseAnsi(input: string): AnsiSegment[] {
  const segs: AnsiSegment[] = [];
  let st = freshState();
  let buf = "";

  const flush = () => {
    if (!buf) return;
    const style = styleOf(st);
    segs.push(style ? { text: buf, style } : { text: buf });
    buf = "";
  };

  // 处理扩展色参数（38/48 前缀）：5;n=256 色，2;r;g;b=真彩；返回消耗的个数（兜底 1）
  const applyExtended = (parts: number[], k: number, isBg: boolean): number => {
    if (parts[k + 1] === 5 && isNum(parts[k + 2])) {
      const c = xterm256(parts[k + 2]);
      if (c) {
        if (isBg) st.bg = c;
        else st.fg = c;
      }
      return 3;
    }
    if (parts[k + 1] === 2 && isNum(parts[k + 2]) && isNum(parts[k + 3]) && isNum(parts[k + 4])) {
      const c = rgb(clamp255(parts[k + 2]), clamp255(parts[k + 3]), clamp255(parts[k + 4]));
      if (isBg) st.bg = c;
      else st.fg = c;
      return 5;
    }
    return 1;
  };

  // SGR 参数串（"1;31" 这类纯数字+分号）→ 更新状态
  const applySgr = (params: string) => {
    if (params === "") {
      st = freshState();
      return;
    }
    const parts = params.split(";").map((p) => (p === "" ? 0 : Number.parseInt(p, 10)));
    let k = 0;
    while (k < parts.length) {
      const p = parts[k];
      if (!Number.isFinite(p)) {
        k += 1;
      } else if (p === 0) {
        st = freshState();
        k += 1;
      } else if (p === 1) {
        st.bold = true;
        k += 1;
      } else if (p === 2) {
        st.faint = true;
        k += 1;
      } else if (p === 3) {
        st.italic = true;
        k += 1;
      } else if (p === 4) {
        st.underline = true;
        k += 1;
      } else if (p === 8) {
        st.hidden = true;
        k += 1;
      } else if (p === 9) {
        st.strike = true;
        k += 1;
      } else if (p === 21 || p === 22) {
        st.bold = false;
        st.faint = false;
        k += 1;
      } else if (p === 23) {
        st.italic = false;
        k += 1;
      } else if (p === 24) {
        st.underline = false;
        k += 1;
      } else if (p === 27) {
        k += 1; // reverse：不做视觉变化（见头注释）
      } else if (p === 28) {
        st.hidden = false;
        k += 1;
      } else if (p === 29) {
        st.strike = false;
        k += 1;
      } else if ((p >= 30 && p <= 37) || (p >= 90 && p <= 97)) {
        st.fg = PALETTE_16[p < 40 ? p - 30 : p - 82];
        k += 1;
      } else if (p === 39) {
        st.fg = null;
        k += 1;
      } else if (p === 38 || p === 48) {
        k += applyExtended(parts, k, p === 48);
      } else if ((p >= 40 && p <= 47) || (p >= 100 && p <= 107)) {
        st.bg = PALETTE_16[p < 50 ? p - 40 : p - 92];
        k += 1;
      } else if (p === 49) {
        st.bg = null;
        k += 1;
      } else {
        k += 1; // 5/6 blink、25/26 等：忽略
      }
    }
  };

  let i = 0;
  while (i < input.length) {
    const ch = input[i];
    if (ch !== "\x1b") {
      buf += ch;
      i += 1;
      continue;
    }
    // 任何转义序列都终结当前纯文本段：先落盘（携带之前的样式），再处理序列本身
    flush();
    const next = input[i + 1];
    if (next === "[") {
      // CSI：参数/中间字节 0x20–0x3F，结束字节 0x40–0x7E；仅 'm'（SGR）处理，其余剥除
      let j = i + 2;
      while (j < input.length && (input.charCodeAt(j) < 0x40 || input.charCodeAt(j) > 0x7e)) j += 1;
      const params = input.slice(i + 2, j);
      if (j < input.length && input[j] === "m" && /^[0-9;]*$/.test(params)) applySgr(params);
      i = j < input.length ? j + 1 : input.length;
    } else if (next === "]") {
      // OSC（超链接/窗口标题等）：BEL 或 ESC \ 结束，整体剥除
      let j = i + 2;
      while (j < input.length) {
        if (input[j] === "\x07") break;
        if (input[j] === "\x1b" && input[j + 1] === "\\") break;
        j += 1;
      }
      i = j < input.length ? j + (input[j] === "\x07" ? 1 : 2) : input.length;
    } else if ("()*+#%".includes(next ?? "")) {
      i += 2; // 字符集指定：ESC ( B 等
    } else {
      i += 2; // 其他双字符转义（ESC M、ESC c 等）；末尾孤立 ESC 直接跳过
    }
  }
  flush();
  return segs;
}