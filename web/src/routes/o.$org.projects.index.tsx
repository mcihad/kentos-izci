import { useQuery } from "@connectrpc/connect-query";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { PageAction } from "@kentos/components/layout/page";
import { filterRows } from "@kentos/components/lib/foreign-key";
import { Button } from "@kentos/components/ui/button";
import { createFileRoute, Link } from "@tanstack/react-router";
import { BoxesIcon, PlusIcon } from "lucide-react";
import { useState } from "react";
import { ListSearch } from "@/components/app/filters";
import { gutter, Page } from "@/components/app/page";
import { Sparkline } from "@/components/charts/sparkline";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState, ErrorState } from "@/components/common/states";
import { NewProjectDialog } from "@/components/project/new-project";
import { type Project, ProjectService } from "@/gen/izci/api/v1/project_pb";
import { formatCompact, toDate } from "@/lib/format";
import { platformLabel } from "@/lib/labels";
import { useOrg } from "@/lib/org";
import { canAdmin } from "@/lib/session";

export const Route = createFileRoute("/o/$org/projects/")({
  validateSearch: (s: Record<string, unknown>): { q?: string } => ({
    q: typeof s.q === "string" && s.q ? s.q : undefined,
  }),
  component: ProjectsPage,
});

const repositoryOf = (p: Project) => (p.repository ? `${p.repository.owner}/${p.repository.name}` : "");

const columns: DataColumn<Project>[] = [
  {
    id: "name",
    header: "Proje",
    hideable: false,
    sortable: true,
    value: (p) => p.name,
    cell: (p) => (
      <>
        <span className="block truncate">{p.name}</span>
        <span className="block truncate font-mono font-normal text-muted-foreground text-xs">{p.slug}</span>
      </>
    ),
  },
  {
    id: "platform",
    header: "Platform",
    sortable: true,
    mobile: "trailing",
    className: "text-muted-foreground",
    value: (p) => platformLabel(p.platform),
  },
  {
    id: "repository",
    header: "Depo",
    sortable: true,
    className: "font-mono text-muted-foreground",
    value: repositoryOf,
  },
  {
    id: "trend",
    header: "Son 24 saat",
    mobile: "hidden",
    cell: (p) => <Sparkline series={p.stats?.series24h} className="h-5 w-24" />,
  },
  {
    id: "events",
    header: "Olay (24 sa)",
    sortable: true,
    align: "end",
    value: (p) => p.stats?.events24h ?? 0n,
    cell: (p) => formatCompact(p.stats?.events24h ?? 0n),
  },
  {
    id: "open",
    header: "Açık hata",
    sortable: true,
    align: "end",
    value: (p) => p.stats?.unresolvedIssues ?? 0,
  },
  {
    id: "last",
    header: "Son olay",
    sortable: true,
    align: "end",
    value: (p) => toDate(p.stats?.lastEventAt),
    cell: (p) => (
      <span className="text-muted-foreground">
        {p.stats?.lastEventAt ? <RelativeTime value={p.stats.lastEventAt} /> : "henüz yok"}
      </span>
    ),
  },
];

function ProjectsPage() {
  const org = useOrg();
  const { q = "" } = Route.useSearch();
  const navigate = Route.useNavigate();
  const projects = useQuery(ProjectService.method.listProjects, {});
  const [creating, setCreating] = useState(false);
  const all = projects.data?.projects ?? [];
  const rows = filterRows(all, q, (p) =>
    [p.name, p.slug, platformLabel(p.platform), repositoryOf(p)].join(" "),
  );

  return (
    <Page
      icon={BoxesIcon}
      title="Projeler"
      description="Hata gönderen uygulamalar ve servisler"
      actions={
        canAdmin(org.role) ? (
          <PageAction
            icon={PlusIcon}
            label="Yeni proje"
            description="Bir uygulama için DSN alın"
            variant="default"
            onClick={() => setCreating(true)}
          />
        ) : null
      }
    >
      <div className={gutter}>
        <DataTable
          caption="Projeler"
          className="max-sm:-mx-4 max-sm:rounded-none max-sm:border-x-0"
          columns={columns}
          rows={rows}
          getRowId={(p) => p.id}
          itemLabel="proje"
          mobileSkipEmpty
          loading={projects.isPending}
          error={
            projects.error ? (
              <ErrorState error={projects.error} onRetry={() => void projects.refetch()} />
            ) : undefined
          }
          empty={
            q ? (
              <EmptyState title="Eşleşen proje yok">
                Farklı bir ad, kısa ad ya da platform deneyin.
              </EmptyState>
            ) : (
              <EmptyState
                icon={BoxesIcon}
                title="Henüz proje yok"
                action={
                  canAdmin(org.role) ? (
                    <Button size="sm" onClick={() => setCreating(true)}>
                      İlk projeyi oluştur
                    </Button>
                  ) : null
                }
              >
                Hata göndermek istediğiniz her uygulama için bir proje oluşturun.
              </EmptyState>
            )
          }
          renderLink={(p, props) => (
            <Link to="/o/$org/projects/$slug" params={{ org: org.slug, slug: p.slug }} {...props} />
          )}
          toolbar={
            all.length > 0 ? (
              <ListSearch
                value={q}
                onChange={(v) => void navigate({ search: { q: v || undefined }, replace: true })}
                placeholder="Ad, kısa ad ya da platform"
                label="Proje ara"
              />
            ) : undefined
          }
        />
      </div>
      <NewProjectDialog open={creating} onOpenChange={setCreating} />
    </Page>
  );
}
