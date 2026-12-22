import { CopyButton } from "@kentos/components/common/copy-button";
import { cn } from "@kentos/components/lib/utils";
import { Button } from "@kentos/components/ui/button";
import { Link } from "@tanstack/react-router";
import { ChevronRightIcon, CircleAlertIcon } from "lucide-react";
import { type ReactNode, useMemo, useState } from "react";
import type { GetTraceResponse, LogRecord, TraceError, TraceSource } from "@/gen/izci/api/v1/trace_pb";
import { formatNumber } from "@/lib/format";
import { levels } from "@/lib/labels";
import { useOrg } from "@/lib/org";
import {
  formatLatency,
  formatOffset,
  stepKind,
  stepKinds,
  type TraceRow,
  timeByKind,
  traceRows,
} from "@/lib/trace";
import { millis } from "@/lib/uptime";

const rowsAtFirst = 60;
const logsAtFirst = 20;

/** Steps, log lines and errors of one request. */
export function TraceView({
  trace,
  currentEvent,
}: {
  trace: GetTraceResponse;
  /** The event of the page the view is on; it is not listed as another error. */
  currentEvent?: string;
}) {
  const { rows, start, total } = useMemo(() => traceRows(trace), [trace]);
  const [allRows, setAllRows] = useState(false);
  const [allLogs, setAllLogs] = useState(false);
  const kinds = timeByKind(trace.spans);
  const others = trace.errors.filter((e) => e.eventId !== currentEvent);
  const shownRows = allRows ? rows : rows.slice(0, rowsAtFirst);
  const shownLogs = allLogs ? trace.logs : trace.logs.slice(0, logsAtFirst);
  const logStart = start || Number(trace.logs[0]?.time?.seconds ?? 0n) * 1000;

  return (
    <div className="@container space-y-6">
      {rows.length > 0 ? (
        <div>
          <dl className="mb-3 flex flex-wrap gap-x-5 gap-y-1.5 text-sm">
            {kinds.map((k) => (
              <div key={k.kind} className="flex items-center gap-1.5">
                <Dot color={stepKinds[k.kind].color} />
                <dt className="font-medium">{stepKinds[k.kind].label}</dt>
                <dd className="text-muted-foreground tabular">
                  {formatNumber(k.count)} {stepKinds[k.kind].unit}, {formatLatency(k.ms)}
                </dd>
              </div>
            ))}
          </dl>
          <ul aria-label="İsteğin adımları" className="divide-y overflow-hidden rounded-lg border">
            {shownRows.map((r) => (
              <Step
                key={r.span.id}
                row={r}
                start={start}
                total={total}
                source={trace.sources[r.span.source]}
                manySources={trace.sources.length > 1}
                currentEvent={currentEvent}
              />
            ))}
          </ul>
          <More count={rows.length - shownRows.length} onShow={() => setAllRows(true)} unit="adımı" />
        </div>
      ) : null}
      {others.length > 0 ? (
        <Block title={currentEvent ? "Aynı istekteki diğer hatalar" : "Hatalar"}>
          <ul className="divide-y rounded-lg border">
            {others.map((e) => (
              <li key={e.eventId} className="px-3.5 py-2.5 text-sm">
                <ErrorLink error={e} />
              </li>
            ))}
          </ul>
        </Block>
      ) : null}
      {trace.logs.length > 0 ? (
        <Block title={`Loglar (${formatNumber(trace.logs.length)})`}>
          <ul className="divide-y overflow-hidden rounded-lg border">
            {shownLogs.map((l) => (
              <LogLine key={l.id} log={l} start={logStart} />
            ))}
          </ul>
          <More count={trace.logs.length - shownLogs.length} onShow={() => setAllLogs(true)} unit="logu" />
        </Block>
      ) : null}
      {trace.truncated ? (
        <p className="text-muted-foreground text-sm">
          Bu istek çok uzun: ilk 2.000 adımı ve 500 log satırı gösteriliyor.
        </p>
      ) : null}
    </div>
  );
}

