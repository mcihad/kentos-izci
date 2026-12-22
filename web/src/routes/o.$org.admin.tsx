import { create } from "@bufbuild/protobuf";
import { createConnectQueryKey, useInfiniteQuery, useMutation, useQuery } from "@connectrpc/connect-query";
import { ActionMenu, type MenuEntry } from "@kentos/components/common/action-menu";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { DescriptionItem, DescriptionList } from "@kentos/components/common/description-list";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { Field } from "@kentos/components/common/field";
import { StatStrip } from "@kentos/components/common/stat-strip";
import { UserAvatar } from "@kentos/components/common/user-avatar";
import { Badge } from "@kentos/components/ui/badge";
import { Button } from "@kentos/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@kentos/components/ui/dialog";
import { Input } from "@kentos/components/ui/input";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import {
  EllipsisIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  ShieldOffIcon,
  UserCheckIcon,
  UserLockIcon,
  UserXIcon,
} from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { FieldRow } from "@/components/app/field-row";
import { ListSearch } from "@/components/app/filters";
import { gutter, Page } from "@/components/app/page";
import { SettingsBody, SettingsSection, TabHeader } from "@/components/app/settings";
import { AuditEntries } from "@/components/common/audit-entries";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState, ErrorState } from "@/components/common/states";
import { TabbedCard, TabNav } from "@/components/common/tab-nav";
import { type AdminOrganization, AdminService, type AdminUser } from "@/gen/izci/api/v1/admin_pb";
import { OrganizationLimitsSchema } from "@/gen/izci/api/v1/organization_pb";
import { baseTransport } from "@/lib/api";
import { errorMessage, failWith } from "@/lib/errors";
import { formatCompact, formatDateTime, formatNumber, toDate } from "@/lib/format";
import { useSensitiveMutation } from "@/lib/reauth";
import { useSession } from "@/lib/session";

const tabs = [
  { id: "instance", label: "Sunucu" },
  { id: "organizations", label: "Organizasyonlar" },
  { id: "users", label: "Kullanıcılar" },
  { id: "audit", label: "Güvenlik kaydı" },
] as const;
type Tab = (typeof tabs)[number]["id"];

export const Route = createFileRoute("/o/$org/admin")({
  validateSearch: (s: Record<string, unknown>): { tab?: Tab } => ({
    tab: typeof s.tab === "string" && tabs.some((t) => t.id === s.tab) ? (s.tab as Tab) : undefined,
  }),
  component: AdminPage,
});

function AdminPage() {
  const tab = Route.useSearch().tab ?? "instance";
  const { org } = Route.useParams();
  const session = useSession();
  if (!session?.user?.superadmin) {
    return <EmptyState title="Bu sayfa sunucu yöneticileri içindir" className="py-24" />;
  }
  if (session.superadminNeedsTwoFactor) {
    return (
      <EmptyState
        icon={ShieldAlertIcon}
        title="Sunucu yönetimi için iki adımlı doğrulama gerekiyor"
        className="py-24"
        action={
          <Button asChild>
            <Link to="/o/$org/account" params={{ org }} search={{ tab: "two-factor" }}>
              İki adımlı doğrulamayı aç
            </Link>
          </Button>
        }
      >
        Bu sunucu, yöneticilerinden iki adımlı doğrulama istiyor. Hesabınızda açtığınızda sunucu yönetimine
        erişirsiniz.
      </EmptyState>
    );
  }
  return (
    <Page
      icon={ShieldCheckIcon}
      title="Sunucu yönetimi"
      description="Tüm organizasyonları ve kullanıcıları kapsayan ayarlar"
    >
      <div className={gutter}>
        <TabbedCard
          tabs={
            <TabNav
              tabs={tabs}
              active={tab}
              from={Route.fullPath}
              label="Yönetim bölümleri"
              className="px-2 sm:px-3"
            />
          }
        >
          {tab === "instance" ? <Instance /> : null}
          {tab === "organizations" ? <Organizations /> : null}
          {tab === "users" ? <Users /> : null}
          {tab === "audit" ? <InstanceAudit /> : null}
        </TabbedCard>
      </div>
    </Page>
  );
}

