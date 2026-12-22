import { useQuery } from "@connectrpc/connect-query";
import { StatStrip } from "@kentos/components/common/stat-strip";
import { PageBreadcrumb } from "@kentos/components/layout/page";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { createFileRoute, Link } from "@tanstack/react-router";
import { GaugeIcon, WaypointsIcon } from "lucide-react";
import { gutter, Page, Section } from "@/components/app/page";
import { EmptyState, ErrorState } from "@/components/common/states";
import { opLabel } from "@/components/trace/endpoint";
import { TraceView } from "@/components/trace/trace-view";
import { type GetTraceResponse, TraceService } from "@/gen/izci/api/v1/trace_pb";
import { formatDateTime, formatNumber } from "@/lib/format";
import { useOrg } from "@/lib/org";
import { formatLatency, stepKinds, timeByKind, traceRows } from "@/lib/trace";

export const Route = createFileRoute("/o/$org/traces/$traceId")({ component: TracePage });

function TracePage() {
  const org = useOrg();
  const { traceId } = Route.useParams();
  const q = useQuery(TraceService.method.getTrace, { traceId });
  const trace = q.data;
  const entry = trace?.spans.find((s) => s.entry) ?? trace?.spans[0];
  const source = trace?.sources[entry?.source ?? 0];
  const empty = trace && trace.spans.length + trace.logs.length + trace.errors.length === 0;
  return (
    <Page
      icon={WaypointsIcon}
      title={entry?.name || "İstek akışı"}
      breadcrumb={
        <PageBreadcrumb>
          <Link to="/o/$org/performance" params={{ org: org.slug }}>
            Performans
          </Link>
          <span className="break-all font-mono">{traceId}</span>
        </PageBreadcrumb>
      }
      description={
        [
          source?.service || source?.project?.name,
          source?.environment,
          source?.customer?.name || source?.customer?.key,
        ]
          .filter(Boolean)
          .join(", ") || "Bir isteğin adımları, logları ve hataları"
      }
    >
      <div className={`${gutter} space-y-4`}>
        {q.error ? (
          <ErrorState error={q.error} onRetry={() => void q.refetch()} className="card" />
        ) : !trace ? (
          <>
            <Skeleton className="h-24 w-full" />
            <Skeleton className="h-64 w-full" />
          </>
        ) : empty ? (
          <EmptyState icon={GaugeIcon} title="Bu isteğin kaydı yok" className="card">
            Sıradan isteklerin adımları birkaç gün saklanır. Kayıt silinmiş ya da uygulama bu isteği hiç
            göndermemiş olabilir.
          </EmptyState>
        ) : (
          <>
            <Figures trace={trace} />
            <Section title="Akış">
              <TraceView trace={trace} />
            </Section>
          </>
        )}
      </div>
    </Page>
  );
}

function Figures({ trace }: { trace: GetTraceResponse }) {
  const { total } = traceRows(trace);
  const entry = trace.spans.find((s) => s.entry) ?? trace.spans[0];
  const status = Number(entry?.attributes["http.response.status_code"] ?? 0);
  return (
    <StatStrip
      stats={[
        {
          label: "Süre",
          value: trace.spans.length ? formatLatency(total) : "—",
          note: entry ? formatDateTime(entry.startedAt) : undefined,
        },
        {
          label: "Sonuç",
          value: !entry ? "—" : entry.failed ? "Hatalı" : "Başarılı",
          // An SDK may finish before the server answers 500, and say 200.
          note:
            status && !(entry?.failed && status < 500) ? `HTTP ${status}` : entry?.name && opLabel(entry.op),
        },
        { label: "Adım", value: formatNumber(trace.spans.length), note: longestKind(trace) },
        {
          label: "Log satırı",
          value: formatNumber(trace.logs.length),
          note: `${formatNumber(trace.errors.length)} hata kaydı`,
        },
      ]}
    />
  );
}

/** Where most of the time went, beside the application itself: "Veritabanı: 23 ms". */
function longestKind(trace: GetTraceResponse): string | undefined {
  const top = timeByKind(trace.spans)
    .filter((k) => k.kind !== "app")
    .toSorted((a, b) => b.ms - a.ms)[0];
  return top && `${stepKinds[top.kind].label}: ${formatLatency(top.ms)}`;
}
