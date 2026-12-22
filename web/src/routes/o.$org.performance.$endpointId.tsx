import { useQuery } from "@connectrpc/connect-query";
import { StackedBars } from "@kentos/components/charts/stacked-bars";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { FilterChip } from "@kentos/components/common/filter-chip";
import { StatStrip } from "@kentos/components/common/stat-strip";
import { PageBreadcrumb } from "@kentos/components/layout/page";
import { cn } from "@kentos/components/lib/utils";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { GaugeIcon, LayersIcon, XIcon } from "lucide-react";
import { PeriodSelect, parsePeriod } from "@/components/app/filters";
import { gutter, Page, Section, useDocumentTitle } from "@/components/app/page";
import { EmptyState, ErrorState } from "@/components/common/states";
import { endpointName, FailureRate, latencyOf, opLabel } from "@/components/trace/endpoint";
import { EndpointRequests } from "@/components/trace/endpoint-requests";
import { type EndpointCustomer, type GetEndpointResponse, TraceService } from "@/gen/izci/api/v1/trace_pb";
import { formatCompact, formatNumber, toDate } from "@/lib/format";
import { periods } from "@/lib/labels";
import { useOrg } from "@/lib/org";
import { formatFailureRate } from "@/lib/trace";
import { millis } from "@/lib/uptime";

type EndpointSearch = { period?: string; environment?: string; customer?: string };
const text = (v: unknown) => (typeof v === "string" && v ? v : undefined);

export const Route = createFileRoute("/o/$org/performance/$endpointId")({
  validateSearch: (s: Record<string, unknown>): EndpointSearch => ({
    period: s.period === "1h" ? undefined : text(s.period),
    environment: text(s.environment),
    customer: text(s.customer),
  }),
  component: EndpointPage,
});

