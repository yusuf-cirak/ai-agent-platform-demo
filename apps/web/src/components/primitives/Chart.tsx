import {
  Area,
  AreaChart,
  Bar,
  BarChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";

// Thin Recharts wrapper styled to the design tokens. For token/cost timeseries + report bars.
export function Chart<T extends Record<string, any>>({
  type,
  data,
  dataKey,
  xKey,
  color = "var(--chart-1)",
  height = 220,
}: {
  type: "area" | "bar";
  data: T[];
  dataKey: string;
  xKey: string;
  color?: string;
  height?: number;
}) {
  const axis = { stroke: "var(--muted-foreground)", fontSize: 11 };
  const tooltip = {
    contentStyle: {
      background: "var(--card)",
      border: "1px solid var(--border)",
      borderRadius: 8,
      fontSize: 12,
      color: "var(--foreground)",
    },
    cursor: { fill: "color-mix(in oklab, var(--muted-foreground) 12%, transparent)" },
  };

  return (
    // min-w-0 lets the Recharts container shrink inside flex/grid parents instead of forcing page overflow.
    <div className="w-full min-w-0">
    <ResponsiveContainer width="100%" height={height}>
      {type === "area" ? (
        <AreaChart data={data} margin={{ top: 8, right: 8, bottom: 0, left: 0 }}>
          <defs>
            <linearGradient id={`g-${dataKey}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={color} stopOpacity={0.35} />
              <stop offset="100%" stopColor={color} stopOpacity={0} />
            </linearGradient>
          </defs>
          <CartesianGrid stroke="var(--border)" vertical={false} />
          <XAxis dataKey={xKey} tickLine={false} axisLine={false} {...axis} />
          <YAxis tickLine={false} axisLine={false} width={40} {...axis} />
          <Tooltip {...tooltip} />
          <Area
            type="monotone"
            dataKey={dataKey}
            stroke={color}
            strokeWidth={2}
            fill={`url(#g-${dataKey})`}
            isAnimationActive={false}
          />
        </AreaChart>
      ) : (
        <BarChart data={data} margin={{ top: 8, right: 8, bottom: 0, left: 0 }}>
          <CartesianGrid stroke="var(--border)" vertical={false} />
          <XAxis dataKey={xKey} tickLine={false} axisLine={false} {...axis} />
          <YAxis tickLine={false} axisLine={false} width={40} {...axis} />
          <Tooltip {...tooltip} />
          <Bar dataKey={dataKey} fill={color} radius={[4, 4, 0, 0]} isAnimationActive={false} />
        </BarChart>
      )}
    </ResponsiveContainer>
    </div>
  );
}
