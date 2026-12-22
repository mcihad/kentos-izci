import { durationFromMs } from "@bufbuild/protobuf/wkt";
import { createConnectQueryKey, useInfiniteQuery, useMutation, useQuery } from "@connectrpc/connect-query";
import { StackedBars } from "@kentos/components/charts/stacked-bars";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { DescriptionItem, DescriptionList } from "@kentos/components/common/description-list";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { StatStrip } from "@kentos/components/common/stat-strip";
import { PageAction, PageActionMenu, PageBreadcrumb } from "@kentos/components/layout/page";
import { cn } from "@kentos/components/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@kentos/components/ui/alert";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import {
  ActivityIcon,
  EllipsisIcon,
  PauseIcon,
  PencilIcon,
  PlayIcon,
  RefreshCwIcon,
  Trash2Icon,
  TriangleAlertIcon,
  WrenchIcon,
} from "lucide-react";
import { useEffect, useState } from "react";
import { toast } from "sonner";
import { PeriodSelect, parsePeriod } from "@/components/app/filters";
import { gutter, Page, Section, useDocumentTitle } from "@/components/app/page";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState, ErrorState } from "@/components/common/states";
import { CheckDialog } from "@/components/uptime/check-dialog";
import { UptimeBadge, UptimeStrip } from "@/components/uptime/status";
import {
  type UptimeCheck,
  UptimeMethod,
  type UptimeOutage,
  UptimeService,
  UptimeStatus,
} from "@/gen/izci/api/v1/uptime_pb";
import { errorMessage, failWith } from "@/lib/errors";
import {
  formatDate,
  formatDateTime,
  formatDuration,
  formatShortDate,
  formatTime,
  toDate,
} from "@/lib/format";
import { periods } from "@/lib/labels";
import { useOrg } from "@/lib/org";
import { canAdmin, canWrite } from "@/lib/session";
import {
  chartAxis,
  daysLeft,
  describeReason,
  formatAvailability,
  intervalLabel,
  millis,
  reasonHint,
  shortAddress,
} from "@/lib/uptime";

export const Route = createFileRoute("/o/$org/status/$checkId")({
  validateSearch: (s: Record<string, unknown>): { period?: string } => ({
    period: typeof s.period === "string" ? s.period : undefined,
  }),
  component: CheckPage,
});

const hour = 3_600_000;
const maintenances = [
  { hours: 1, label: "1 saat" },
  { hours: 4, label: "4 saat" },
  { hours: 24, label: "1 gün" },
  { hours: 168, label: "7 gün" },
];

