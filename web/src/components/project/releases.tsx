import { useInfiniteQuery, useQuery } from "@connectrpc/connect-query";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { useState } from "react";
import { TabHeader } from "@/components/app/settings";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState, ErrorState } from "@/components/common/states";
import { StatsPeriod } from "@/gen/izci/api/v1/common_pb";
import { type Environment, type Project, ProjectService, type Release } from "@/gen/izci/api/v1/project_pb";
import { formatNumber, toDate } from "@/lib/format";

const periods = [
  { value: StatsPeriod.LAST_24_HOURS, label: "Son 24 saat" },
  { value: StatsPeriod.LAST_7_DAYS, label: "Son 7 gün" },
  { value: StatsPeriod.LAST_14_DAYS, label: "Son 14 gün" },
  { value: StatsPeriod.LAST_30_DAYS, label: "Son 30 gün" },
];

/** A crash-free rate, never rounded up to 100 while crashes exist. */
function rate(v: number): string {
  const floored = Math.floor(v * 100) / 100;
  return `%${floored.toLocaleString("tr-TR", { maximumFractionDigits: 2 })}`;
}

function rateColor(v: number): string {
  return v >= 99.5 ? "var(--health-good)" : v >= 98 ? "var(--level-warning)" : "var(--level-error)";
}

function Rate({ value, empty }: { value: number; empty?: boolean }) {
  if (empty) return <span className="text-muted-foreground">—</span>;
  return (
    <span className="inline-flex items-center gap-1.5 tabular">
      <span aria-hidden className="size-1.5 rounded-full" style={{ background: rateColor(value) }} />
      {rate(value)}
    </span>
  );
}

const none = <span className="text-muted-foreground">—</span>;

const columns: DataColumn<Release>[] = [
  {
    id: "version",
    header: "Sürüm",
    hideable: false,
    value: (r) => r.version,
    cell: (r) => (
      <span className="block font-mono text-sm [overflow-wrap:anywhere]">
        {r.version}
        {r.commitSha ? (
          <span className="block font-normal text-muted-foreground text-xs">
            {r.url ? (
              <a href={r.url} target="_blank" rel="noreferrer" className="hover:underline">
                {r.commitSha.slice(0, 10)}
              </a>
            ) : (
              r.commitSha.slice(0, 10)
            )}
          </span>
        ) : null}
      </span>
    ),
  },
  {
    id: "new-issues",
    header: "Yeni hata",
    hideable: false,
    align: "end",
    value: (r) => r.newIssues,
  },
  {
    id: "sessions",
    header: "Oturum",
    hideable: false,
    align: "end",
    value: (r) => r.health?.sessions,
  },
  {
    id: "adoption",
    header: "Benimsenme",
    hideable: false,
    align: "end",
    value: (r) => r.health && Math.round(r.health.adoption),
    cell: (r) => (r.health ? `%${Math.round(r.health.adoption)}` : none),
  },
  {
    id: "crash-free-sessions",
    header: "Çökmesiz oturum",
    hideable: false,
    align: "end",
    value: (r) => r.health?.crashFreeSessions,
    cell: (r) =>
      r.health ? (
        <span title={`${formatNumber(r.health.crashedSessions)} çökme`}>
          <Rate value={r.health.crashFreeSessions} />
        </span>
      ) : (
        none
      ),
  },
  {
    id: "crash-free-users",
    header: "Çökmesiz kullanıcı",
    hideable: false,
    align: "end",
    value: (r) => r.health?.crashFreeUsers,
    cell: (r) =>
      r.health ? (
        <span title={`${formatNumber(r.health.users)} kullanıcı`}>
          <Rate value={r.health.crashFreeUsers} empty={r.health.users === 0n} />
        </span>
      ) : (
        none
      ),
  },
  {
    id: "deploys",
    header: "Dağıtımlar",
    hideable: false,
    className: "text-muted-foreground",
    value: (r) =>
      r.deploys
        .slice(0, 3)
        .map((d) => d.environment)
        .join(", "),
  },
  {
    id: "first-seen",
    header: "İlk görülme",
    hideable: false,
    align: "end",
    mobile: "trailing",
    value: (r) => toDate(r.firstSeen),
    cell: (r) => <RelativeTime value={r.firstSeen} className="text-muted-foreground" />,
  },
];

const environmentColumns: DataColumn<Environment>[] = [
  {
    id: "name",
    header: "Ortam",
    hideable: false,
    value: (e) => e.name,
    cell: (e) => <span className="font-mono text-sm">{e.name}</span>,
  },
  {
    id: "last",
    header: "Son olay",
    hideable: false,
    align: "end",
    mobile: "trailing",
    value: (e) => toDate(e.lastSeen),
    cell: (e) => <RelativeTime value={e.lastSeen} className="text-muted-foreground" />,
  },
];

export function ProjectReleases({ project }: { project: Project }) {
  const [period, setPeriod] = useState(StatsPeriod.LAST_14_DAYS);
  const releases = useInfiniteQuery(
    ProjectService.method.listReleases,
    { project: project.slug, pageSize: 30, pageToken: "", healthPeriod: period },
    { pageParamKey: "pageToken", getNextPageParam: (last) => last.nextPageToken || undefined },
  );
  const envs = useQuery(ProjectService.method.listEnvironments, { project: project.slug });
  return (
    <div className="grid grid-cols-1 gap-10 py-6 *:min-w-0 md:py-8">
      <section className="grid grid-cols-1 gap-5 *:min-w-0">
        <TabHeader
          title="Sürümler"
          description="Oturum bilgisi Sentry SDK'larının sürüm sağlığı verisinden gelir: bir oturum, mobil ya da masaüstü uygulamanın bir çalışması, tarayıcıda bir sayfa ziyareti ya da sunucuda bir istektir."
          actions={
            <Select value={String(period)} onValueChange={(v) => setPeriod(Number(v) as StatsPeriod)}>
              <SelectTrigger size="sm" className="w-36" aria-label="Sağlık dönemi">
                <SelectValue />
              </SelectTrigger>
              <SelectContent align="end">
                {periods.map((p) => (
                  <SelectItem key={p.value} value={String(p.value)}>
                    {p.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          }
        />
        <DataTable
          caption="Sürümler"
          columns={columns}
          rows={releases.data?.pages.flatMap((p) => p.releases) ?? []}
          getRowId={(r) => r.id}
          itemLabel="sürüm"
          mobileSkipEmpty
          manual
          loading={releases.isPending}
          error={
            releases.error ? (
              <ErrorState error={releases.error} onRetry={() => void releases.refetch()} />
            ) : undefined
          }
          empty={
            <EmptyState title="Henüz sürüm görülmedi">
              Olaylarda <code className="font-mono text-xs">release</code> alanını doldurduğunuzda ya da
              CI'dan sürüm kaydettiğinizde burada listelenir.
            </EmptyState>
          }
          onLoadMore={releases.hasNextPage ? () => void releases.fetchNextPage() : undefined}
          loadingMore={releases.isFetchingNextPage}
        />
      </section>
      <section className="grid grid-cols-1 gap-5 *:min-w-0">
        <TabHeader title="Ortamlar" description="Olayların geldiği ortamlar ve en son ne zaman geldikleri." />
        <DataTable
          caption="Ortamlar"
          columns={environmentColumns}
          rows={envs.data?.environments ?? []}
          getRowId={(e) => e.name}
          itemLabel="ortam"
          exportable={false}
          loading={envs.isPending}
          empty={<EmptyState title="Henüz ortam görülmedi" />}
        />
      </section>
    </div>
  );
}
