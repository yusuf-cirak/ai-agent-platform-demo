export function PagePlaceholder({ title }: { title: string }) {
  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
      <div className="grid place-items-center rounded-lg border border-dashed border-border py-24 text-sm text-muted-foreground">
        {title} lands in a later phase.
      </div>
    </div>
  );
}
