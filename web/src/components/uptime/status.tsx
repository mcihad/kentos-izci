import { cn } from "@kentos/components/lib/utils";
import { ToneBadge } from "@/components/issue/badges";
import type { UptimeBucket, UptimeCheck } from "@/gen/izci/api/v1/uptime_pb";
import { formatDuration, formatShortDate, formatTime } from "@/lib/format";
import { type BucketState, bucketState, daysLeft, millis, uptimeLook } from "@/lib/uptime";

const hour = 3_600_000;

export function UptimeBadge({ check, className }: { check: UptimeCheck; className?: string }) {
  const look = uptimeLook(check);
  return (
    <ToneBadge tone={look.tone} live={look.live} className={className}>
      {look.label}
    </ToneBadge>
  );
}

const stateLooks: Record<BucketState, { label: string; className: string; color: string }> = {
  none: { label: "Ölçülmedi", className: "h-1/3", color: "var(--surface-active)" },
  up: { label: "Erişilebilir", className: "h-2/3", color: "var(--health-good)" },
  partial: { label: "Kısmen erişilemedi", className: "h-full", color: "var(--level-warning)" },
  down: { label: "Erişilemedi", className: "h-full", color: "var(--level-error)" },
};

function bucketTitle(b: UptimeBucket, start: Date, step: number): string {
  const when = step >= 24 * hour ? formatShortDate(start) : `${formatShortDate(start)} ${formatTime(start)}`;
  const parts = [when, stateLooks[bucketState(b)].label];
  const down = millis(b.down);
  if (down > 0) parts.push(`${formatDuration(down)} kesinti`);
  if (b.averageLatency) parts.push(`ortalama ${formatDuration(millis(b.averageLatency))}`);
  return parts.join(", ");
}

/** Start of the first of n hourly buckets that end with the current hour. */
export function lastHours(n: number, now = Date.now()): Date {
  return new Date(Math.floor(now / hour) * hour - (n - 1) * hour);
}

/**
 * Stretches of time as a strip of ticks, oldest on the left: outages stand
 * out by height as well as by colour.
 */
export function UptimeStrip({
  buckets,
  start,
  step,
  label,
  axis,
  className,
}: {
  buckets: UptimeBucket[];
  start: Date;
  /** Width of a bucket in milliseconds. */
  step: number;
  /** The period, for screen readers: "Son 24 saat". */
  label: string;
  /** Above a chart of the same buckets: the width of its value axis. Every tick then stands over its bar. */
  axis?: number;
  className?: string;
}) {
  const down = buckets.reduce((sum, b) => sum + millis(b.down), 0);
  const troubled = buckets.filter((b) => ["partial", "down"].includes(bucketState(b))).length;
  const summary = buckets.every((b) => b.checks === 0)
    ? "ölçüm yok"
    : down > 0
      ? `${formatDuration(down)} kesinti`
      : troubled > 0
        ? "başarısız denetimler var"
        : "kesinti yok";
  return (
    <div
      role="img"
      aria-label={`${label}: ${summary}`}
      className={cn(
        "flex h-6 items-end",
        axis === undefined && "gap-[3px] md:gap-0.5 xl:gap-[3px]",
        className,
      )}
      style={axis === undefined ? undefined : { paddingInlineStart: axis }}
    >
      {buckets.map((b, i) => {
        const at = new Date(start.getTime() + i * step);
        const look = stateLooks[bucketState(b)];
        return axis === undefined ? (
          <span
            key={at.getTime()}
            title={bucketTitle(b, at, step)}
            className={cn("min-w-0 flex-1 rounded-[2px] md:w-1 md:flex-none xl:w-1.5", look.className)}
            style={{ background: look.color }}
          />
        ) : (
          <span
            key={at.getTime()}
            title={bucketTitle(b, at, step)}
            className={cn("min-w-0 flex-1", buckets.length > 60 ? "px-[0.25px]" : "px-px", look.className)}
          >
            <span className="block h-full" style={{ background: look.color }} />
          </span>
        );
      })}
    </div>
  );
}

/** Days until the certificate of an address ends, alarming when they are few. */
export function CertificateDays({ check, className }: { check: UptimeCheck; className?: string }) {
  const days = daysLeft(check);
  if (days === undefined) return null;
  const urgent = check.certificateIssue || days < 0;
  return (
    <span className={cn(urgent && "font-medium text-status-warning-fg", className)}>
      {days < 0
        ? "Sertifikanın süresi doldu"
        : days === 0
          ? "Sertifika bugün bitiyor"
          : `Sertifika ${days} gün`}
    </span>
  );
}
