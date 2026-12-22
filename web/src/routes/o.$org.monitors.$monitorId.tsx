import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { createConnectQueryKey, useInfiniteQuery, useMutation, useQuery } from "@connectrpc/connect-query";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { DescriptionItem, DescriptionList } from "@kentos/components/common/description-list";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { StatStrip } from "@kentos/components/common/stat-strip";
import { PageAction, PageActionMenu, PageBreadcrumb } from "@kentos/components/layout/page";
import { cn } from "@kentos/components/lib/utils";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { EllipsisIcon, PauseIcon, PencilIcon, PlayIcon, TimerIcon, Trash2Icon } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { gutter, Page, Section, useDocumentTitle } from "@/components/app/page";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState, ErrorState } from "@/components/common/states";
import { MonitorDialog } from "@/components/monitor/monitor-dialog";
import { MonitorSetup } from "@/components/monitor/setup";
import {
  CheckInBadge,
  checkInStatus,
  durationMs,
  headlineEnv,
  MonitorBadge,
  monitorStatus,
} from "@/components/monitor/status";
import { type CheckIn, CheckInStatus, type Monitor, MonitorService } from "@/gen/izci/api/v1/monitor_pb";
import { crontabOf, describeSchedule } from "@/lib/cron";
import { errorMessage, failWith } from "@/lib/errors";
import { formatDuration, formatNumber, formatShortDate, formatTime, toDate } from "@/lib/format";
import { useOrg } from "@/lib/org";
import { canAdmin } from "@/lib/session";

export const Route = createFileRoute("/o/$org/monitors/$monitorId")({
  component: MonitorPage,
});

