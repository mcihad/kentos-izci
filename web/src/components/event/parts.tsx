import { DescriptionItem, DescriptionList } from "@kentos/components/common/description-list";
import { Meter } from "@kentos/components/common/meter";
import { cn } from "@kentos/components/lib/utils";
import type * as React from "react";

/** A titled block of the event view. */
export function EventSection({
  title,
  aside,
  children,
  className,
}: {
  title: React.ReactNode;
  aside?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <section className={cn("border-b py-6 last:border-b-0", className)}>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-x-4 gap-y-2.5">
        <h3 className="font-semibold text-lg leading-snug">{title}</h3>
        {aside ? <div className="flex flex-wrap items-center gap-3">{aside}</div> : null}
      </div>
      {children}
    </section>
  );
}

export type KV = [label: string, value: React.ReactNode, opts?: { mono?: boolean }];

/** Label/value pairs; what the event does not carry is left out, not shown as a dash. */
export function KVList({ items, className }: { items: KV[]; className?: string }) {
  const visible = items.filter(([, v]) => v !== undefined && v !== null && v !== "" && v !== false);
  if (visible.length === 0) return null;
  return (
    <DescriptionList labelWidth="8rem" className={className}>
      {visible.map(([label, value, opts]) => (
        <DescriptionItem key={label} label={label} mono={opts?.mono}>
          {value}
        </DescriptionItem>
      ))}
    </DescriptionList>
  );
}

/** A bordered group inside the context grid. */
export function Panel({
  title,
  children,
  className,
}: {
  title: string;
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("min-w-0 rounded-lg border px-4 py-3.5", className)}>
      <h4 className="mb-3 font-semibold text-md">{title}</h4>
      {children}
    </div>
  );
}

/** How busy a machine was, in percent; warns from 70, alarms from 90. */
export function UsageMeter({ value, label }: { value: number; label: string }) {
  return (
    <Meter
      size="sm"
      label={label}
      value={value}
      valueText={`%${value.toLocaleString("tr-TR", { maximumFractionDigits: 1 })}`}
      levels={[
        { from: 0.7, tone: "warning", label: "Yüksek" },
        { from: 0.9, tone: "danger", label: "Çok yüksek" },
      ]}
    />
  );
}
