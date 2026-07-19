// Obsidian-style force-directed graph of wiki files + their links, via react-force-graph-2d.
// Nodes = files (radius ∝ link degree), links = resolved [[wikilinks]] / md links.
// Hover highlights a node + its neighbors (dims the rest); click opens the file.
import { useEffect, useMemo, useRef, useState } from "react";
import ForceGraph2D from "react-force-graph-2d";
import type { KBGraph } from "./queries";

interface GNode {
  id: string;
  label: string;
  links: number;
}
interface GLink {
  source: string | GNode;
  target: string | GNode;
}

// Resolve a CSS custom property to a concrete color string (canvas can't read CSS vars).
function tokens() {
  const s = getComputedStyle(document.documentElement);
  const v = (n: string) => s.getPropertyValue(n).trim();
  return {
    primary: v("--primary") || "#7c8cff",
    info: v("--info") || "#38bdf8",
    border: v("--border") || "#333",
    muted: v("--muted-foreground") || "#888",
    fg: v("--foreground") || "#eee",
  };
}

const idOf = (e: string | GNode) => (typeof e === "object" ? e.id : e);

export function KBGraphView({
  graph,
  onOpen,
}: {
  graph: KBGraph;
  onOpen: (path: string) => void;
}) {
  const wrap = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 0, h: 0 });
  const [hover, setHover] = useState<string | null>(null);

  // Size the canvas to its container.
  useEffect(() => {
    const el = wrap.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setSize({ w: el.clientWidth, h: el.clientHeight }));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const data = useMemo(
    () => ({
      nodes: graph.nodes.map((n) => ({ ...n })) as GNode[],
      links: graph.edges.map((e) => ({ source: e.source, target: e.target })) as GLink[],
    }),
    [graph],
  );

  // Adjacency for hover highlighting.
  const neighbors = useMemo(() => {
    const m = new Map<string, Set<string>>();
    for (const l of data.links) {
      const a = idOf(l.source);
      const b = idOf(l.target);
      (m.get(a) ?? m.set(a, new Set()).get(a)!).add(b);
      (m.get(b) ?? m.set(b, new Set()).get(b)!).add(a);
    }
    return m;
  }, [data]);

  if (!graph.nodes.length) {
    return (
      <div className="grid h-full place-items-center px-6 text-center text-sm text-muted-foreground">
        No files yet — add markdown notes to see the graph.
      </div>
    );
  }
  const linked = graph.edges.length > 0;

  return (
    <div ref={wrap} className="relative h-full w-full overflow-hidden">
      <div className="pointer-events-none absolute left-3 top-3 z-10 rounded-md border bg-card/80 px-2.5 py-1.5 text-xs text-muted-foreground backdrop-blur">
        {graph.nodes.length} file{graph.nodes.length === 1 ? "" : "s"} · {graph.edges.length} link
        {graph.edges.length === 1 ? "" : "s"}
        {!linked && (
          <div className="mt-0.5 text-[11px]">
            No links yet — add [[wikilinks]] between notes.
          </div>
        )}
      </div>
      {size.w > 0 && (
        <ForceGraph2D
          graphData={data}
          width={size.w}
          height={size.h}
          backgroundColor="transparent"
          nodeRelSize={4}
          nodeVal={(n: GNode) => 1 + n.links * 1.5}
          nodeLabel={(n: GNode) => n.label}
          cooldownTicks={120}
          onNodeClick={(n: GNode) => onOpen(n.id)}
          onNodeHover={(n: GNode | null) => setHover(n ? n.id : null)}
          linkColor={(l: GLink) => {
            const t = tokens();
            if (!hover) return t.border;
            const on = idOf(l.source) === hover || idOf(l.target) === hover;
            return on ? t.info : `color-mix(in oklab, ${t.border} 40%, transparent)`;
          }}
          linkWidth={(l: GLink) => (hover && (idOf(l.source) === hover || idOf(l.target) === hover) ? 2 : 1)}
          nodeCanvasObject={(n: GNode, ctx, scale) => {
            const t = tokens();
            const r = 3 + n.links * 1.6;
            const active = hover === n.id;
            const near = !hover || active || neighbors.get(hover)?.has(n.id);
            ctx.globalAlpha = near ? 1 : 0.2;
            ctx.beginPath();
            ctx.arc((n as any).x, (n as any).y, r, 0, 2 * Math.PI);
            ctx.fillStyle = active ? t.info : n.links > 0 ? t.primary : t.muted;
            ctx.fill();
            // Label — only when zoomed in enough or when this node is highlighted.
            if (scale > 1.2 || active) {
              ctx.font = `${11 / scale}px ui-sans-serif, system-ui`;
              ctx.textAlign = "center";
              ctx.textBaseline = "top";
              ctx.fillStyle = t.fg;
              ctx.fillText(n.label, (n as any).x, (n as any).y + r + 1);
            }
            ctx.globalAlpha = 1;
          }}
        />
      )}
    </div>
  );
}