function Instance() {
  const q = useQuery(AdminService.method.getInstanceInfo, {}, { transport: baseTransport });
  const i = q.data;
  if (q.error) return <ErrorState error={q.error} onRetry={() => void q.refetch()} className="py-12" />;
  if (!i) return <Skeleton className="my-6 h-64 w-full max-w-6xl" />;
  const feature = (on: boolean) => (
    <Badge variant={on ? "success" : "secondary"}>{on ? "Açık" : "Kapalı"}</Badge>
  );
  return (
    <SettingsBody>
      <SettingsSection title="Kullanım" description="Sunucudaki bütün organizasyonların toplamı.">
        <StatStrip
          stats={[
            { label: "Organizasyon", value: formatNumber(i.organizations) },
            { label: "Kullanıcı", value: formatNumber(i.users) },
            { label: "Son 24 saatte olay", value: formatCompact(i.events24h) },
          ]}
        />
      </SettingsSection>
      <SettingsSection title="Çalışma ortamı" description="Destek isterken bu bilgileri ekleyin.">
        <DescriptionList divided>
          <DescriptionItem label="Sürüm" mono>
            {i.version} {i.commit ? `(${i.commit.slice(0, 12)})` : ""}
          </DescriptionItem>
          <DescriptionItem label="Go" mono>
            {i.goVersion}
          </DescriptionItem>
          <DescriptionItem label="PostgreSQL" mono>
            {i.postgresVersion}
          </DescriptionItem>
          <DescriptionItem label="Genel adres" mono>
            {i.publicUrl}
          </DescriptionItem>
          <DescriptionItem label="Çalışma başlangıcı">{formatDateTime(i.startedAt)}</DescriptionItem>
        </DescriptionList>
      </SettingsSection>
      <SettingsSection title="Özellikler" description="Ortam değişkenleriyle açılan bağlantılar.">
        <DescriptionList layout="inline" divided>
          <DescriptionItem label="Telegram">{feature(!!i.features?.telegram)}</DescriptionItem>
          <DescriptionItem label="Yapay zekâ">{feature(!!i.features?.ai)}</DescriptionItem>
          <DescriptionItem label="GitHub App">{feature(!!i.features?.githubApp)}</DescriptionItem>
          <DescriptionItem label="MCP">{feature(!!i.features?.mcp)}</DescriptionItem>
          <DescriptionItem label="OpenID sağlayıcıları">
            {i.features?.oidcProviders.length ? i.features.oidcProviders.join(", ") : "Yok"}
          </DescriptionItem>
        </DescriptionList>
      </SettingsSection>
    </SettingsBody>
  );
}

function organizationColumns(onPlan: (org: AdminOrganization) => void): DataColumn<AdminOrganization>[] {
  return [
    {
      id: "name",
      header: "Organizasyon",
      hideable: false,
      value: (o) => o.organization?.name,
      cell: (o) => (
        <>
          {o.organization?.name}
          <span className="block font-mono font-normal text-muted-foreground text-xs">
            {o.organization?.slug}
          </span>
        </>
      ),
    },
    { id: "plan", header: "Plan", hideable: false, value: (o) => o.organization?.plan || "—" },
    {
      id: "projects",
      header: "Proje",
      hideable: false,
      align: "end",
      value: (o) => o.organization?.projectCount ?? 0,
    },
    {
      id: "members",
      header: "Üye",
      hideable: false,
      align: "end",
      value: (o) => o.organization?.memberCount ?? 0,
    },
    {
      id: "events",
      header: "Bu ay olay",
      hideable: false,
      align: "end",
      value: (o) => o.monthEvents,
      cell: (o) => formatCompact(o.monthEvents),
    },
    {
      id: "last",
      header: "Son olay",
      hideable: false,
      align: "end",
      value: (o) => toDate(o.lastEventAt),
      cell: (o) => <RelativeTime value={o.lastEventAt} className="text-muted-foreground" />,
    },
    {
      id: "actions",
      header: "İşlemler",
      hideable: false,
      align: "end",
      mobile: "trailing",
      cell: (o) => (
        <Button variant="outline" size="sm" onClick={() => onPlan(o)}>
          Planı düzenle
        </Button>
      ),
    },
  ];
}

function Organizations() {
  const [query, setQuery] = useState("");
  const q = useQuery(
    AdminService.method.listOrganizations,
    { query, pageSize: 100 },
    { transport: baseTransport, placeholderData: (p) => p },
  );
  const [editing, setEditing] = useState<AdminOrganization>();
  return (
    <div className="grid grid-cols-1 gap-5 py-6 *:min-w-0 md:py-8">
      <TabHeader title="Organizasyonlar" description="Planları ve sınırları buradan değiştirirsiniz." />
      <DataTable
        caption="Organizasyonlar"
        columns={organizationColumns(setEditing)}
        rows={q.data?.organizations ?? []}
        getRowId={(o) => o.organization?.id ?? ""}
        itemLabel="organizasyon"
        manual
        loading={q.isPending}
        refreshing={q.isFetching && !q.isPending}
        error={q.error ? <ErrorState error={q.error} onRetry={() => void q.refetch()} /> : undefined}
        empty={<EmptyState title="Organizasyon bulunamadı">Aramayı değiştirin.</EmptyState>}
        toolbar={
          <ListSearch
            value={query}
            onChange={setQuery}
            placeholder="Ad ya da kısa ad"
            label="Organizasyon ara"
          />
        }
      />
      {editing ? <PlanDialog org={editing} onClose={() => setEditing(undefined)} /> : null}
    </div>
  );
}

