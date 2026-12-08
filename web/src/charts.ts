import {
  Chart,
  ArcElement,
  BarController,
  BarElement,
  CategoryScale,
  Filler,
  Legend,
  LinearScale,
  LineController,
  LineElement,
  PointElement,
  TimeScale,
  Tooltip,
} from "chart.js";
import "chartjs-adapter-date-fns";

Chart.register(
  ArcElement,
  BarController,
  BarElement,
  CategoryScale,
  Filler,
  Legend,
  LinearScale,
  LineController,
  LineElement,
  PointElement,
  TimeScale,
  Tooltip,
);

// backgroundBands draws snow shading and midnight lines behind the datasets.
export const backgroundBands = {
  id: "backgroundBands",
  beforeDatasetsDraw(chart: any, _args: unknown, opts: any) {
    const { ctx, chartArea, scales } = chart;
    const x = scales.x;
    if (!ctx || !chartArea || !x) return;
    for (const band of opts?.snow ?? []) {
      const x1 = x.getPixelForValue(new Date(band.start).getTime());
      const x2 = x.getPixelForValue(new Date(band.end).getTime());
      ctx.save();
      ctx.fillStyle = "rgba(110, 160, 220, 0.14)";
      ctx.fillRect(Math.min(x1, x2), chartArea.top, Math.max(1, Math.abs(x2 - x1)), chartArea.bottom - chartArea.top);
      ctx.restore();
    }
    for (const t of opts?.midnights ?? []) {
      const px = x.getPixelForValue(new Date(t).getTime());
      ctx.save();
      ctx.strokeStyle = "rgba(128, 138, 150, 0.35)";
      ctx.beginPath();
      ctx.moveTo(px, chartArea.top);
      ctx.lineTo(px, chartArea.bottom);
      ctx.stroke();
      ctx.restore();
    }
  },
};

Chart.register(backgroundBands);

// reserveLine draws a dashed horizontal line on the right (SOC) axis.
export const reserveLine = {
  id: "reserveLine",
  afterDatasetsDraw(chart: any, _args: unknown, opts: any) {
    if (opts?.pct === undefined || opts?.pct === null) return;
    const axis = chart.scales.y1;
    if (!axis) return;
    const y = axis.getPixelForValue(Number(opts.pct));
    const area = chart.chartArea;
    chart.ctx.save();
    chart.ctx.strokeStyle = "rgba(180, 35, 24, 0.55)";
    chart.ctx.setLineDash([5, 4]);
    chart.ctx.beginPath();
    chart.ctx.moveTo(area.left, y);
    chart.ctx.lineTo(area.right, y);
    chart.ctx.stroke();
    chart.ctx.restore();
  },
};

Chart.register(reserveLine);

if (typeof document !== "undefined") {
  const css = getComputedStyle(document.documentElement);
  const text = css.getPropertyValue("--text").trim();
  const border = css.getPropertyValue("--border").trim();
  if (text) Chart.defaults.color = text;
  if (border) Chart.defaults.borderColor = border;
}

export { Chart };

