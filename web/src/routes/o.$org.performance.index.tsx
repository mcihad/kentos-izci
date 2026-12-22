import { useInfiniteQuery, useQuery } from "@connectrpc/connect-query";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { FilterBar, type FilterValue } from "@kentos/components/common/filter-bar";
import { StatStrip } from "@kentos/components/common/stat-strip";
import { Button } from "@kentos/components/ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { ArrowDownWideNarrowIcon, GaugeIcon } from "lucide-react";
import { PeriodSelect, parsePeriod } from "@/components/app/filters";
import { gutter, Page } from "@/components/app/page";
import { EmptyState, ErrorState } from "@/components/common/states";
import { endpointName, FailureRate, latencyOf, opLabel } from "@/components/trace/endpoint";
import { ProjectService } from "@/gen/izci/api/v1/project_pb";
import { EndpointSort, type TraceEndpoint, TraceService } from "@/gen/izci/api/v1/trace_pb";
import { loadEveryPage, maxExportRows } from "@/lib/export";
import { formatCompact, formatNumber } from "@/lib/format";
import { useOrg } from "@/lib/org";
import { formatFailureRate } from "@/lib/trace";
import { millis } from "@/lib/uptime";

// Plain keys for URL validation: route definitions stay in the entry chunk,
// so they must not pull in generated message code.
const sortKeys = ["time", "count", "p95", "failures", "name"] as const;
type SortKey = (typeof sortKeys)[number];

const sorts: Record<SortKey, { value: EndpointSort; label: string }> = {
  time: { value: EndpointSort.TOTAL_TIME, label: "Toplam süre" },
  count: { value: EndpointSort.COUNT, label: "İstek sayısı" },
  p95: { value: EndpointSort.P95, label: "Yavaşlık" },
  failures: { value: EndpointSort.FAILURE_RATE, label: "Hata oranı" },
  name: { value: EndpointSort.NAME, label: "Ad" },
};

type PerformanceSearch = {
  query?: string;
  project?: string;
  environment?: string;
  customer?: string;
  sort?: SortKey;
  period?: string;
};
const text = (v: unknown) => (typeof v === "string" && v ? v : undefined);

export const Route = createFileRoute("/o/$org/performance/")({
  validateSearch: (s: Record<string, unknown>): PerformanceSearch => ({
    query: text(s.query),
    project: text(s.project),
    environment: text(s.environment),
    customer: text(s.customer),
    sort: sortKeys.find((k) => k === s.sort),
    // The numbers are kept per hour; one hour says nothing.
    period: s.period === "1h" ? undefined : text(s.period),
  }),
  component: PerformancePage,
});

const columns: DataColumn<TraceEndpoint>[] = [
  {
    id: "name",
    header: "İşlem",
    hideable: false,
    value: endpointName,
    cell: (e) => (
      <>
        <span className="block truncate">{endpointName(e)}</span>
        <span className="block truncate font-normal text-muted-foreground text-xs">
          {e.project?.name}, {opLabel(e.op)}
        </span>
      </>
    ),
  },
  {
    id: "count",
    header: "İstek",
    align: "end",
    value: (e) => e.stats?.count,
    cell: (e) => formatCompact(e.stats?.count ?? 0n),
  },
  {
    id: "p50",
    header: "Ortanca",
    align: "end",
    exportValue: (e) => millis(e.stats?.p50),
    cell: (e) => latencyOf(e.stats, "p50"),
  },
  {
    id: "p95",
    header: "%95",
    align: "end",
    exportValue: (e) => millis(e.stats?.p95),
    cell: (e) => <span className="font-medium">{latencyOf(e.stats, "p95")}</span>,
  },
  {
    id: "max",
    header: "En uzun",
    align: "end",
    hidden: true,
    exportValue: (e) => millis(e.stats?.max),
    cell: (e) => latencyOf(e.stats, "max"),
  },
  {
    id: "failures",
    header: "Hata oranı",
    align: "end",
    exportValue: (e) => formatFailureRate(e.stats?.failed ?? 0n, e.stats?.count ?? 0n),
    cell: (e) => <FailureRate stats={e.stats} />,
  },
];