function Block({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div>
      <h4 className="mb-2.5 font-semibold text-md">{title}</h4>
      {children}
    </div>
  );
}

function More({ count, unit, onShow }: { count: number; unit: string; onShow: () => void }) {
  if (count <= 0) return null;
  return (
    <Button variant="outline" size="sm" className="mt-3" onClick={onShow}>
      Kalan {formatNumber(count)} {unit} göster
    </Button>
  );
}

function Dot({ color }: { color: string }) {
  return <span aria-hidden className="size-2.5 shrink-0 rounded-[3px]" style={{ background: color }} />;
}

export function ErrorLink({ error: e }: { error: TraceError }) {
  const org = useOrg();
  return (
    <Link
      to="/o/$org/issues/$issueId"
      params={{ org: org.slug, issueId: e.issue?.shortId ?? "" }}
      search={{ event: e.eventId }}
      className="group flex min-w-0 items-baseline gap-2.5"
    >
      <span className="shrink-0 font-mono text-link group-hover:underline">{e.issue?.shortId}</span>
      <span className="min-w-0 truncate">{e.title}</span>
    </Link>
  );
}

function Step({
  row,
  start,
  total,
  source,
  manySources,
  currentEvent,
}: {
  row: TraceRow;
  start: number;
  total: number;
  source: TraceSource | undefined;
  manySources: boolean;
  currentEvent?: string;
}) {
  const [open, setOpen] = useState(false);
  const { span, group } = row;
  const kind = stepKinds[stepKind(span.op)];
  const failed = span.status === 2 || span.failed || row.errors.length > 0;
  const color = failed ? "var(--level-error)" : kind.color;
  const left = total > 0 ? Math.min((row.offset / total) * 100, 99.5) : 0;
  const width = total > 0 ? Math.min((row.duration / total) * 100, 100 - left) : 100;
  const here = row.errors.some((e) => e.eventId === currentEvent);
  return (
    <li className={here ? "bg-(--status-danger-bg)/50" : undefined}>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="grid w-full grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1.5 px-2.5 py-2 text-left text-sm transition-colors duration-(--duration-fast) hover:bg-(--table-row-hover) focus-visible:outline-2 focus-visible:outline-ring focus-visible:-outline-offset-2 @2xl:grid-cols-[minmax(0,1fr)_minmax(0,0.9fr)_4.5rem]"
      >
        <span
          className="flex min-w-0 items-center gap-2"
          // Deep steps stop moving to the right, or nothing is left of their names.
          style={{ paddingLeft: `${Math.min(row.depth, 8) * 0.75}rem` }}
        >
          <ChevronRightIcon
            aria-hidden
            className={cn(
              "size-3.5 shrink-0 text-muted-foreground transition-transform",
              open && "rotate-90",
            )}
          />
          <Dot color={kind.color} />
          {group ? (
            <span className="shrink-0 rounded-sm bg-muted px-1.5 font-medium text-xs tabular">
              {formatNumber(group.length)} kez
            </span>
          ) : null}
          <span className={cn("min-w-0 truncate", span.entry && "font-medium")}>{span.name}</span>
          {failed ? (
            <CircleAlertIcon
              role="img"
              aria-label="Hatalı"
              className="size-3.5 shrink-0 text-(--level-error)"
            />
          ) : null}
        </span>
        <span className="text-right text-muted-foreground tabular @2xl:order-last">
          {formatLatency(row.duration)}
        </span>
        <span className="col-span-full h-2 rounded-full bg-muted/70 @2xl:col-span-1" aria-hidden>
          <span
            className="block h-full min-w-[3px] rounded-full"
            style={{ marginLeft: `${left}%`, width: `${width}%`, background: color }}
          />
        </span>
      </button>
      {open ? (
        <StepDetail
          row={row}
          start={start}
          source={source}
          manySources={manySources}
          currentEvent={currentEvent}
        />
      ) : null}
    </li>
  );
}

