import type { GetTraceResponse, Span, TraceError } from "@/gen/izci/api/v1/trace_pb";
import { formatDuration, type toDate } from "@/lib/format";
import { millis } from "@/lib/uptime";

const decimals = (digits: number) =>
  new Intl.NumberFormat("tr-TR", { minimumFractionDigits: 0, maximumFractionDigits: digits });
const [whole, oneDecimal, twoDecimals] = [decimals(0), decimals(1), decimals(2)];

/** How long a step took, precise enough to compare steps: "0,4 ms", "128 ms", "1,42 sn". */
export function formatLatency(ms: number): string {
  if (ms > 0 && ms < 0.05) return "<0,1 ms";
  if (ms < 10) return `${oneDecimal.format(ms)} ms`;
  if (ms < 999.5) return `${whole.format(ms)} ms`;
  if (ms < 60_000) return `${twoDecimals.format(ms / 1000)} sn`;
  return formatDuration(ms);
}

export type StepKind = "app" | "db" | "http" | "queue" | "ui";

export const stepKinds: Record<StepKind, { label: string; unit: string; color: string }> = {
  app: { label: "Uygulama", unit: "adım", color: "var(--cat-1)" },
  db: { label: "Veritabanı", unit: "sorgu", color: "var(--cat-4)" },
  http: { label: "Dış çağrı", unit: "çağrı", color: "var(--cat-6)" },
  queue: { label: "Kuyruk ve önbellek", unit: "işlem", color: "var(--cat-2)" },
  ui: { label: "Arayüz", unit: "adım", color: "var(--cat-3)" },
};

export function stepKind(op: string): StepKind {
  if (op === "db" || op.startsWith("db.")) return "db";
  if (
    op.startsWith("http.client") ||
    op.startsWith("rpc.client") ||
    op === "client" ||
    op.startsWith("resource.")
  )
    return "http";
  if (op.startsWith("queue.") || op.startsWith("cache.")) return "queue";
  if (op.startsWith("ui.") || op.startsWith("browser") || op === "pageload" || op === "navigation")
    return "ui";
  return "app";
}

/** The start of a step in milliseconds since the epoch, with fractions. */
function startOf(s: Span): number {
  return s.startedAt ? Number(s.startedAt.seconds) * 1000 + s.startedAt.nanos / 1e6 : 0;
}

export type TraceRow = {
  /** The step, or the first of the equal steps this row stands for. */
  span: Span;
  /** Equal steps one after another, when there are at least `groupFrom`. */
  group?: Span[];
  depth: number;
  /** Milliseconds after the start of the trace. */
  offset: number;
  duration: number;
  errors: TraceError[];
};

const groupFrom = 4;

/** The steps as a tree written line by line: children below their parent, in the order they began. */
export function traceRows(trace: Pick<GetTraceResponse, "spans" | "errors">): {
  rows: TraceRow[];
  start: number;
  total: number;
} {
  const spans = trace.spans;
  if (spans.length === 0) return { rows: [], start: 0, total: 0 };
  const ids = new Set(spans.map((s) => s.id));
  const children = new Map<string, Span[]>();
  for (const s of spans) {
    // A step whose parent is missing stands at the top.
    const parent = s.parentId !== s.id && ids.has(s.parentId) ? s.parentId : "";
    children.set(parent, [...(children.get(parent) ?? []), s]);
  }
  const errors = new Map<string, TraceError[]>();
  for (const e of trace.errors) errors.set(e.spanId, [...(errors.get(e.spanId) ?? []), e]);
  const start = Math.min(...spans.map(startOf));
  const end = Math.max(...spans.map((s) => startOf(s) + millis(s.duration)));

  const rows: TraceRow[] = [];
  const seen = new Set<string>();
  const row = (s: Span, depth: number): TraceRow => ({
    span: s,
    depth,
    offset: startOf(s) - start,
    duration: millis(s.duration),
    errors: errors.get(s.id) ?? [],
  });
  const plain = (s: Span) => !children.has(s.id) && !errors.has(s.id);
  const walk = (list: Span[], depth: number) => {
    for (let i = 0; i < list.length; i++) {
      const s = list[i];
      if (!s || seen.has(s.id)) continue;
      let n = i + 1;
      while (plain(s) && n < list.length) {
        const next = list[n];
        if (!next || next.name !== s.name || next.op !== s.op || !plain(next)) break;
        n++;
      }
      if (n - i >= groupFrom) {
        const group = list.slice(i, n);
        for (const g of group) seen.add(g.id);
        const last = Math.max(...group.map((g) => startOf(g) + millis(g.duration)));
        rows.push({ ...row(s, depth), group, duration: last - startOf(s) });
        i = n - 1;
        continue;
      }
      seen.add(s.id);
      rows.push(row(s, depth));
      walk(children.get(s.id) ?? [], depth + 1);
    }
  };
  walk(children.get("") ?? [], 0);
  // Steps that name each other as parents have no top.
  walk(spans, 0);
  return { rows, start, total: Math.max(end - start, 0) };
}

/** How long steps of a kind ran, overlapping ones counted once, and how many there were. */
export function timeByKind(spans: Span[]): { kind: StepKind; count: number; ms: number }[] {
  const byKind = new Map<StepKind, [number, number][]>();
  for (const s of spans) {
    const kind = stepKind(s.op);
    const from = startOf(s);
    byKind.set(kind, [...(byKind.get(kind) ?? []), [from, from + millis(s.duration)]]);
  }
  return (Object.keys(stepKinds) as StepKind[]).flatMap((kind) => {
    const ranges = byKind.get(kind)?.toSorted((a, b) => a[0] - b[0]);
    if (!ranges) return [];
    let ms = 0;
    let until = 0;
    for (const [from, to] of ranges) {
      if (to <= until) continue;
      ms += to - Math.max(from, until);
      until = to;
    }
    return [{ kind, count: ranges.length, ms }];
  });
}

/** Milliseconds from the start of the trace: "+12 ms". */
export function formatOffset(at: Parameters<typeof toDate>[0], start: number): string {
  const ms = at ? Number(at.seconds) * 1000 + at.nanos / 1e6 - start : 0;
  return `${ms < 0 ? "−" : "+"}${formatLatency(Math.abs(ms))}`;
}

/** The share of failed requests: "%0,4"; "%0" only when none failed. */
export function formatFailureRate(failed: bigint, count: bigint): string {
  if (count === 0n) return "—";
  if (failed === 0n) return "%0";
  const share = (Number(failed) / Number(count)) * 100;
  if (share < 0.01) return "<%0,01";
  return `%${(share < 1 ? twoDecimals : oneDecimal).format(share)}`;
}

/**
 * How a request ended: its HTTP status, or a word when there is none or it
 * hides the fault (an SDK that finished before the server answered 500).
 */
export function requestOutcome(failed: boolean, httpStatus: number) {
  if (failed) return { label: httpStatus >= 500 ? String(httpStatus) : "Hatalı", tone: "danger" } as const;
  if (httpStatus >= 400) return { label: String(httpStatus), tone: "warning" } as const;
  return { label: httpStatus ? String(httpStatus) : "Başarılı", tone: "success" } as const;
}