function PerformancePage() {
  const org = useOrg();
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const period = parsePeriod(search.period, "24h");
  const sort = search.sort ?? "time";
  const filter = {
    period: period.value,
    project: search.project ?? "",
    environment: search.environment ?? "",
    customer: search.customer ?? "",
    query: search.query ?? "",
    sort: sorts[sort].value,
  };
  const projects = useQuery(ProjectService.method.listProjects, {}, { staleTime: 60_000 });
  const list = useInfiniteQuery(
    TraceService.method.listEndpoints,
    { ...filter, pageSize: 50, pageToken: "" },
    {
      pageParamKey: "pageToken",
      getNextPageParam: (last) => last.nextPageToken || undefined,
      placeholderData: (prev) => prev,
    },
  );
  const first = list.data?.pages[0];
  const sum = first?.summary;
  const rows = list.data?.pages.flatMap((p) => p.endpoints) ?? [];
  const filtered = !!(search.query || search.project || search.environment || search.customer);
  const setSearch = (patch: Partial<PerformanceSearch>) =>
    void navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true });
  const one = (v: FilterValue) => (typeof v === "string" && v ? v : undefined);
  const nothing = !!first && !filtered && rows.length === 0 && !list.isPlaceholderData;

  return (
    <Page
      icon={GaugeIcon}
      title="Performans"
      description="Uygulamalarınızın isteklere ne kadar hızlı ve ne kadar hatasız yanıt verdiği"
    >
      <div className={`${gutter} space-y-4`}>
        {nothing ? null : (
          <StatStrip
            stats={[
              {
                label: "İstek",
                value: sum ? formatCompact(sum.count) : "—",
                note: first ? `${formatNumber(first.totalCount)} işlem` : undefined,
              },
              {
                label: "Ortanca süre",
                value: latencyOf(sum, "p50"),
                note: "İsteklerin yarısı daha hızlı",
              },
              {
                label: "%95 süresi",
                value: latencyOf(sum, "p95"),
                note: "20 istekten 19'u daha hızlı",
              },
              {
                label: "Hata oranı",
                value: sum ? formatFailureRate(sum.failed, sum.count) : "—",
                note: sum ? `${formatNumber(sum.failed)} hatalı istek` : undefined,
              },
            ]}
          />
        )}
        <DataTable
          caption="İşlemler"
          className="max-sm:-mx-4 max-sm:rounded-none max-sm:border-x-0"
          columns={columns}
          rows={rows}
          getRowId={(e) => e.id}
          itemLabel="işlem"
          manual
          loading={list.isPending}
          refreshing={list.isPlaceholderData}
          error={
            list.error ? <ErrorState error={list.error} onRetry={() => void list.refetch()} /> : undefined
          }
          empty={
            filtered ? (
              <EmptyState icon={GaugeIcon} title="Eşleşen işlem yok">
                Filtreleri ya da dönemi değiştirin.
              </EmptyState>
            ) : (
              <EmptyState
                icon={GaugeIcon}
                title="Bu dönemde ölçülen istek yok"
                action={
                  <Button size="sm" asChild>
                    <Link to="/o/$org/docs/$" params={{ org: org.slug, _splat: "izleme" }}>
                      Kurulum rehberi
                    </Link>
                  </Button>
                }
              >
                Sentry SDK'sında TracesSampleRate ayarını açtığınızda ya da OpenTelemetry verisini İzci'ye
                gönderdiğinizde istekler burada görünür.
              </EmptyState>
            )
          }
          onLoadMore={list.hasNextPage ? () => void list.fetchNextPage() : undefined}
          loadingMore={list.isFetchingNextPage}
          exportable={{
            loadAll: (load) =>
              loadEveryPage(load, async (pageToken, signal) => {
                const { message } = await org.transport.unary(
                  TraceService.method.listEndpoints,
                  signal,
                  undefined,
                  undefined,
                  { ...filter, pageSize: 100, pageToken },
                );
                return { rows: message.endpoints, next: message.nextPageToken };
              }),
            maxRows: maxExportRows,
          }}
          renderLink={(e, props) => (
            <Link
              to="/o/$org/performance/$endpointId"
              params={{ org: org.slug, endpointId: e.id }}
              search={{
                period: search.period,
                environment: search.environment,
                customer: search.customer,
              }}
              {...props}
            />
          )}
          toolbar={
            <FilterBar
              search={search.query ?? ""}
              onSearchChange={(q) => setSearch({ query: q.trim() || undefined })}
              searchDelay={300}
              searchPlaceholder="Adres ya da iş adı"
              searchLabel="İşlem ara"
              searchMaxLength={200}
              facets={[
                {
                  id: "project",
                  label: "Proje",
                  options: (projects.data?.projects ?? []).map((p) => ({ value: p.slug, label: p.name })),
                },
                {
                  id: "environment",
                  label: "Ortam",
                  options: (first?.environments ?? []).filter(Boolean).map((e) => ({ value: e, label: e })),
                },
                {
                  id: "customer",
                  label: "Müşteri",
                  options: (first?.customers ?? []).map((c) => ({
                    value: c.key,
                    label: c.name || c.key,
                    keywords: [c.key],
                  })),
                  hidden: !search.customer && !first?.customers.length,
                },
              ]}
              values={{
                project: search.project,
                environment: search.environment,
                customer: search.customer,
              }}
              onValuesChange={(v) =>
                setSearch({
                  project: one(v.project),
                  environment: one(v.environment),
                  customer: one(v.customer),
                })
              }
            >
              <Select
                value={sort}
                onValueChange={(v) => setSearch({ sort: v === "time" ? undefined : (v as SortKey) })}
              >
                <SelectTrigger size="sm" aria-label="Sıralama">
                  <ArrowDownWideNarrowIcon className="size-3.5 text-muted-foreground" />
                  <SelectValue />
                </SelectTrigger>
                <SelectContent align="end">
                  {Object.entries(sorts).map(([k, s]) => (
                    <SelectItem key={k} value={k}>
                      {s.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <PeriodSelect
                value={period.key}
                exclude={["1h"]}
                onChange={(k) => setSearch({ period: k === "24h" ? undefined : k })}
              />
            </FilterBar>
          }
        />
      </div>
    </Page>
  );
}
