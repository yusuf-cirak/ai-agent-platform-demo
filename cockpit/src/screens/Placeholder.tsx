import { Construction } from "lucide-react";
import { Shell } from "@/components/Shell";
import { Panel } from "@/components/ui/Panel";

export function Placeholder({ title, note }: { title: string; note: string }) {
  return (
    <Shell title={title}>
      <Panel className="grid place-items-center py-24 text-center">
        <Construction className="size-8 text-faint" />
        <div className="mt-3 text-sm text-muted">{note}</div>
      </Panel>
    </Shell>
  );
}