function StepDetail({
  row,
  start,
  source,
  manySources,
  currentEvent,
}: {
  row: TraceRow;
  start: number;
  source: TraceSource | undefined;
  manySources: boolean;
  currentEvent?: string;
}) {
  const { span, group } = row;
  const spent = group?.reduce((sum, g) => sum + millis(g.duration), 0) ?? 0;
  return (
    <div className="space-y-3.5 border-t bg-muted/30 px-3.5 py-3.5">
      <div className="flex items-start justify-between gap-3">
        <p className="min-w-0 whitespace-pre-wrap font-mono text-sm [overflow-wrap:anywhere]">{span.name}</p>
        <CopyButton value={span.name} />
      </div>
      {row.errors
        .filter((e) => e.eventId !== currentEvent)
        .map((e) => (
          <div key={e.eventId} className="text-sm">
            <ErrorLink error={e} />
          </div>
        ))}
      <Details
        items={[
          ["Başlangıç", formatOffset(span.startedAt, start)],
          [
            group ? "Toplam süre" : "Süre",
            group ? `${formatLatency(spent)}, ${group.length} kez` : formatLatency(row.duration),
          ],
          ["Tür", span.op, { mono: true }],
          ["Durum", span.statusMessage || (span.status === 2 ? "Hata" : undefined)],
          ["Uygulama", manySources || span.entry ? source?.service || source?.project?.name : undefined],
          ["Sunucu", manySources || span.entry ? source?.serverName : undefined, { mono: true }],
          ...attributes(span.attributes),
        ]}
      />
      {span.events.map((e, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: the events of a stored step never change
        <div key={i} className="border-t pt-3">
          <p className="mb-2 font-medium text-sm">
            {e.name === "exception" ? "İstisna" : e.name}{" "}
            <span className="font-normal text-muted-foreground">{formatOffset(e.time, start)}</span>
          </p>
          <Details items={attributes(e.attributes)} />
        </div>
      ))}
    </div>
  );
}

type Detail = [label: string, value: ReactNode, opts?: { mono: boolean }];

/** Label and value side by side at every width: a step has many short ones. */
function Details({ items }: { items: Detail[] }) {
  const shown = items.filter(([, v]) => v !== undefined && v !== "");
  if (shown.length === 0) return null;
  return (
    <dl className="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)] gap-x-4 gap-y-1.5 text-sm @2xl:grid-cols-[14rem_minmax(0,1fr)]">
      {shown.map(([label, value, opts]) => (
        <div key={label} className="contents">
          <dt className="text-muted-foreground [overflow-wrap:anywhere]">{label}</dt>
          <dd className={cn("whitespace-pre-wrap [overflow-wrap:anywhere]", opts?.mono && "font-mono")}>
            {value}
          </dd>
        </div>
      ))}
    </dl>
  );
}

/** Attributes keep their names; they are the application's own. */
function attributes(all: Record<string, string>): Detail[] {
  return Object.entries(all)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, v]) => [k, v, { mono: true }]);
}

function LogLine({ log, start }: { log: LogRecord; start: number }) {
  const [open, setOpen] = useState(false);
  const level = levels[log.level];
  return (
    <li>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="grid w-full grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3 gap-y-0.5 px-2.5 py-2 text-left text-sm transition-colors duration-(--duration-fast) hover:bg-(--table-row-hover) focus-visible:outline-2 focus-visible:outline-ring focus-visible:-outline-offset-2 @2xl:grid-cols-[5rem_4.5rem_minmax(0,1fr)]"
      >
        <span className="text-muted-foreground tabular">{formatOffset(log.time, start)}</span>
        <span className="font-medium" style={{ color: level.ink }}>
          {level.label}
        </span>
        <span
          className={cn(
            "col-span-full min-w-0 font-mono @2xl:col-span-1",
            open ? "whitespace-pre-wrap [overflow-wrap:anywhere]" : "truncate",
          )}
        >
          {log.body}
        </span>
      </button>
      {open ? (
        <div className="border-t bg-muted/30 px-3.5 py-3.5">
          <Details
            items={[
              ["Logger", log.logger, { mono: true }],
              ["Proje", log.project?.name],
              ...attributes(log.attributes),
            ]}
          />
        </div>
      ) : null}
    </li>
  );
}
