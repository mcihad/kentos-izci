import { cn } from "@kentos/components/lib/utils";
import type { EndpointStats, TraceEndpoint } from "@/gen/izci/api/v1/trace_pb";
import { formatFailureRate, formatLatency } from "@/lib/trace";
import { millis } from "@/lib/uptime";

const opLabels: Record<string, string> = {
  "http.server": "HTTP isteği",
  "rpc.server": "RPC isteği",
  "queue.process": "Kuyruk işi",
  "queue.task": "Kuyruk işi",
  function: "Arka plan işi",
  "ui.load": "Ekran yükleme",
  pageload: "Sayfa yükleme",
  navigation: "Sayfa geçişi",
};

/** What an endpoint does: "HTTP isteği"; words izci does not know stay as they are. */
export function opLabel(op: string): string {
  return opLabels[op] ?? (op || "Diğer");
}

/** The name requests are counted under; the entry without one takes what is beyond the limit. */
export function endpointName(e: Pick<TraceEndpoint, "name"> | undefined): string {
  return e?.name || "Diğer işlemler";
}

/** Share of failed requests, coloured once it is worth a look. */
export function FailureRate({ stats }: { stats: EndpointStats | undefined }) {
  const count = stats?.count ?? 0n;
  const failed = stats?.failed ?? 0n;
  const share = count > 0n ? Number(failed) / Number(count) : 0;
  return (
    <span
      className={cn(
        share >= 0.05
          ? "font-medium text-status-danger-fg"
          : share >= 0.01
            ? "text-status-warning-fg"
            : undefined,
      )}
    >
      {formatFailureRate(failed, count)}
    </span>
  );
}

/** A duration of the numbers; a dash without requests. */
export function latencyOf(stats: EndpointStats | undefined, key: "p50" | "p95" | "max" | "average"): string {
  return stats && stats.count > 0n ? formatLatency(millis(stats[key])) : "—";
}
