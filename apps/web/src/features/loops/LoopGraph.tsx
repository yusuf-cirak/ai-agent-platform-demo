// The Loop DAG rendered with reactflow. Nodes are tasks (AgentAvatar + title + StatusBadge),
// edges are depends_on. Layout is a simple top-down layering by dependency depth (no dagre):
// a node sits one column right of its deepest dependency. Edges into a running task animate.
import { useMemo } from "react";
import ReactFlow, {
  Background,
  Controls,
  Handle,
  MiniMap,
  Position,
  type Edge,
  type Node,
  type NodeProps,
} from "reactflow";
import "reactflow/dist/style.css";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import { StatusBadge } from "@/components/primitives/StatusBadge";
import { isRunning } from "@/types/api";
import type { GraphNode } from "./queries";

const COL_W = 260;
const ROW_H = 120;

interface NodeData {
  title: string;
  agent_name: string;
  status: string;
}

// status -> the semantic token driving the node's ring + minimap dot.
function statusColor(status: string): string {
  switch (status) {
    case "running":
    case "active":
    case "in_progress":
      return "var(--info)";
    case "completed":
    case "succeeded":
    case "success":
      return "var(--success)";
    case "failed":
    case "error":
      return "var(--danger)";
    case "suspended":
    case "paused":
    case "needs_input":
      return "var(--warn)";
    default:
      return "var(--muted-foreground)";
  }
}

function TaskNode({ data }: NodeProps<NodeData>) {
  const c = statusColor(data.status);
  return (
    <div
      className="w-52 rounded-xl border bg-card p-3 shadow-sm"
      style={{ borderColor: `color-mix(in oklab, ${c} 45%, var(--border))` }}
    >
      <Handle type="target" position={Position.Left} className="!bg-muted-foreground" />
      <div className="flex items-center gap-2">
        <AgentAvatar name={data.agent_name || "—"} size="sm" live={isRunning(data.status)} />
        <span className="truncate text-xs font-medium text-muted-foreground">
          {data.agent_name || "unassigned"}
        </span>
      </div>
      <div className="mt-2 line-clamp-2 text-sm font-medium">{data.title}</div>
      <div className="mt-2">
        <StatusBadge status={data.status} />
      </div>
      <Handle type="source" position={Position.Right} className="!bg-muted-foreground" />
    </div>
  );
}

const nodeTypes = { task: TaskNode };

// BFS-style depth: a node's depth is 1 + the max depth of its dependencies (0 if none).
// Iterate to a fixed point so out-of-order nodes settle (DAG => terminates).
function layout(nodes: GraphNode[]): { rfNodes: Node<NodeData>[]; rfEdges: Edge[] } {
  const byId = new Map(nodes.map((n) => [n.task_id, n]));
  const depth = new Map<string, number>();
  const depthOf = (id: string, seen: Set<string>): number => {
    if (depth.has(id)) return depth.get(id)!;
    if (seen.has(id)) return 0; // cycle guard (shouldn't happen in a DAG)
    seen.add(id);
    const n = byId.get(id);
    const deps = n?.depends_on ?? [];
    const d = deps.length ? Math.max(...deps.map((dep) => depthOf(dep, seen) + 1)) : 0;
    depth.set(id, d);
    return d;
  };
  nodes.forEach((n) => depthOf(n.task_id, new Set()));

  const rowByDepth = new Map<number, number>();
  const rfNodes: Node<NodeData>[] = nodes.map((n) => {
    const d = depth.get(n.task_id) ?? 0;
    const row = rowByDepth.get(d) ?? 0;
    rowByDepth.set(d, row + 1);
    return {
      id: n.task_id,
      type: "task",
      position: { x: d * COL_W, y: row * ROW_H },
      data: { title: n.title, agent_name: n.agent_name, status: n.status },
    };
  });

  const rfEdges: Edge[] = [];
  for (const n of nodes) {
    const targetRunning = isRunning(n.status);
    for (const dep of n.depends_on) {
      if (!byId.has(dep)) continue; // skip dangling refs
      rfEdges.push({
        id: `${dep}->${n.task_id}`,
        source: dep,
        target: n.task_id,
        animated: targetRunning,
        style: { stroke: "var(--border)" },
      });
    }
  }
  return { rfNodes, rfEdges };
}

export function LoopGraph({ nodes }: { nodes: GraphNode[] }) {
  const { rfNodes, rfEdges } = useMemo(() => layout(nodes), [nodes]);

  if (!nodes.length) {
    return (
      <div className="grid h-full place-items-center text-sm text-muted-foreground">
        No tasks yet — Plan the goal or add a task to build the DAG.
      </div>
    );
  }

  return (
    <ReactFlow
      nodes={rfNodes}
      edges={rfEdges}
      nodeTypes={nodeTypes}
      fitView
      proOptions={{ hideAttribution: true }}
      className="bg-transparent"
    >
      <Background color="var(--border)" gap={20} />
      <Controls className="!border-border" />
      <MiniMap
        pannable
        zoomable
        nodeColor={(n) => statusColor((n.data as NodeData).status)}
        maskColor="color-mix(in oklab, var(--background) 70%, transparent)"
        className="!bg-card"
      />
    </ReactFlow>
  );
}
