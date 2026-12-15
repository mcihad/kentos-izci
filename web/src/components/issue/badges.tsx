import { cn } from "@kentos/components/lib/utils";
import { Badge } from "@kentos/components/ui/badge";
import type { ReactNode } from "react";
import { IssueStatus, IssueSubstatus, Priority } from "@/gen/izci/api/v1/common_pb";
import type { Level } from "@/gen/izci/ingest/v1/event_pb";
import { levels, priorityLabels, statusLabels, substatusLabels } from "@/lib/labels";

/**
 * The level "blaze": a short vertical mark in the level's color, like the
 * paint marks that guide walkers along a trail.
 */
export function LevelBlaze({ level, className }: { level: Level; className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn("block w-1 shrink-0 rounded-full", className)}
      style={{ background: levels[level].color }}
    />
  );
}

/** Level name with a colored dot. */
export function LevelLabel({ level, className }: { level: Level; className?: string }) {
  return (
    <span className={cn("inline-flex items-center gap-1.5 whitespace-nowrap", className)}>
      <span className="size-2.5 rounded-full" style={{ background: levels[level].color }} />
      {levels[level].label}
    </span>
  );
}

/** Badge tones: the kit's status variants, plus the violet of the fatal level. */
export type Tone = "neutral" | "info" | "success" | "warning" | "danger" | "fatal";

/** The kit's small badge in one of izci's tones; `live` pulses for work under way. */
export function ToneBadge({
  tone,
  live = false,
  className,
  children,
}: {
  tone: Tone;
  live?: boolean;
  className?: string;
  children: ReactNode;
}) {
  return (
    <Badge
      size="sm"
      variant={tone === "fatal" ? "outline" : tone}
      dot={live}
      pulse={live}
      className={cn(
        tone === "fatal" && "border-level-fatal/35 bg-level-fatal/10 text-level-fatal-ink",
        className,
      )}
    >
      {children}
    </Badge>
  );
}

export function SubstatusBadge({ substatus }: { substatus: IssueSubstatus }) {
  if (substatus === IssueSubstatus.UNSPECIFIED || substatus === IssueSubstatus.ONGOING) return null;
  const tone =
    substatus === IssueSubstatus.NEW ? "info" : substatus === IssueSubstatus.REGRESSED ? "warning" : "danger";
  return <ToneBadge tone={tone}>{substatusLabels[substatus]}</ToneBadge>;
}

export function StatusBadge({ status }: { status: IssueStatus }) {
  const tone =
    status === IssueStatus.RESOLVED ? "success" : status === IssueStatus.IGNORED ? "neutral" : "danger";
  return <ToneBadge tone={tone}>{statusLabels[status]}</ToneBadge>;
}

export function UnhandledBadge() {
  return <ToneBadge tone="fatal">İşlenmemiş</ToneBadge>;
}

export function PriorityBadge({ priority }: { priority: Priority }) {
  if (priority !== Priority.HIGH && priority !== Priority.CRITICAL) return null;
  return (
    <ToneBadge tone={priority === Priority.CRITICAL ? "danger" : "warning"}>
      {priorityLabels[priority]}
    </ToneBadge>
  );
}

/** "Type: value" split so the exception type reads first. */
export function IssueTitle({
  type,
  value,
  title,
  className,
}: {
  type: string;
  value: string;
  title: string;
  className?: string;
}) {
  if (!type) return <span className={cn("font-medium", className)}>{title}</span>;
  return (
    <span className={className}>
      <span className="font-semibold">{type}</span>
      {value ? <span className="text-muted-foreground"> {value}</span> : null}
    </span>
  );
}
