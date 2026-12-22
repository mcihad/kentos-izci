import { useInfiniteQuery } from "@connectrpc/connect-query";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { Segmented } from "@kentos/components/common/segmented";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { Section } from "@/components/app/page";
import { EmptyState, ErrorState } from "@/components/common/states";
import { ToneBadge } from "@/components/issue/badges";
import { type EndpointRequest, RequestSelection, TraceService } from "@/gen/izci/api/v1/trace_pb";
import { formatDateTime, toDate } from "@/lib/format";
import type { periods } from "@/lib/labels";
import { useOrg } from "@/lib/org";
import { formatLatency, requestOutcome } from "@/lib/trace";
import { millis } from "@/lib/uptime";

const selections = [
  { value: "newest", label: "En yeni", selection: RequestSelection.NEWEST },
  { value: "slowest", label: "En yavaş", selection: RequestSelection.SLOWEST },
  { value: "failed", label: "Hatalı", selection: RequestSelection.FAILED },
] as const;
type Selection = (typeof selections)[number]["value"];

function requestColumns(slow: number): DataColumn<EndpointRequest>[] {
  return [
    {
      id: "started",
      header: "Zaman",
      hideable: false,
      value: (r) => toDate(r.startedAt),
      cell: (r) => <span className="whitespace-nowrap">{formatDateTime(r.startedAt)}</span>,
    },
    {
      id: "duration",
      header: "Süre",
      align: "end",
      hideable: false,
      exportValue: (r) => millis(r.duration),
      cell: (r) => (
        <span className={millis(r.duration) >= slow ? "font-medium text-status-warning-fg" : undefined}>
          {formatLatency(millis(r.duration))}
        </span>
      ),
    },
    {
      id: "result",
      header: "Sonuç",
      hideable: false,
      mobile: "trailing",
      exportValue: (r) => requestOutcome(r.failed, r.httpStatus).label,
      cell: (r) => {
        const { label, tone } = requestOutcome(r.failed, r.httpStatus);
        return <ToneBadge tone={tone}>{label}</ToneBadge>;
      },
    },
    {
      id: "customer",
      header: "Müşteri",
      hideable: false,
      value: (r) => r.customer?.name || r.customer?.key,
    },
    { id: "release", header: "Sürüm", hideable: false, value: (r) => r.release },
    { id: "server", header: "Sunucu", hideable: false, value: (r) => r.serverName },
  ];
}

/** Single requests of an endpoint: the newest, the slowest or the failed ones. */
export function EndpointRequests({
  endpointId,
  filter,
  slow,
}: {
  endpointId: string;
  filter: { period: (typeof periods)[number]["value"]; environment: string; customer: string };
  slow: number;
}) {
  const org = useOrg();
  const [shown, setShown] = useState<Selection>("newest");
  const selection = selections.find((s) => s.value === shown)?.selection;
  const q = useInfiniteQuery(
    TraceService.method.listEndpointRequests,
    { id: endpointId, ...filter, selection, pageSize: 20, pageToken: "" },
    { pageParamKey: "pageToken", getNextPageParam: (last) => last.nextPageToken || undefined },
  );
  return (
    <Section
      title="İstekler"
      description="Bir isteği açınca adımları ve logları görünür. Eski isteklerin yalnız özeti kalır."
      bleed
      actions={
        <Segmented
          size="sm"
          label="Hangi istekler"
          value={shown}
          onValueChange={setShown}
          options={selections.map(({ value, label }) => ({ value, label }))}
        />
      }
    >
      <DataTable
        flush
        caption="İstekler"
        columns={requestColumns(slow)}
        rows={q.data?.pages.flatMap((p) => p.requests) ?? []}
        getRowId={(r) => r.id}
        itemLabel="istek"
        mobileSkipEmpty
        manual
        loading={q.isPending}
        error={q.error ? <ErrorState error={q.error} onRetry={() => void q.refetch()} /> : undefined}
        empty={
          <EmptyState
            title={shown === "failed" ? "Hatalı istek yok" : "Bu dönemde saklanan istek yok"}
            className="py-10"
          />
        }
        onLoadMore={q.hasNextPage ? () => void q.fetchNextPage() : undefined}
        loadingMore={q.isFetchingNextPage}
        renderLink={(r, { children, ...props }) =>
          r.hasTrace ? (
            <Link to="/o/$org/traces/$traceId" params={{ org: org.slug, traceId: r.traceId }} {...props}>
              {children}
            </Link>
          ) : (
            children
          )
        }
      />
    </Section>
  );
}
