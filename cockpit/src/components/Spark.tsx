import { Area, AreaChart, ResponsiveContainer, Tooltip, XAxis } from "recharts";

/** Compact area chart for token/cost trends. Zero-config, mission-control styled. */
export function Spark({ data, dataKey, color = "#2f81f7", height = 64 }: {
  data: any[]; dataKey: string; color?: string; height?: number;
}) {
  const id = `g-${dataKey}-${color.replace("#", "")}`;
  return (
    <ResponsiveContainer width="100%" height={height}>
      <AreaChart data={data} margin={{ top: 4, right: 0, bottom: 0, left: 0 }}>
        <defs>
          <linearGradient id={id} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={color} stopOpacity={0.35} />
            <stop offset="100%" stopColor={color} stopOpacity={0} />
          </linearGradient>
        </defs>
        <XAxis dataKey="date" hide />
        <Tooltip
          cursor={{ stroke: "#30363d" }}
          contentStyle={{
            background: "#141a22", border: "1px solid #30363d", borderRadius: 8,
            fontFamily: "JetBrains Mono Variable", fontSize: 12,
          }}
          labelStyle={{ color: "#8b949e" }}
        />
        <Area type="monotone" dataKey={dataKey} stroke={color} strokeWidth={1.5}
          fill={`url(#${id})`} isAnimationActive={false} />
      </AreaChart>
    </ResponsiveContainer>
  );
}
