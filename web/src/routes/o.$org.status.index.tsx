import { useQuery } from "@connectrpc/connect-query";
import { PageAction } from "@kentos/components/layout/page";
import { Button } from "@kentos/components/ui/button";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { ActivityIcon, PlusIcon } from "lucide-react";
import { useState } from "react";
import { ProjectSelect } from "@/components/app/filters";
import { gutter, Page, Section } from "@/components/app/page";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState, ErrorState } from "@/components/common/states";
import { CheckDialog } from "@/components/uptime/check-dialog";
import { CertificateDays, lastHours, UptimeBadge, UptimeStrip } from "@/components/uptime/status";
import { type UptimeCheck, UptimeOutcome, UptimeService, UptimeStatus } from "@/gen/izci/api/v1/uptime_pb";
import { formatDuration } from "@/lib/format";
import { useOrg } from "@/lib/org";
import { canAdmin } from "@/lib/session";
import { describeReason, formatAvailability, isDown, millis, shortAddress } from "@/lib/uptime";

type StatusSearch = { project?: string };

export const Route = createFileRoute("/o/$org/status/")({
  validateSearch: (s: Record<string, unknown>): StatusSearch => ({
    project: typeof s.project === "string" && s.project ? s.project : undefined,
  }),
  component: StatusPage,
});

/** Checks by project; projects and addresses that are down come first. */
function byProject(checks: UptimeCheck[]): { slug: string; name: string; checks: UptimeCheck[] }[] {
  const groups = new Map<string, { slug: string; name: string; checks: UptimeCheck[] }>();
  for (const c of checks) {
    const slug = c.project?.slug ?? "";
    const group = groups.get(slug) ?? { slug, name: c.project?.name ?? "", checks: [] };
    group.checks.push(c);
    groups.set(slug, group);
  }
  const down = (list: UptimeCheck[]) => list.filter(isDown).length;
  return [...groups.values()]
    .map((g) => ({ ...g, checks: g.checks.toSorted((a, b) => Number(isDown(b)) - Number(isDown(a))) }))
    .toSorted((a, b) => Number(down(b.checks) > 0) - Number(down(a.checks) > 0));
}

function StatusPage() {
  const org = useOrg();
  const admin = canAdmin(org.role);
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const list = useQuery(
    UptimeService.method.listUptimeChecks,
    { project: search.project ?? "" },
    { refetchInterval: 30_000 },
  );
  const [creating, setCreating] = useState(false);
  const checks = list.data?.checks ?? [];
  const down = checks.filter(isDown).length;

  return (
    <Page
      icon={ActivityIcon}
      title="Sistem durumu"
      description={
        checks.length === 0
          ? "Uygulamalarınızın dışarıdan erişilebilir olduğunu izleyin"
          : down > 0
            ? `${checks.length} adres denetleniyor, ${down} tanesine erişilemiyor`
            : `${checks.length} adres denetleniyor, açık kesinti yok`
      }
      filters={
        <ProjectSelect
          value={search.project ?? ""}
          onChange={(v) => void navigate({ search: { project: v || undefined }, replace: true })}
        />
      }
      actions={
        admin ? (
          <PageAction
            icon={PlusIcon}
            label="Adres ekle"
            description="Bir uygulamanın erişilebilirliğini denetleyin"
            variant="default"
            onClick={() => setCreating(true)}
          />
        ) : null
      }
    >
      <div className={gutter}>
        {list.isPending ? (
          <div className="card space-y-3 p-4">
            <Skeleton className="h-12 w-full" />
            <Skeleton className="h-12 w-full" />
            <Skeleton className="h-12 w-full" />
          </div>
        ) : list.error ? (
          <ErrorState error={list.error} onRetry={() => void list.refetch()} className="card" />
        ) : checks.length === 0 ? (
          <EmptyState
            icon={ActivityIcon}
            title={search.project ? "Bu projede denetlenen adres yok" : "Henüz denetlenen adres yok"}
            className="card"
            action={
              admin ? (
                <Button size="sm" onClick={() => setCreating(true)}>
                  <PlusIcon />
                  Adres ekle
                </Button>
              ) : null
            }
          >
            İzci eklediğiniz adreslere düzenli olarak istek atar; yanıt vermeyen adresi, yavaşlayan yanıtları
            ve süresi dolmak üzere olan sertifikaları gösterir.
          </EmptyState>
        ) : (
          <div className="space-y-4">
            {byProject(checks).map((g) => (
              <Section key={g.slug} title={g.name} bleed>
                <ul className="divide-y">
                  {g.checks.map((c) => (
                    <CheckRow key={c.id} check={c} />
                  ))}
                </ul>
              </Section>
            ))}
          </div>
        )}
      </div>
      <CheckDialog
        open={creating}
        onOpenChange={setCreating}
        defaultProject={search.project}
        onSaved={(c) => {
          setCreating(false);
          void navigate({ to: "/o/$org/status/$checkId", params: { org: org.slug, checkId: c.id } });
        }}
      />
    </Page>
  );
}

/** What there is to say about an address now: the outage, or how fast it answers. */
function Current({ check: c }: { check: UptimeCheck }) {
  const last = c.lastResult;
  if (c.status === UptimeStatus.DOWN && !c.paused) {
    return (
      <>
        <p className="text-balance">{describeReason(last) || "Düzeldiği doğrulanıyor"}</p>
        <p className="text-muted-foreground">
          <RelativeTime value={c.statusSince} /> başladı
        </p>
      </>
    );
  }
  return (
    <>
      <p>
        {last?.outcome === UptimeOutcome.DOWN ? (
          describeReason(last)
        ) : last?.latency ? (
          <>
            {formatDuration(millis(last.latency))} <span className="text-muted-foreground">yanıt</span>
          </>
        ) : (
          <span className="text-muted-foreground">Henüz yanıt yok</span>
        )}
      </p>
      <p className="truncate text-muted-foreground">
        <CertificateDays check={c} />
      </p>
    </>
  );
}

function CheckRow({ check: c }: { check: UptimeCheck }) {
  const org = useOrg();
  return (
    <li className="relative grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2.5 px-(--card-p) py-3.5 transition-colors duration-(--duration-fast) hover:bg-(--table-row-hover) md:grid-cols-[minmax(0,1.5fr)_auto_5rem_minmax(11.5rem,0.7fr)] md:items-center">
      <div className="col-span-full min-w-0 md:col-span-1">
        <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 md:flex-nowrap">
          <Link
            to="/o/$org/status/$checkId"
            params={{ org: org.slug, checkId: c.id }}
            className="min-w-0 truncate font-semibold text-md after:absolute after:inset-0"
          >
            {c.name}
          </Link>
          <UptimeBadge check={c} className="shrink-0" />
        </div>
        <p className="mt-0.5 truncate text-muted-foreground text-sm">{shortAddress(c.url)}</p>
      </div>
      <UptimeStrip
        buckets={c.lastDay}
        start={lastHours(c.lastDay.length)}
        step={3_600_000}
        label="Son 24 saat"
        // Ticks carry their times in tooltips, above the link that covers the row.
        className="relative z-1 col-span-full md:col-span-1"
      />
      <div className="text-sm md:text-right">
        <p className="font-medium tabular">{formatAvailability(c.availability)}</p>
        <p className="text-muted-foreground">30 gün</p>
      </div>
      <div className="min-w-0 text-right text-sm">
        <Current check={c} />
      </div>
    </li>
  );
}