function MonitorPage() {
  const org = useOrg();
  const { monitorId } = Route.useParams();
  const get = useQuery(MonitorService.method.getMonitor, { id: monitorId }, { refetchInterval: 30_000 });
  const m = get.data?.monitor;
  useDocumentTitle(m?.name);
  if (get.error) {
    return (
      <div className={cn("py-10", gutter)}>
        <ErrorState error={get.error} onRetry={() => void get.refetch()} className="card" />
      </div>
    );
  }
  if (!m) {
    return (
      <div className={cn("space-y-4 py-6", gutter)}>
        <Skeleton className="h-10 w-1/3" />
        <Skeleton className="h-24 w-full" />
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }
  return <MonitorView key={m.id} monitor={m} orgSlug={org.slug} />;
}

function MonitorView({ monitor: m, orgSlug }: { monitor: Monitor; orgSlug: string }) {
  const org = useOrg();
  const admin = canAdmin(org.role);
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const refresh = () =>
    qc.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: MonitorService,
        transport: org.transport,
        cardinality: undefined,
      }),
    });
  const update = useMutation(MonitorService.method.updateMonitor, {
    onSuccess: (res) => {
      toast.success(res.monitor?.paused ? "İzleyici duraklatıldı" : "İzleyici sürdürülüyor");
      void refresh();
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const remove = useMutation(MonitorService.method.deleteMonitor, {
    onSuccess: () => {
      toast.success("İzleyici silindi");
      void refresh();
      void navigate({ to: "/o/$org/monitors", params: { org: orgSlug } });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const env = headlineEnv(m);
  const cron = crontabOf(m);

  return (
    <Page
      icon={TimerIcon}
      title={m.name}
      meta={<MonitorBadge monitor={m} />}
      breadcrumb={
        <PageBreadcrumb>
          <Link to="/o/$org/monitors" params={{ org: orgSlug }}>
            Zamanlanmış görevler
          </Link>
          <span className="font-mono">{m.slug}</span>
        </PageBreadcrumb>
      }
      description={
        <>
          {describeSchedule(m.schedule)}
          {cron && describeSchedule(m.schedule) !== cron ? (
            <>
              {" "}
              (<span className="font-mono">{cron}</span>)
            </>
          ) : null}
          , {m.timezone}. Proje:{" "}
          <Link
            to="/o/$org/projects/$slug"
            params={{ org: orgSlug, slug: m.project?.slug ?? "" }}
            className="text-link hover:underline"
          >
            {m.project?.name}
          </Link>
        </>
      }
      actions={
        admin ? (
          <>
            <PageAction
              icon={m.paused ? PlayIcon : PauseIcon}
              label={m.paused ? "Sürdür" : "Duraklat"}
              description={m.paused ? "Kaçırılan çalışmalar yeniden uyarı üretir" : "Uyarılar durdurulur"}
              disabled={update.isPending}
              onClick={() => update.mutate({ id: m.id, paused: !m.paused })}
            />
            <PageAction icon={PencilIcon} label="Düzenle" onClick={() => setEditing(true)} />
            <PageActionMenu icon={EllipsisIcon} label="Diğer işlemler" hideLabel>
              <PageAction
                icon={Trash2Icon}
                label="İzleyiciyi sil"
                variant="destructive"
                onClick={() => setDeleting(true)}
              />
            </PageActionMenu>
          </>
        ) : null
      }
    >
      <div className={cn("space-y-4", gutter)}>
        <StatStrip
          stats={[
            {
              label: "Son çalışma",
              value: env?.lastCheckInAt ? <RelativeTime value={env.lastCheckInAt} /> : "Henüz yok",
              note: env ? monitorStatus[env.status].label : undefined,
            },
            {
              label:
                !m.paused && env?.nextCheckInAt && (toDate(env.nextCheckInAt)?.getTime() ?? 0) < Date.now()
                  ? "Beklenen çalışma"
                  : "Sonraki çalışma",
              value: m.paused ? (
                "Duraklatıldı"
              ) : env?.nextCheckInAt ? (
                <RelativeTime value={env.nextCheckInAt} upcoming />
              ) : (
                "İlk çalışmadan sonra"
              ),
              note:
                env?.nextCheckInLatest && !m.paused
                  ? `En geç ${shortDateTime(env.nextCheckInLatest)}`
                  : undefined,
            },
            {
              label: "Art arda sorun",
              value: formatNumber(env?.failures ?? 0),
              note: `Eşik ${m.failureThreshold}`,
            },
            {
              label: "Açık hata kaydı",
              value: env?.issue ? (
                <Link
                  to="/o/$org/issues/$issueId"
                  params={{ org: orgSlug, issueId: env.issue.shortId }}
                  className="text-link hover:underline"
                >
                  {env.issue.shortId}
                </Link>
              ) : (
                "Yok"
              ),
              note: env?.issue ? `${m.recoveryThreshold} başarılı çalışmada kapanır` : undefined,
            },
          ]}
        />

        {m.environments.length > 1 ? <Environments monitor={m} orgSlug={orgSlug} /> : null}
        <Runs monitor={m} />

        <div className="grid grid-cols-1 gap-4 xl:grid-cols-[minmax(0,1fr)_22rem]">
          <MonitorSetup monitor={m} />
          <Section title="Ayarlar">
            <DescriptionList layout="inline">
              <DescriptionItem label="Kısa ad" mono>
                {m.slug}
              </DescriptionItem>
              <DescriptionItem label="Gecikme payı">{m.checkinMarginMinutes} dk</DescriptionItem>
              <DescriptionItem label="En uzun çalışma">{m.maxRuntimeMinutes} dk</DescriptionItem>
              <DescriptionItem label="Hata eşiği">{m.failureThreshold} sorun</DescriptionItem>
              <DescriptionItem label="Toparlanma eşiği">{m.recoveryThreshold} başarı</DescriptionItem>
            </DescriptionList>
          </Section>
        </div>
      </div>

      <MonitorDialog
        open={editing}
        onOpenChange={setEditing}
        monitor={m}
        onSaved={() => {
          setEditing(false);
          toast.success("İzleyici güncellendi");
          void refresh();
        }}
      />
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        tone="danger"
        icon={Trash2Icon}
        title={`“${m.name}” izleyicisi silinsin mi?`}
        description="İzleyici ve çalışma geçmişi silinir. Açtığı hata kayıtları kalır. Görev check-in göndermeyi sürdürürse izleyici yeniden oluşmaz; monitor_config gönderiyorsa oluşur."
        confirmLabel="İzleyiciyi sil"
        pendingLabel="Siliniyor…"
        onConfirm={() => remove.mutateAsync({ id: m.id }).catch(failWith)}
      />
    </Page>
  );
}

function Environments({ monitor: m, orgSlug }: { monitor: Monitor; orgSlug: string }) {
  return (
    <Section title="Ortamlar" description="Görevin çalıştığı her ortamın durumu ayrı izlenir." bleed>
      <ul className="divide-y">
        {m.environments.map((e) => (
          <li key={e.environment} className="flex flex-wrap items-center gap-x-5 gap-y-1 px-(--card-p) py-3">
            <span className="min-w-28 font-medium">{e.environment}</span>
            <MonitorBadge monitor={m} env={e} />
            <span className="text-muted-foreground text-sm">
              Son {e.lastCheckInAt ? <RelativeTime value={e.lastCheckInAt} /> : "yok"}
            </span>
            {e.issue ? (
              <Link
                to="/o/$org/issues/$issueId"
                params={{ org: orgSlug, issueId: e.issue.shortId }}
                className="ml-auto font-mono text-link text-sm hover:underline"
              >
                {e.issue.shortId}
              </Link>
            ) : null}
          </li>
        ))}
      </ul>
    </Section>
  );
}

/** "15 Ara 14:32"; the year and the seconds are in the hover text of the relative time. */
function shortDateTime(value: Timestamp | undefined) {
  const d = toDate(value);
  return d ? `${formatShortDate(d)} ${formatTime(d)}` : "";
}

/** How late a run started; a minute either way is on time. */
function Delay({ run: r }: { run: CheckIn }) {
  const started = toDate(r.startedAt);
  const expected = toDate(r.expectedAt);
  if (!expected) return <span className="text-muted-foreground">Plan dışı</span>;
  const at = <span className="text-muted-foreground">{formatTime(expected)}</span>;
  // A missed run never started: its record's time is when that was noticed.
  if (!started || r.status === CheckInStatus.MISSED) return at;
  const late = started.getTime() - expected.getTime();
  return (
    <>
      {at}, {late < 60_000 ? "zamanında" : `${formatDuration(late)} geç`}
    </>
  );
}

function runColumns(multiEnv: boolean): DataColumn<CheckIn>[] {
  const columns: DataColumn<CheckIn>[] = [
    {
      id: "status",
      header: "Durum",
      hideable: false,
      exportValue: (r) => checkInStatus[r.status].label,
      cell: (r) => <CheckInBadge status={r.status} />,
    },
    {
      id: "started",
      header: "Başladı",
      hideable: false,
      mobile: "trailing",
      value: (r) => toDate(r.startedAt),
      cell: (r) => (
        <span className="whitespace-nowrap">
          <span className="max-md:hidden">{shortDateTime(r.startedAt)}, </span>
          <RelativeTime value={r.startedAt} className="text-muted-foreground" />
        </span>
      ),
    },
    {
      id: "expected",
      header: "Beklenen",
      hideable: false,
      value: (r) => toDate(r.expectedAt),
      cell: (r) => <Delay run={r} />,
    },
    {
      id: "duration",
      header: "Süre",
      hideable: false,
      align: "end",
      value: (r) => {
        const d = durationMs(r);
        return d === undefined ? undefined : formatDuration(d);
      },
    },
  ];
  if (multiEnv)
    columns.push({ id: "environment", header: "Ortam", hideable: false, value: (r) => r.environment });
  columns.push({
    id: "release",
    header: "Sürüm",
    hideable: false,
    value: (r) => r.release,
    className: "font-mono text-muted-foreground",
  });
  return columns;
}

function Runs({ monitor: m }: { monitor: Monitor }) {
  const runs = useInfiniteQuery(
    MonitorService.method.listCheckIns,
    { monitorId: m.id, pageSize: 20, pageToken: "" },
    {
      pageParamKey: "pageToken",
      getNextPageParam: (last) => last.nextPageToken || undefined,
      refetchInterval: 30_000,
    },
  );
  const rows = runs.data?.pages.flatMap((p) => p.checkIns) ?? [];
  return (
    <Section title="Çalışmalar" description="En yeni çalışma en üstte." bleed>
      <DataTable
        flush
        caption="Çalışmalar"
        columns={runColumns(m.environments.length > 1)}
        rows={rows}
        getRowId={(r) => r.id}
        itemLabel="çalışma"
        mobileSkipEmpty
        manual
        loading={runs.isPending}
        error={runs.error ? <ErrorState error={runs.error} onRetry={() => void runs.refetch()} /> : undefined}
        empty={
          <EmptyState title="Henüz çalışma yok" className="py-10">
            Görev ilk check-in'ini gönderdiğinde burada görünür.
          </EmptyState>
        }
        onLoadMore={runs.hasNextPage ? () => void runs.fetchNextPage() : undefined}
        loadingMore={runs.isFetchingNextPage}
      />
    </Section>
  );
}