function CheckPage() {
  const { checkId } = Route.useParams();
  // The result somebody asked for by hand arrives within seconds.
  const [waiting, setWaiting] = useState<{ after: number } | null>(null);
  const get = useQuery(
    UptimeService.method.getUptimeCheck,
    { id: checkId },
    {
      refetchInterval: (q) => {
        const c = q.state.data?.check;
        const first = c?.status === UptimeStatus.PENDING && !c.paused && !c.lastResult;
        return waiting || first ? 1500 : 30_000;
      },
    },
  );
  const c = get.data?.check;
  const checkedAt = toDate(c?.lastResult?.checkedAt)?.getTime() ?? 0;
  useEffect(() => {
    if (!waiting) return;
    if (checkedAt > waiting.after) {
      setWaiting(null);
      return;
    }
    const timer = setTimeout(() => setWaiting(null), 45_000);
    return () => clearTimeout(timer);
  }, [waiting, checkedAt]);
  useDocumentTitle(c?.name);
  if (get.error && !c) {
    return (
      <div className={cn("py-10", gutter)}>
        <ErrorState error={get.error} onRetry={() => void get.refetch()} className="card" />
      </div>
    );
  }
  if (!c) {
    return (
      <div className={cn("space-y-4 py-6", gutter)}>
        <Skeleton className="h-10 w-1/3" />
        <Skeleton className="h-24 w-full" />
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }
  return (
    <CheckView
      key={c.id}
      check={c}
      running={waiting !== null}
      onRun={() => setWaiting({ after: checkedAt })}
      onRunFailed={() => setWaiting(null)}
    />
  );
}

function CheckView({
  check: c,
  running,
  onRun,
  onRunFailed,
}: {
  check: UptimeCheck;
  running: boolean;
  onRun: () => void;
  onRunFailed: () => void;
}) {
  const org = useOrg();
  const admin = canAdmin(org.role);
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const refresh = () =>
    qc.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: UptimeService,
        transport: org.transport,
        cardinality: undefined,
      }),
    });
  const onError = (err: unknown) => toast.error(errorMessage(err));
  const update = useMutation(UptimeService.method.updateUptimeCheck, {
    onSuccess: (res) => {
      toast.success(res.check?.paused ? "Denetim duraklatıldı" : "Denetim sürdürülüyor");
      void refresh();
    },
    onError,
  });
  const maintain = useMutation(UptimeService.method.setUptimeMaintenance, {
    onSuccess: (res) => {
      toast.success(res.check?.maintenanceUntil ? "Bakım başladı" : "Bakım bitti");
      void refresh();
    },
    onError,
  });
  const run = useMutation(UptimeService.method.runUptimeCheck, {
    onMutate: onRun,
    onError: (err) => {
      onRunFailed();
      onError(err);
    },
  });
  const remove = useMutation(UptimeService.method.deleteUptimeCheck, {
    onSuccess: () => {
      toast.success("Denetim silindi");
      void refresh();
      void navigate({ to: "/o/$org/status", params: { org: org.slug } });
    },
  });

  return (
    <Page
      icon={ActivityIcon}
      title={c.name}
      meta={<UptimeBadge check={c} />}
      breadcrumb={
        <PageBreadcrumb>
          <Link to="/o/$org/status" params={{ org: org.slug }}>
            Sistem durumu
          </Link>
          <Link to="/o/$org/status" params={{ org: org.slug }} search={{ project: c.project?.slug }}>
            {c.project?.name}
          </Link>
        </PageBreadcrumb>
      }
      description={
        <a
          href={c.url}
          target="_blank"
          rel="noopener noreferrer"
          className="break-all text-link hover:underline"
        >
          {shortAddress(c.url)}
        </a>
      }
      actions={
        canWrite(org.role) ? (
          <>
            {c.paused ? null : (
              <>
                <PageAction
                  icon={RefreshCwIcon}
                  label={running ? "Denetleniyor…" : "Şimdi denetle"}
                  disabled={running || run.isPending}
                  onClick={() => run.mutate({ id: c.id })}
                />
                {c.maintenanceUntil ? (
                  <PageAction
                    icon={WrenchIcon}
                    label="Bakımı bitir"
                    disabled={maintain.isPending}
                    onClick={() => maintain.mutate({ id: c.id })}
                  />
                ) : (
                  <PageActionMenu icon={WrenchIcon} label="Bakım" disabled={maintain.isPending}>
                    {maintenances.map((m) => (
                      <PageAction
                        key={m.hours}
                        icon={WrenchIcon}
                        label={`${m.label} bakım`}
                        onClick={() =>
                          maintain.mutate({ id: c.id, duration: durationFromMs(m.hours * hour) })
                        }
                      />
                    ))}
                  </PageActionMenu>
                )}
              </>
            )}
            {admin ? (
              <>
                <PageAction icon={PencilIcon} label="Düzenle" onClick={() => setEditing(true)} />
                <PageActionMenu icon={EllipsisIcon} label="Diğer işlemler" hideLabel>
                  <PageAction
                    icon={c.paused ? PlayIcon : PauseIcon}
                    label={c.paused ? "Sürdür" : "Duraklat"}
                    disabled={update.isPending}
                    onClick={() => update.mutate({ id: c.id, paused: !c.paused })}
                  />
                  <PageAction
                    icon={Trash2Icon}
                    label="Denetimi sil"
                    variant="destructive"
                    onClick={() => setDeleting(true)}
                  />
                </PageActionMenu>
              </>
            ) : null}
          </>
        ) : null
      }
    >
      <div className={cn("space-y-4", gutter)}>
        <Notice check={c} />
        <Figures check={c} />
        <History check={c} />
        <Outages check={c} />
        <Section title="Ayarlar">
          <DescriptionList layout="grid" columns={3}>
            <DescriptionItem label="Sıklık">{intervalLabel(c.intervalSeconds)}</DescriptionItem>
            <DescriptionItem label="Kesinti eşiği">{c.failureThreshold} başarısız denetim</DescriptionItem>
            <DescriptionItem label="Zaman sınırı">{c.timeoutSeconds} sn</DescriptionItem>
            <DescriptionItem label="Yöntem">
              {c.method === UptimeMethod.HEAD ? "HEAD" : "GET"}
            </DescriptionItem>
            <DescriptionItem label="Beklenen kodlar" mono>
              {c.expectedStatus}
            </DescriptionItem>
            <DescriptionItem label="Ortam">{c.environment}</DescriptionItem>
            {c.expectedText ? (
              <DescriptionItem label="Sayfada aranan metin">{c.expectedText}</DescriptionItem>
            ) : null}
          </DescriptionList>
        </Section>
      </div>

      <CheckDialog
        // A dialog opened again starts from the settings as they are now.
        key={String(editing)}
        open={editing}
        onOpenChange={setEditing}
        check={c}
        onSaved={() => {
          setEditing(false);
          toast.success("Denetim güncellendi");
          void refresh();
        }}
      />
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        tone="danger"
        icon={Trash2Icon}
        title={`“${c.name}” denetimi silinsin mi?`}
        description="Adres artık denetlenmez; ölçümleri ve kesinti geçmişi silinir. Açtığı hata kayıtları çözülmüş olarak kalır."
        confirmLabel="Denetimi sil"
        pendingLabel="Siliniyor…"
        onConfirm={() => remove.mutateAsync({ id: c.id }).catch(failWith)}
      />
    </Page>
  );
}

