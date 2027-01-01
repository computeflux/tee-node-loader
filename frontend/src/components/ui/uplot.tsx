import { useEffect, useRef, useState } from "react";
import UPlot from "uplot";
import "uplot/dist/uPlot.min.css";
import { cn } from "@/lib/utils";

interface UPlotChartProps {
  data: UPlot.AlignedData;
  className?: string;
  /** "area" = 时间序列面积图（默认）；"bars" = 数值 x 轴柱状图（每柱 [x, x+w] 两点 + NaN 分隔） */
  variant?: "area" | "bars";
}

/** Resolve any CSS color syntax (oklch, hex, named…) to sRGB bytes with a 1×1 canvas probe. */
function probeColor(cssColor: string): [number, number, number] | null {
  const canvas = document.createElement("canvas");
  canvas.width = 1;
  canvas.height = 1;
  const ctx = canvas.getContext("2d", { willReadFrequently: true });
  if (!ctx) return null;
  ctx.clearRect(0, 0, 1, 1);
  ctx.fillStyle = cssColor;
  ctx.fillRect(0, 0, 1, 1);
  const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data;
  return a === 0 ? null : [r, g, b];
}

/** Read a theme token as sRGB bytes so the canvas can match the CSS palette. */
function readToken(name: string, fallback: [number, number, number]): [number, number, number] {
  const raw = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  if (!raw) return fallback;
  return probeColor(raw) ?? fallback;
}

/**
 * Increments whenever the applied theme changes. Canvas charts can't consume CSS
 * variables directly, so they re-read the tokens instead of re-rendering on style.
 */
function useThemeEpoch(): number {
  const [epoch, setEpoch] = useState(0);

  useEffect(() => {
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const bump = () => setEpoch((n) => n + 1);
    const observer = new MutationObserver(bump);
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class", "style", "data-palette"],
    });
    media.addEventListener("change", bump);
    // The theme class can land after mount, so sample once immediately.
    bump();
    return () => {
      observer.disconnect();
      media.removeEventListener("change", bump);
    };
  }, []);

  return epoch;
}

export function UPlotChart({ data, className, variant = "area" }: UPlotChartProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const uplotRef = useRef<UPlot | null>(null);
  const dataRef = useRef(data);
  const themeEpoch = useThemeEpoch();

  dataRef.current = data;

  // Rebuild on theme/palette change so the series picks up the new --primary value.
  // biome-ignore lint/correctness/useExhaustiveDependencies: data reaches the chart through setData.
  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;

    // 面积图样式沿用 shadcn showcase（描边 + 0.28 平涂填充），但颜色读 --primary：
    // 图表随主题/Slack palette 联动（--chart-1 不随 palette 变化，各 palette 块未重定义）。
    const [r, g, b] = readToken("--primary", [0, 0, 0]);
    const isBars = variant === "bars";

    const opts: UPlot.Options = {
      width: Math.max(container.clientWidth, 100),
      height: Math.max(container.clientHeight, 80),
      pxAlign: false,
      cursor: { show: false },
      select: { show: false } as UPlot.Select,
      legend: { show: false },
      scales: {
        x: { time: !isBars }, // bars：数值轴（如区块高度）；area：时间轴
        y: {
          range: isBars
            ? (_u, _min, max) => [0, Math.max(1, Math.ceil(max * 1.15))] // 整数计数：向上取整留顶空
            : (_u, _min, max) => [0, max > 0 ? max * 1.12 : 1],
        },
      },
      axes: [{ show: false }, { show: false }],
      series: [
        { label: "X", value: () => "" },
        isBars
          ? {
              label: "Txs",
              // uPlot ≥1.6 原生柱状路径构建器：每个数据点自动画一柱（无需 NaN 分隔）。
              // size=[宽度因子, max, min]；align=0 居中；radius=[柱顶圆角因子, 基座]。
              // d.ts 把 bars 标为可选工厂，用可选调用（1.6.32 实测必在；缺失时退化线性渲染不致崩）。
              paths: UPlot.paths.bars?.({ size: [0.72], align: 0, radius: [0.15, 0] }),
              stroke: `rgb(${r}, ${g}, ${b})`,
              fill: `rgba(${r}, ${g}, ${b}, 0.5)`,
              width: 1,
              points: { show: false },
            }
          : {
              label: "Requests",
              stroke: `rgb(${r}, ${g}, ${b})`,
              fill: `rgba(${r}, ${g}, ${b}, 0.28)`,
              width: 1.5,
              points: { show: false },
            },
      ],
      padding: [0, 0, 0, 0],
    };

    uplotRef.current = new UPlot(opts, dataRef.current, container);

    const updateSize = () => {
      if (!containerRef.current || !uplotRef.current) return;
      const rect = containerRef.current.getBoundingClientRect();
      uplotRef.current.setSize({
        width: Math.max(rect.width, 100),
        height: Math.max(rect.height, 80),
      });
    };

    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) {
        const cr = entry.contentRect;
        uplotRef.current?.setSize({
          width: Math.max(cr.width, 100),
          height: Math.max(cr.height, 80),
        });
      }
    });

    ro.observe(container);
    window.addEventListener("resize", updateSize);

    return () => {
      ro.disconnect();
      window.removeEventListener("resize", updateSize);
      uplotRef.current?.destroy();
      uplotRef.current = null;
    };
  }, [themeEpoch, variant]);

  useEffect(() => {
    if (uplotRef.current) {
      uplotRef.current.setData(data);
    }
  }, [data]);

  return <div ref={containerRef} className={cn("w-full min-w-0 overflow-hidden", className)} />;
}