function EndpointPage() {
  const org = useOrg();
  const { endpointId } = Route.useParams();
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const period = parsePeriod(search.period, "24h");
  const q = useQuery(
    TraceService.method.getEndpoint,
    {
      id: endpointId,
      period: period.value,
      environment: search.environment ?? "",
      customer: search.customer ?? "",
    },
    { placeholderData: (prev) => prev, refetchInterval: 60_000 },
  );
  const e = q.data?.endpoint;
  useDocumentTitle(e ? endpointName(e) : undefined);
  if (!q.data || !e) {
    return (
      <div className={cn("space-y-4 py-6", gutter)}>
        {q.error ? (
          <ErrorState error={q.error} onRetry={() => void q.refetch()} className="card" />
        ) : (
          <>
            <Skeleton className="h-10 w-1/3" />
            <Skeleton className="h-24 w-full" />
            <Skeleton className="h-64 w-full" />
          </>
        )}
      </div>
    );
  }
  const setSearch = (patch: Partial<EndpointSearch>) =>
    void navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true, resetScroll: false });
  const environments = [...new Set([...q.data.environments, search.environment ?? ""])].filter(Boolean);
  const label = periods.find((p) => p.value === period.value)?.label ?? "";
  const customer = q.data.customers.find((c) => c.customer?.key === search.customer)?.customer;

  return (
    <Page
      icon={GaugeIcon}
      title={endpointName(e)}
      breadcrumb={
        <PageBreadcrumb>
          <Link to="/o/$org/performance" params={{ org: org.slug }}>
            Performans
          </Link>
          <Link to="/o/$org/performance" params={{ org: org.slug }} search={{ project: e.project?.slug }}>
            {e.project?.name}
          </Link>
        </PageBreadcrumb>
      }
      description={opLabel(e.op)}
      filters={
        <>
          <Select
            value={search.environment ?? "*"}
            onValueChange={(v) => setSearch({ environment: v === "*" ? undefined : v })}
          >
            <SelectTrigger size="sm" aria-label="Ortam">
              <LayersIcon className="size-3.5 text-muted-foreground" />
              <SelectValue />
            </SelectTrigger>
            <SelectContent align="end">
              <SelectItem value="*">Tüm ortamlar</SelectItem>
              {environments.map((v) => (
                <SelectItem key={v} value={v}>
                  {v}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <PeriodSelect
            value={period.key}
            exclude={["1h"]}
            onChange={(k) => setSearch({ period: k === "24h" ? undefined : k })}
          />
        </>
      }
    >
      <div className={cn("space-y-4", gutter)}>
        {search.customer ? (
          <FilterChip
            selected
            icon={XIcon}
            aria-label="Müşteri filtresini kaldır"
            onClick={() => setSearch({ customer: undefined })}
          >
            Müşteri: {customer?.name || search.customer}
          </FilterChip>
        ) : null}
        <Figures data={q.data} label={label} />
        <History data={q.data} label={label} />
        {q.data.customers.length > 0 ? <Customers rows={q.data.customers} search={search} /> : null}
        <EndpointRequests
          endpointId={e.id}
          filter={{
            period: period.value,
            environment: search.environment ?? "",
            customer: search.customer ?? "",
          }}
          slow={millis(q.data.slowThreshold)}
        />
      </div>
    </Page>
  );
}

function Figures({ data, label }: { data: GetEndpointResponse; label: string }) {
  const s = data.endpoint?.stats;
  return (
    <StatStrip
      stats={[
        { label: "İstek", value: formatCompact(s?.count ?? 0n), note: label },
        { label: "Ortanca süre", value: latencyOf(s, "p50"), note: `Ortalama ${latencyOf(s, "average")}` },
        { label: "%95 süresi", value: latencyOf(s, "p95"), note: `En uzun ${latencyOf(s, "max")}` },
        {
          label: "Hata oranı",
          value: formatFailureRate(s?.failed ?? 0n, s?.count ?? 0n),
          note: `${formatNumber(s?.failed ?? 0n)} hatalı istek`,
        },
      ]}
    />
  );
}

function History({ data, label }: { data: GetEndpointResponse; label: string }) {
  const step = millis(data.interval);
  const points = (pick: (b: GetEndpointResponse["buckets"][number]) => number) =>
    data.buckets.map((b) => ({ t: toDate(b.start) ?? new Date(0), v: pick(b) }));
  if (!data.endpoint?.stats?.count) {
    return (
      <Section title="Zaman içinde" description={label}>
        <EmptyState title="Bu dönemde istek yok" className="py-10">
          Dönemi ya da filtreleri değiştirin.
        </EmptyState>
      </Section>
    );
  }
  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
      <Section title="%95 süresi" description="Milisaniye; 20 istekten 19'u bundan hızlı">
        <div role="img" aria-label={`${label}: yüzde 95 yanıt süreleri, milisaniye`}>
          <StackedBars
            height={190}
            step={step}
            layers={[
              {
                key: "p95",
                label: "%95 süresi (ms)",
                color: "var(--primary)",
                points: points((b) => Math.round(millis(b.stats?.p95))),
              },
            ]}
          />
        </div>
      </Section>
      <Section title="İstek sayısı" description="Hatalı istekler kırmızı gösterilir">
        <div role="img" aria-label={`${label}: istek sayıları`}>
          <StackedBars
            height={190}
            step={step}
            layers={[
              {
                key: "failed",
                label: "Hatalı",
                color: "var(--level-error)",
                points: points((b) => Number(b.stats?.failed ?? 0n)),
              },
              {
                key: "ok",
                label: "Başarılı",
                color: "var(--primary)",
                points: points((b) => Number((b.stats?.count ?? 0n) - (b.stats?.failed ?? 0n))),
              },
            ]}
          />
        </div>
      </Section>
    </div>
  );
}

const customerColumns: DataColumn<EndpointCustomer>[] = [
  {
    id: "name",
    header: "Müşteri",
    hideable: false,
    value: (c) => c.customer?.name || c.customer?.key,
  },
  {
    id: "count",
    header: "İstek",
    align: "end",
    hideable: false,
    value: (c) => c.stats?.count,
    cell: (c) => formatNumber(c.stats?.count ?? 0n),
  },
  {
    id: "p50",
    header: "Ortanca",
    align: "end",
    hideable: false,
    exportValue: (c) => millis(c.stats?.p50),
    cell: (c) => latencyOf(c.stats, "p50"),
  },
  {
    id: "p95",
    header: "%95",
    align: "end",
    hideable: false,
    exportValue: (c) => millis(c.stats?.p95),
    cell: (c) => latencyOf(c.stats, "p95"),
  },
  {
    id: "failures",
    header: "Hata oranı",
    align: "end",
    hideable: false,
    exportValue: (c) => formatFailureRate(c.stats?.failed ?? 0n, c.stats?.count ?? 0n),
    cell: (c) => <FailureRate stats={c.stats} />,
  },
];

function Customers({ rows, search }: { rows: EndpointCustomer[]; search: EndpointSearch }) {
  return (
    <Section title="Müşterilere göre" description="En çok istek gönderen 20 müşteri" bleed>
      <DataTable
        flush
        caption="Müşterilere göre"
        columns={customerColumns}
        rows={rows}
        getRowId={(c) => c.customer?.key ?? ""}
        itemLabel="müşteri"
        renderLink={(c, props) => (
          <Link
            from={Route.fullPath}
            search={{ ...search, customer: c.customer?.key }}
            resetScroll={false}
            {...props}
          />
        )}
      />
    </Section>
  );
}