function IssueLink({ shortId }: { shortId: string }) {
  const org = useOrg();
  return (
    <Link
      to="/o/$org/issues/$issueId"
      params={{ org: org.slug, issueId: shortId }}
      className="font-mono text-link hover:underline"
    >
      {shortId}
    </Link>
  );
}

/** What is wrong now and what it means, above everything else. */
function Notice({ check: c }: { check: UptimeCheck }) {
  const last = c.lastResult;
  if (c.paused) return null;
  if (c.maintenanceUntil) {
    return (
      <Alert variant="info">
        <WrenchIcon />
        <AlertTitle>{formatDateTime(c.maintenanceUntil)} tarihine kadar bakımda</AlertTitle>
        <AlertDescription>
          Adres denetlenmeye devam eder, ama başarısız denetimler uyarı üretmez ve erişilebilirlikten
          düşülmez.
        </AlertDescription>
      </Alert>
    );
  }
  if (c.status === UptimeStatus.DOWN) {
    return (
      <Alert variant={c.recoveringSince ? "warning" : "destructive"}>
        <TriangleAlertIcon />
        <AlertTitle>
          {c.recoveringSince ? "Adres yeniden yanıt veriyor, düzeldiği doğrulanıyor" : describeReason(last)}
        </AlertTitle>
        <AlertDescription>
          <p>
            Kesinti {formatDateTime(c.statusSince)} tarihinde başladı.
            {c.recoveringSince
              ? " Son bir saatte en az üç kesinti olduğu için beş dakika kesintisiz yanıt bekleniyor."
              : ""}
            {c.issue ? (
              <>
                {" "}
                Hata kaydı: <IssueLink shortId={c.issue.shortId} />
              </>
            ) : null}
          </p>
          {reasonHint(last) ? <p>{reasonHint(last)}</p> : null}
        </AlertDescription>
      </Alert>
    );
  }
  if (c.certificateIssue) {
    const days = daysLeft(c) ?? 0;
    return (
      <Alert variant="warning">
        <TriangleAlertIcon />
        <AlertTitle>
          {days > 0 ? `Sertifikanın bitmesine ${days} gün kaldı` : "Sertifikanın süresi bugün doluyor"}
        </AlertTitle>
        <AlertDescription>
          <p>
            Yenilenmezse tarayıcılar ve uygulamalar siteye bağlanmayı reddeder. Hata kaydı:{" "}
            <IssueLink shortId={c.certificateIssue.shortId} />
          </p>
        </AlertDescription>
      </Alert>
    );
  }
  return null;
}

