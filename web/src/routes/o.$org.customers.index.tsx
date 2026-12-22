import { useInfiniteQuery } from "@connectrpc/connect-query";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { ArrowDownWideNarrowIcon, Building2Icon } from "lucide-react";
import { ListSearch, PeriodSelect, parsePeriod } from "@/components/app/filters";
import { gutter, Page } from "@/components/app/page";
import { Sparkline } from "@/components/charts/sparkline";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState, ErrorState } from "@/components/common/states";
import { HealthLabel, healthLabels } from "@/components/customer/health";
import { CustomerService, CustomerSort, type CustomerSummary } from "@/gen/izci/api/v1/customer_pb";
import { loadEveryPage, maxExportRows } from "@/lib/export";
import { formatCompact, toDate } from "@/lib/format";
import { useOrg } from "@/lib/org";

// Plain keys for URL validation: route definitions stay in the entry chunk,
// so they must not pull in generated message code.
const sortKeys = ["events", "issues", "last_seen", "name"] as const;
type SortKey = (typeof sortKeys)[number];

const sorts: Record<SortKey, { value: CustomerSort; label: string }> = {
  events: { value: CustomerSort.EVENTS, label: "Olay sayısı" },
  issues: { value: CustomerSort.ISSUES, label: "Açık hata sayısı" },
  last_seen: { value: CustomerSort.LAST_SEEN, label: "Son görülme" },
  name: { value: CustomerSort.NAME, label: "Ad" },
};
type CustomersSearch = { query?: string; sort?: SortKey; period?: string };

export const Route = createFileRoute("/o/$org/customers/")({
  validateSearch: (s: Record<string, unknown>): CustomersSearch => ({
    query: typeof s.query === "string" && s.query ? s.query : undefined,
    sort: sortKeys.find((k) => k === s.sort),
    period: typeof s.period === "string" ? s.period : undefined,
  }),
  component: CustomersPage,
});

const columns: DataColumn<CustomerSummary>[] = [
  {
    id: "name",
    header: "Müşteri",
    hideable: false,
    value: (c) => c.customer?.name || c.customer?.key,
    cell: (c) => (
      <>
        <span className="block truncate">{c.customer?.name || c.customer?.key}</span>
        <span className="block truncate font-mono font-normal text-muted-foreground text-xs">
          {c.customer?.key}
        </span>
      </>
    ),
  },
  {
    id: "health",
    header: "Durum",
    mobile: "trailing",
    exportValue: (c) => healthLabels[c.health].label,
    cell: (c) => <HealthLabel health={c.health} />,
  },
  {
    id: "trend",
    header: "Eğilim",
    mobile: "hidden",
    cell: (c) => <Sparkline series={c.series} className="h-5 w-24" />,
  },
  {
    id: "events",
    header: "Olay",
    align: "end",
    value: (c) => c.periodEvents,
    cell: (c) => formatCompact(c.periodEvents),
  },
  { id: "open", header: "Açık hata", align: "end", value: (c) => c.unresolvedIssues },
  { id: "new", header: "Yeni", align: "end", value: (c) => c.newIssues },
  { id: "projects", header: "Proje", align: "end", value: (c) => c.affectedProjects },
  {
    id: "seen",
    header: "Son görülme",
    align: "end",
    value: (c) => toDate(c.customer?.lastSeen),
    cell: (c) => <RelativeTime value={c.customer?.lastSeen} className="text-muted-foreground" />,
  },
];

function CustomersPage() {
  const org = useOrg();
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const period = parsePeriod(search.period, "7d");
  const sort = search.sort ?? "events";
  const filter = { query: search.query ?? "", period: period.value, sort: sorts[sort].value };
  const list = useInfiniteQuery(
    CustomerService.method.listCustomers,
    { ...filter, pageSize: 50, pageToken: "" },
    { pageParamKey: "pageToken", getNextPageParam: (last) => last.nextPageToken || undefined },
  );
  const rows = list.data?.pages.flatMap((p) => p.customers) ?? [];
  const setSearch = (patch: Partial<CustomersSearch>) =>
    void navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true });

  return (
    <Page
      icon={Building2Icon}
      title="Müşteriler"
      description="Uygulamalarınızı kullanan kurumlar ve hatalardan ne kadar etkilendikleri"
    >
      <div className={gutter}>
        <DataTable
          caption="Müşteriler"
          className="max-sm:-mx-4 max-sm:rounded-none max-sm:border-x-0"
          columns={columns}
          rows={rows}
          getRowId={(c) => c.customer?.id ?? ""}
          itemLabel="müşteri"
          manual
          loading={list.isPending}
          error={
            list.error ? <ErrorState error={list.error} onRetry={() => void list.refetch()} /> : undefined
          }
          empty={
            <EmptyState
              icon={Building2Icon}
              title={search.query ? "Eşleşen müşteri yok" : "Henüz müşteri yok"}
            >
              {search.query
                ? "Farklı bir ad ya da anahtar deneyin."
                : "Uygulamalarınız olaylarla birlikte müşteri bilgisini (customer.id, customer.name) gönderdiğinde müşteriler burada listelenir."}
            </EmptyState>
          }
          onLoadMore={list.hasNextPage ? () => void list.fetchNextPage() : undefined}
          loadingMore={list.isFetchingNextPage}
          exportable={{
            loadAll: (load) =>
              loadEveryPage(load, async (pageToken, signal) => {
                const { message } = await org.transport.unary(
                  CustomerService.method.listCustomers,
                  signal,
                  undefined,
                  undefined,
                  { ...filter, pageSize: 100, pageToken },
                );
                return { rows: message.customers, next: message.nextPageToken };
              }),
            maxRows: maxExportRows,
          }}
          renderLink={(c, props) => (
            <Link
              to="/o/$org/customers/$key"
              params={{ org: org.slug, key: c.customer?.key ?? "" }}
              {...props}
            />
          )}
          toolbar={
            <ListSearch
              value={search.query ?? ""}
              onChange={(q) => setSearch({ query: q || undefined })}
              placeholder="Müşteri adı ya da anahtarı"
              label="Müşteri ara"
            >
              <Select
                value={sort}
                onValueChange={(v) => setSearch({ sort: v === "events" ? undefined : (v as SortKey) })}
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
                onChange={(k) => setSearch({ period: k === "7d" ? undefined : k })}
              />
            </ListSearch>
          }
        />
      </div>
    </Page>
  );
}