function PlanDialog({ org, onClose }: { org: AdminOrganization; onClose: () => void }) {
  const qc = useQueryClient();
  const o = org.organization;
  const l = o?.limits;
  const [plan, setPlan] = useState(o?.plan || "default");
  const [monthly, setMonthly] = useState(l?.monthlyEvents ? String(l.monthlyEvents) : "");
  const [retention, setRetention] = useState(l?.retentionDays ? String(l.retentionDays) : "");
  const [projects, setProjects] = useState(l?.maxProjects ? String(l.maxProjects) : "");
  const [members, setMembers] = useState(l?.maxMembers ? String(l.maxMembers) : "");
  const [aiRuns, setAiRuns] = useState(l?.monthlyAiRuns ? String(l.monthlyAiRuns) : "");
  const [spans, setSpans] = useState(l?.monthlySpans ? String(l.monthlySpans) : "");
  const [logs, setLogs] = useState(l?.monthlyLogs ? String(l.monthlyLogs) : "");
  const update = useMutation(AdminService.method.updateOrganizationPlan, {
    transport: baseTransport,
    onSuccess: () => {
      toast.success("Plan güncellendi");
      void qc.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: AdminService,
          transport: baseTransport,
          cardinality: undefined,
        }),
      });
      onClose();
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const num = (v: string) => Math.max(0, Math.floor(Number(v) || 0));
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{o?.name} planı</DialogTitle>
          <DialogDescription>Boş ya da 0 bırakılan sınırlar uygulanmaz.</DialogDescription>
        </DialogHeader>
        <form
          className="grid gap-(--form-gap)"
          onSubmit={(e) => {
            e.preventDefault();
            update.mutate({
              organizationId: o?.id ?? "",
              plan,
              limits: create(OrganizationLimitsSchema, {
                monthlyEvents: BigInt(num(monthly)),
                retentionDays: num(retention),
                maxProjects: num(projects),
                maxMembers: num(members),
                monthlyAiRuns: num(aiRuns),
                monthlySpans: BigInt(num(spans)),
                monthlyLogs: BigInt(num(logs)),
              }),
            });
          }}
        >
          <FieldRow>
            <Field label="Plan adı" htmlFor="plan-name" short>
              <Input id="plan-name" required value={plan} onChange={(e) => setPlan(e.target.value)} />
            </Field>
            <Field label="Aylık olay" htmlFor="plan-events" short>
              <Input
                id="plan-events"
                type="number"
                min={0}
                value={monthly}
                onChange={(e) => setMonthly(e.target.value)}
              />
            </Field>
            <Field label="Saklama (gün)" htmlFor="plan-retention" short>
              <Input
                id="plan-retention"
                type="number"
                min={0}
                value={retention}
                onChange={(e) => setRetention(e.target.value)}
              />
            </Field>
            <Field label="Proje" htmlFor="plan-projects" short>
              <Input
                id="plan-projects"
                type="number"
                min={0}
                value={projects}
                onChange={(e) => setProjects(e.target.value)}
              />
            </Field>
            <Field label="Üye" htmlFor="plan-members" short>
              <Input
                id="plan-members"
                type="number"
                min={0}
                value={members}
                onChange={(e) => setMembers(e.target.value)}
              />
            </Field>
            <Field label="Aylık analiz" htmlFor="plan-ai" short>
              <Input
                id="plan-ai"
                type="number"
                min={0}
                value={aiRuns}
                onChange={(e) => setAiRuns(e.target.value)}
              />
            </Field>
            <Field label="Aylık adım" htmlFor="plan-spans" short>
              <Input
                id="plan-spans"
                type="number"
                min={0}
                value={spans}
                onChange={(e) => setSpans(e.target.value)}
              />
            </Field>
            <Field label="Aylık log" htmlFor="plan-logs" short>
              <Input
                id="plan-logs"
                type="number"
                min={0}
                value={logs}
                onChange={(e) => setLogs(e.target.value)}
              />
            </Field>
          </FieldRow>
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={onClose}>
              Vazgeç
            </Button>
            <Button type="submit" loading={update.isPending} loadingText="Kaydediliyor…">
              Kaydet
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function Users() {
  const qc = useQueryClient();
  const me = useSession()?.user?.id;
  const [query, setQuery] = useState("");
  const [resetting, setResetting] = useState<AdminUser>();
  const [removing, setRemoving] = useState<AdminUser>();
  const q = useQuery(
    AdminService.method.listUsers,
    { query, pageSize: 100 },
    { transport: baseTransport, placeholderData: (p) => p },
  );
  const update = useMutation(AdminService.method.updateUser, {
    transport: baseTransport,
    onSuccess: () => {
      toast.success("Kullanıcı güncellendi");
      void qc.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: AdminService,
          transport: baseTransport,
          cardinality: undefined,
        }),
      });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  // Its own mutation so a failure shows only in the confirmation dialog.
  const reset = useMutation(AdminService.method.updateUser, {
    transport: baseTransport,
    onSuccess: () => {
      toast.success("İki adımlı doğrulama sıfırlandı");
      void qc.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: AdminService,
          transport: baseTransport,
          cardinality: undefined,
        }),
      });
    },
  });
  const remove = useSensitiveMutation(AdminService.method.deleteUser, {
    transport: baseTransport,
    onSuccess: () => {
      toast.success(`${removing?.user?.email} silindi`);
      setRemoving(undefined);
      void qc.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: AdminService,
          transport: baseTransport,
          cardinality: undefined,
        }),
      });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const columns: DataColumn<AdminUser>[] = [
    {
      id: "user",
      header: "Kullanıcı",
      hideable: false,
      value: (u) => u.user?.email,
      cell: (u) => (
        <span className="flex min-w-0 items-center gap-2.5">
          <UserAvatar name={u.user?.name || u.user?.email || ""} src={u.user?.avatarUrl} />
          <span className="min-w-0">
            <span className="block truncate">{u.user?.name || u.user?.email}</span>
            <span className="block truncate font-normal text-muted-foreground text-xs">{u.user?.email}</span>
          </span>
        </span>
      ),
    },
    {
      id: "state",
      header: "Durum",
      hideable: false,
      exportValue: (u) =>
        [
          u.disabled ? "Devre dışı" : "Etkin",
          u.user?.superadmin && "Sunucu yöneticisi",
          u.user?.twoFactorEnabled && "İki adımlı doğrulama",
        ]
          .filter(Boolean)
          .join(", "),
      cell: (u) => (
        <span className="flex flex-wrap gap-1.5">
          {u.disabled ? <Badge variant="danger">Devre dışı</Badge> : null}
          {u.user?.superadmin ? <Badge variant="info">Sunucu yöneticisi</Badge> : null}
          {u.user?.twoFactorEnabled ? <Badge variant="success">İki adımlı doğrulama</Badge> : null}
          {!u.disabled && !u.user?.superadmin && !u.user?.twoFactorEnabled ? (
            <span className="text-muted-foreground">Etkin</span>
          ) : null}
        </span>
      ),
    },
    {
      id: "organizations",
      header: "Organizasyon",
      hideable: false,
      align: "end",
      value: (u) => u.organizationCount,
    },
    {
      id: "login",
      header: "Son giriş",
      hideable: false,
      align: "end",
      value: (u) => toDate(u.lastLoginAt),
      cell: (u) => (
        <span className="text-muted-foreground">
          {u.lastLoginAt ? <RelativeTime value={u.lastLoginAt} /> : "hiç"}
        </span>
      ),
    },
    {
      id: "actions",
      header: "İşlemler",
      hideable: false,
      align: "end",
      width: "3.5rem",
      mobile: "trailing",
      cell: (u) => {
        const id = u.user?.id ?? "";
        const name = u.user?.name || u.user?.email || "Kullanıcı";
        const entries: MenuEntry[] = [
          {
            label: u.user?.superadmin ? "Sunucu yöneticiliğini kaldır" : "Sunucu yöneticisi yap",
            icon: ShieldCheckIcon,
            onSelect: () => update.mutate({ userId: id, superadmin: !u.user?.superadmin }),
          },
          {
            label: u.disabled ? "Etkinleştir" : "Devre dışı bırak",
            icon: u.disabled ? UserCheckIcon : UserLockIcon,
            onSelect: () => update.mutate({ userId: id, disabled: !u.disabled }),
          },
        ];
        if (u.user?.twoFactorEnabled) {
          entries.push({
            label: "İki adımlı doğrulamayı sıfırla",
            icon: ShieldOffIcon,
            onSelect: () => setResetting(u),
          });
        }
        entries.push(
          { type: "separator" },
          { label: "Hesabı sil", icon: UserXIcon, variant: "destructive", onSelect: () => setRemoving(u) },
        );
        // Your own account is managed on the account page.
        if (id === me) return <span className="text-muted-foreground text-sm">siz</span>;
        return (
          <ActionMenu title={name} entries={entries} align="end">
            <Button
              variant="ghost"
              size="icon-sm"
              aria-label={`${name} için işlemler`}
              disabled={update.isPending}
            >
              <EllipsisIcon />
            </Button>
          </ActionMenu>
        );
      },
    },
  ];
  return (
    <div className="grid grid-cols-1 gap-5 py-6 *:min-w-0 md:py-8">
      <TabHeader
        title="Kullanıcılar"
        description="Sunucudaki bütün hesaplar. Erişimi kesmek için silmek yerine devre dışı bırakın."
      />
      <DataTable
        caption="Kullanıcılar"
        columns={columns}
        rows={q.data?.users ?? []}
        getRowId={(u) => u.user?.id ?? ""}
        itemLabel="kullanıcı"
        manual
        loading={q.isPending}
        refreshing={q.isFetching && !q.isPending}
        error={q.error ? <ErrorState error={q.error} onRetry={() => void q.refetch()} /> : undefined}
        empty={<EmptyState title="Kullanıcı bulunamadı">Aramayı değiştirin.</EmptyState>}
        toolbar={
          <ListSearch
            value={query}
            onChange={setQuery}
            placeholder="E-posta ya da ad"
            label="Kullanıcı ara"
          />
        }
      />
      <ConfirmDialog
        open={resetting !== undefined}
        onOpenChange={(v) => (v ? undefined : setResetting(undefined))}
        tone="warning"
        icon={ShieldOffIcon}
        title="İki adımlı doğrulama sıfırlansın mı?"
        description={`${resetting?.user?.email ?? "Kullanıcı"} artık yalnız parolasıyla giriş yapar ve kurtarma kodları silinir. Bunu yalnız telefonunu ve kurtarma kodlarını kaybeden, kimliğini başka yoldan doğruladığınız kullanıcılar için yapın.`}
        confirmLabel="Sıfırla"
        pendingLabel="Sıfırlanıyor…"
        onConfirm={() =>
          reset.mutateAsync({ userId: resetting?.user?.id ?? "", resetTwoFactor: true }).catch(failWith)
        }
      />
      <ConfirmDialog
        open={removing !== undefined}
        onOpenChange={(v) => (v ? undefined : setRemoving(undefined))}
        tone="danger"
        icon={UserXIcon}
        title={`${removing?.user?.email ?? "Kullanıcı"} silinsin mi?`}
        description="Hesabın üyelikleri, oturumları ve erişim anahtarları silinir; yorumları ve denetim kayıtları yazarsız kalır. Kişiye e-postayla haber verilir. Tek sahibi olduğu organizasyonlar varsa önce sahipliği devredin. Bu işlem geri alınamaz; yalnız erişimi kesmek için devre dışı bırakın."
        confirmLabel="Kalıcı olarak sil"
        pendingLabel="Siliniyor…"
        onConfirm={() => remove.mutateAsync({ userId: removing?.user?.id ?? "" }).catch(failWith)}
      />
    </div>
  );
}

/** The instance-level audit log: sign-ins, account security, administration, CLI. */
function InstanceAudit() {
  const q = useInfiniteQuery(
    AdminService.method.listInstanceAuditLog,
    { pageSize: 50, pageToken: "" },
    {
      transport: baseTransport,
      pageParamKey: "pageToken",
      getNextPageParam: (last) => last.nextPageToken || undefined,
    },
  );
  return (
    <AuditEntries
      title="Güvenlik kaydı"
      description="Girişler, hesap güvenliği, sunucu yönetimi ve komut satırı işlemleri."
      rows={q.data?.pages.flatMap((p) => p.entries) ?? []}
      loading={q.isPending}
      error={q.error}
      onRetry={() => void q.refetch()}
      onMore={q.hasNextPage ? () => void q.fetchNextPage() : undefined}
      loadingMore={q.isFetchingNextPage}
      loadPage={async (pageToken, signal) =>
        (
          await baseTransport.unary(AdminService.method.listInstanceAuditLog, signal, undefined, undefined, {
            pageSize: 100,
            pageToken,
          })
        ).message
      }
      empty="Girişler, başarısız giriş denemeleri, hesap güvenliği değişiklikleri, sunucu yönetimi ve komut satırı işlemleri burada görünür."
    />
  );
}