function Figures({ check: c }: { check: UptimeCheck }) {
  const days = daysLeft(c);
  const last = c.lastResult;
  return (
    <StatStrip
      stats={[
        {
          label: "Erişilebilirlik",
          value: formatAvailability(c.availability),
          note: c.availability === undefined ? "Henüz ölçülmedi" : "Son 30 gün",
        },
        {
          label: "Son yanıt",
          value: last?.latency ? formatDuration(millis(last.latency)) : "—",
          note: last ? (
            <>
              <RelativeTime value={last.checkedAt} />
              {last.statusCode ? `, ${last.statusCode}` : ""}
            </>
          ) : (
            "Henüz denetlenmedi"
          ),
        },
        {
          label: c.status === UptimeStatus.DOWN ? "Kesinti süresi" : "Kesintisiz",
          value: c.paused || !c.statusSince ? "—" : <Since value={toDate(c.statusSince)} />,
          note: c.paused ? "Duraklatıldı" : c.statusSince ? shortDateTime(toDate(c.statusSince)) : undefined,
        },
        {
          label: "Sertifika",
          value: days === undefined ? "—" : days < 0 ? "Doldu" : `${days} gün`,
          note: c.certificateExpiresAt
            ? `${days !== undefined && days < 0 ? "Bitti" : "Bitiş"}: ${formatDate(c.certificateExpiresAt)}`
            : c.url.startsWith("https:")
              ? "Henüz okunmadı"
              : "Adres şifresiz (http)",
        },
      ]}
    />
  );
}

/** How long something has lasted, in its largest unit: "3 gün", "5 sa". */
function Since({ value }: { value: Date | undefined }) {
  const s = value ? Math.max(0, Date.now() - value.getTime()) / 1000 : 0;
  if (s < 3600) return `${Math.floor(s / 60)} dk`;
  if (s < 172_800) return `${Math.floor(s / 3600)} sa`;
  return `${Math.floor(s / 86_400)} gün`;
}

function shortDateTime(d: Date | undefined): string {
  return d ? `${formatShortDate(d)} ${formatTime(d)}` : "";
}

