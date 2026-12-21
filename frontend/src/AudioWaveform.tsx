import { useEffect, useRef } from "react";
export function AudioWaveform({ peak }: { peak: number }) {
  const ref = useRef<HTMLCanvasElement>(null);
  const points = useRef(Array(42).fill(0));
  useEffect(() => {
    const c = ref.current!;
    const ctx = c.getContext("2d")!;
    const bars = points.current;
    bars.shift();
    bars.push(Math.sqrt(peak / 100));
    ctx.clearRect(0, 0, c.width, c.height);
    ctx.lineCap = "round";
    ctx.lineWidth = 5;
    bars.forEach((v, i) => {
      ctx.strokeStyle = "rgba(53,217,255," + (0.36 + 0.64 * v) + ")";
      ctx.beginPath();
      ctx.moveTo(i * 10 + 5, 32 - 26 * v);
      ctx.lineTo(i * 10 + 5, 32 + 26 * v + 0.25);
      ctx.stroke();
    });
  });
  return (
    <canvas
      aria-label="Live microphone level"
      ref={ref}
      width="420"
      height="64"
      className="flex-1 min-w-0 h-8"
    />
  );
}