/** Availability and response times over the period in the URL. */
function History({ check: c }: { check: UptimeCheck }) {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const period = parsePeriod(search.period, "24h");
  const q = useQuery(
    UptimeService.method.getUptimeSeries,
    { id: c.id, period: period.value },
    { refetchInterval: 60_000, placeholderData: (prev) => prev },
  );
  const start = toDate(q.data?.start);
  const step = millis(q.data?.interval);
  const buckets = q.data?.buckets ?? [];
  const label = periods.find((p) => p.value === period.value)?.label ?? "";
  const down = buckets.reduce((sum, b) => sum + millis(b.down), 0);
  const latencies = buckets.map((b) => Math.round(millis(b.averageLatency)));
  const measured = buckets.some((b) => b.averageLatency);
  return (
    <Section
      title="Yanıt süresi ve kesintiler"
      description={
        q.data?.availability !== undefined
          ? `${label}: ${formatAvailability(q.data.availability)} erişilebilir, ${down > 0 ? `${formatDuration(down)} kesinti` : "kesinti yok"}`
          : label
      }
      actions={
        <PeriodSelect
          value={period.key}
          onChange={(k) => void navigate({ search: { period: k }, replace: true, resetScroll: false })}
        />
      }
    >
      {q.error ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      ) : !start ? (
        <Skeleton className="h-52 w-full" />
      ) : !measured ? (
        <EmptyState title="Bu dönemde ölçüm yok" className="py-10">
          İlk denetimlerden sonra yanıt süreleri burada görünür.
        </EmptyState>
      ) : (
        <div className="space-y-3">
          <UptimeStrip
            buckets={buckets}
            start={start}
            step={step}
            label={label}
            axis={chartAxis(Math.max(...latencies))}
          />
          {/* The chart counts events for screen readers; here it shows milliseconds. */}
          <div role="img" aria-label={`${label}: ortalama yanıt süreleri, milisaniye`}>
            <StackedBars
              height={190}
              step={step}
              layers={[
                {
                  key: "latency",
                  label: "Ortalama yanıt (ms)",
                  color: "var(--primary)",
                  points: buckets.map((_, i) => ({
                    t: new Date(start.getTime() + i * step),
                    v: latencies[i] ?? 0,
                  })),
                },
              ]}
            />
          </div>
        </div>
      )}
    </Section>
  );
}

const outageColumns: DataColumn<UptimeOutage>[] = [
  {
    id: "started",
    header: "Başladı",
    hideable: false,
    value: (o) => toDate(o.startedAt),
    cell: (o) => <span className="whitespace-nowrap">{shortDateTime(toDate(o.startedAt))}</span>,
  },
  {
    id: "duration",
    header: "Sürdü",
    hideable: false,
    mobile: "trailing",
    exportValue: (o) => (o.endedAt ? outageLength(o) : "sürüyor"),
    cell: (o) =>
      o.endedAt ? (
        <span className="whitespace-nowrap">{outageLength(o)}</span>
      ) : (
        <span className="font-medium text-status-danger-fg">Sürüyor</span>
      ),
  },
  { id: "reason", header: "Neden", hideable: false, wrap: true, value: (o) => describeReason(o) },
  {
    id: "issue",
    header: "Hata kaydı",
    hideable: false,
    value: (o) => o.issue?.shortId,
    cell: (o) => (o.issue ? <IssueLink shortId={o.issue.shortId} /> : null),
  },
];

function outageLength(o: UptimeOutage): string {
  const from = toDate(o.startedAt);
  const to = toDate(o.endedAt);
  return from && to ? formatDuration(to.getTime() - from.getTime()) : "";
}

function Outages({ check: c }: { check: UptimeCheck }) {
  const q = useInfiniteQuery(
    UptimeService.method.listUptimeOutages,
    { checkId: c.id, pageSize: 20, pageToken: "" },
    {
      pageParamKey: "pageToken",
      getNextPageParam: (last) => last.nextPageToken || undefined,
      refetchInterval: 30_000,
    },
  );
  return (
    <Section title="Kesintiler" description="En yeni kesinti en üstte. Kayıtlar 13 ay saklanır." bleed>
      <DataTable
        flush
        caption="Kesintiler"
        columns={outageColumns}
        rows={q.data?.pages.flatMap((p) => p.outages) ?? []}
        getRowId={(o) => o.id}
        itemLabel="kesinti"
        mobileSkipEmpty
        manual
        loading={q.isPending}
        error={q.error ? <ErrorState error={q.error} onRetry={() => void q.refetch()} /> : undefined}
        empty={
          <EmptyState title="Kesinti kaydı yok" className="py-10">
            Adres art arda {c.failureThreshold} kez yanıt vermezse burada bir kesinti görünür.
          </EmptyState>
        }
        onLoadMore={q.hasNextPage ? () => void q.fetchNextPage() : undefined}
        loadingMore={q.isFetchingNextPage}
      />
    </Section>
  );
}
