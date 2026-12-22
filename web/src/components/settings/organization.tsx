import { clone, create } from "@bufbuild/protobuf";
import { createConnectQueryKey, useInfiniteQuery, useQuery } from "@connectrpc/connect-query";
import { StackedBars } from "@kentos/components/charts/stacked-bars";
import { SwitchCard } from "@kentos/components/common/choice-card";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { DescriptionItem, DescriptionList } from "@kentos/components/common/description-list";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { Field } from "@kentos/components/common/field";
import { FormGroup } from "@kentos/components/common/form-layout";
import { StatStrip } from "@kentos/components/common/stat-strip";
import { Button } from "@kentos/components/ui/button";
import { Input } from "@kentos/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Trash2Icon } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import {
  DangerSection,
  SettingsBody,
  SettingsForm,
  SettingsSave,
  SettingsSection,
  TabHeader,
} from "@/components/app/settings";
import { AuditEntries } from "@/components/common/audit-entries";
import { RelativeTime } from "@/components/common/relative-time";
import { AiService } from "@/gen/izci/api/v1/ai_pb";
import { Role } from "@/gen/izci/api/v1/common_pb";
import {
  type DailyUsage,
  OrganizationService,
  type OrganizationSettings,
  OrganizationSettingsSchema,
  type ProjectRejections,
  RejectionReason,
} from "@/gen/izci/api/v1/organization_pb";
import { errorMessage, failWith } from "@/lib/errors";
import { formatCompact, formatNumber } from "@/lib/format";
import { roleLabels } from "@/lib/labels";
import { useOrg } from "@/lib/org";
import { useSensitiveMutation } from "@/lib/reauth";
import { sessionQuery, useSession } from "@/lib/session";

const timezones = (() => {
  try {
    return Intl.supportedValuesOf("timeZone");
  } catch {
    return ["Europe/Istanbul", "UTC"];
  }
})();

export function OrganizationGeneral() {
  const org = useOrg();
  const qc = useQueryClient();
  const q = useQuery(OrganizationService.method.getOrganization, {});
  const o = q.data?.organization;
  if (!o) return <Skeleton className="my-6 h-56 w-full max-w-6xl" />;
  const onSaved = () => {
    void qc.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: OrganizationService,
        transport: org.transport,
        cardinality: undefined,
      }),
    });
    void qc.invalidateQueries({ queryKey: sessionQuery.queryKey });
  };
  return (
    <GeneralForm
      key={o.id}
      initial={{
        name: o.name,
        tz: o.settings?.timezone || "Europe/Istanbul",
        domains: o.settings?.autoJoinDomains.join(", ") ?? "",
        role: o.settings?.autoJoinRole || Role.MEMBER,
        requireTwoFactor: o.settings?.requireTwoFactor ?? false,
        aiEnabled: o.settings?.aiEnabled ?? false,
        tokenMaxDays: o.settings?.tokenMaxDays ?? 0,
        tokenIdleDays: o.settings?.tokenIdleDays ?? 0,
        retentionDays: o.settings?.retentionDays ?? 0,
        settings: o.settings,
      }}
      plan={o.plan}
      maxRetentionDays={o.maxRetentionDays}
      onSaved={onSaved}
    />
  );
}

function GeneralForm({
  initial,
  plan,
  maxRetentionDays,
  onSaved,
}: {
  initial: {
    name: string;
    tz: string;
    domains: string;
    role: Role;
    requireTwoFactor: boolean;
    aiEnabled: boolean;
    tokenMaxDays: number;
    tokenIdleDays: number;
    retentionDays: number;
    // Settings this form does not show are kept as they are.
    settings?: OrganizationSettings;
  };
  plan: string;
  maxRetentionDays: number;
  onSaved: () => void;
}) {
  const org = useOrg();
  const myTwoFactor = useSession()?.user?.twoFactorEnabled ?? false;
  const [name, setName] = useState(initial.name);
  const [tz, setTz] = useState(initial.tz);
  const [domains, setDomains] = useState(initial.domains);
  const [role, setRole] = useState(initial.role);
  const [requireTwoFactor, setRequireTwoFactor] = useState(initial.requireTwoFactor);
  const [aiEnabled, setAiEnabled] = useState(initial.aiEnabled);
  const [tokenMaxDays, setTokenMaxDays] = useState(String(initial.tokenMaxDays));
  const [tokenIdleDays, setTokenIdleDays] = useState(String(initial.tokenIdleDays));
  const [retentionDays, setRetentionDays] = useState(String(initial.retentionDays));
  const [deleting, setDeleting] = useState(false);
  // The choice matters only where the server runs AI analyses.
  const ai = useQuery(AiService.method.getAiStatus, {}, { staleTime: 60_000 }).data;
  const update = useSensitiveMutation(OrganizationService.method.updateOrganization, {
    onSuccess: () => {
      toast.success("Organizasyon ayarları kaydedildi");
      onSaved();
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingsBody>
      <SettingsForm
        onSubmit={(e) => {
          e.preventDefault();
          const settings = clone(
            OrganizationSettingsSchema,
            initial.settings ?? create(OrganizationSettingsSchema),
          );
          settings.timezone = tz;
          settings.autoJoinDomains = domains
            .split(",")
            .map((d) => d.trim().toLowerCase())
            .filter(Boolean);
          settings.autoJoinRole = role;
          settings.requireTwoFactor = requireTwoFactor;
          settings.aiEnabled = aiEnabled;
          settings.tokenMaxDays = Math.max(0, Math.trunc(Number(tokenMaxDays) || 0));
          settings.tokenIdleDays = Math.max(0, Math.trunc(Number(tokenIdleDays) || 0));
          settings.retentionDays = Math.max(0, Math.trunc(Number(retentionDays) || 0));
          update.mutate({ name, settings });
        }}
      >
        <SettingsSection
          title="Organizasyon"
          description={
            <>
              Plan: <span className="text-foreground">{plan || "varsayılan"}</span>
            </>
          }
          columns={2}
        >
          <Field label="Organizasyon adı" htmlFor="org-name" hint="Menüde ve bildirimlerde görünür.">
            <Input id="org-name" required value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="Kısa ad" hint="Adreslerde görünür; değiştirilemez.">
            <Input value={org.slug} disabled className="font-mono text-sm" />
          </Field>
          <Field
            label="Saat dilimi"
            span="full"
            htmlFor="org-tz"
            hint="Günlük grafikler ve bildirimler bu saate göre hesaplanır."
          >
            <Select value={tz} onValueChange={setTz}>
              <SelectTrigger id="org-tz" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent className="max-h-72">
                {timezones.map((z) => (
                  <SelectItem key={z} value={z}>
                    {z}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </SettingsSection>

        <SettingsSection
          title="Otomatik katılım"
          description="Kurumunuzun kimlik sağlayıcısıyla giriş yapanlar davet beklemeden katılır."
          columns={2}
        >
          <Field
            label="E-posta alan adları"
            htmlFor="org-domains"
            hint="Virgülle ayırın. Boşsa herkes davetle katılır."
          >
            <Input
              id="org-domains"
              value={domains}
              onChange={(e) => setDomains(e.target.value)}
              placeholder="kentos.com.tr"
            />
          </Field>
          <Field label="Katılanların rolü" htmlFor="org-role" hint="Sonradan Üyeler sekmesinden değişir.">
            <Select value={String(role)} onValueChange={(v) => setRole(Number(v) as Role)}>
              <SelectTrigger id="org-role" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {[Role.VIEWER, Role.MEMBER, Role.ADMIN].map((r) => (
                  <SelectItem key={r} value={String(r)}>
                    {roleLabels[r]}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </SettingsSection>

        <SettingsSection title="Güvenlik" description="Üyelerin girişi ve kişisel erişim anahtarları.">
          <SwitchCard
            title="İki adımlı doğrulama zorunlu"
            description={
              <>
                Açmamış üyeler, açana kadar organizasyona erişemez; girişte kurulum ekranını görür. Erişim
                anahtarları da sahibinin iki adımlı doğrulamasına bağlıdır.
                {!requireTwoFactor && !myTwoFactor ? (
                  <>
                    {" "}
                    Zorunlu tutmak için önce{" "}
                    <Link
                      to="/o/$org/account"
                      params={{ org: org.slug }}
                      search={{ tab: "two-factor" }}
                      className="font-medium text-foreground underline-offset-4 hover:underline"
                    >
                      kendi hesabınızda açın
                    </Link>
                    .
                  </>
                ) : null}
              </>
            }
            checked={requireTwoFactor}
            disabled={!requireTwoFactor && !myTwoFactor}
            onCheckedChange={setRequireTwoFactor}
          />
          <FormGroup columns={2}>
            <Field
              label="Anahtarların en uzun ömrü (gün)"
              htmlFor="org-token-max"
              hint="Anahtarlar oluşturulduktan bu kadar gün sonra bu organizasyonda çalışmaz; buraya bağlı anahtarlar daha uzun süreli oluşturulamaz. 0: sınır yok."
            >
              <Input
                id="org-token-max"
                type="number"
                min={0}
                max={3650}
                value={tokenMaxDays}
                onChange={(e) => setTokenMaxDays(e.target.value)}
              />
            </Field>
            <Field
              label="Kullanılmayan anahtarların iptali (gün)"
              htmlFor="org-token-idle"
              hint="Bu kadar gün kullanılmayan bir anahtar, organizasyona eriştiği ilk istekte iptal edilir. 0: hiçbir zaman."
            >
              <Input
                id="org-token-idle"
                type="number"
                min={0}
                max={3650}
                value={tokenIdleDays}
                onChange={(e) => setTokenIdleDays(e.target.value)}
              />
            </Field>
          </FormGroup>
        </SettingsSection>

        {ai?.enabled || initial.aiEnabled ? (
          <SettingsSection
            title="Yapay zekâ"
            description={
              ai?.defaultModel ? (
                <>
                  Sunucunun varsayılan modeli: <code className="font-mono text-xs">{ai.defaultModel}</code>
                </>
              ) : (
                "Hataların kök nedenini araştırır ve düzeltme önerir."
              )
            }
          >
            <SwitchCard
              title="Yapay zekâ ile analize izin ver"
              description="Açıkken üyeler hataları sunucunun kullandığı yapay zekâ sağlayıcısına analiz ettirebilir; projeler yeni hatalar için otomatik analiz de açabilir. Sağlayıcıya hata kaydı gider (kullanıcının e-posta ve IP adresi, çerezler ve yetki başlıkları çıkarılır), bağlı depo varsa kod da gider. Sağlayıcı yurt dışında olabilir; KVKK açısından değerlendirip açın. Kapalıyken analiz başlatılamaz."
              checked={aiEnabled}
              onCheckedChange={setAiEnabled}
            />
          </SettingsSection>
        ) : null}

        <SettingsSection
          title="Saklama süresi"
          description="Olaylar, ekleri, geri bildirimler ve sayaçlar bu kadar gün saklanır. Projeler daha kısa bir süre seçebilir."
          columns={2}
        >
          <Field
            label="Saklama süresi (gün)"
            span="full"
            htmlFor="org-retention"
            hint={`En çok ${maxRetentionDays} gün (sunucu ya da plan sınırı). 0: ${maxRetentionDays} gün. Kısaltırsanız eski veriler birkaç saat içinde silinir ve kimliğinizi yeniden doğrulamanız istenir.`}
          >
            <Input
              id="org-retention"
              type="number"
              min={0}
              max={maxRetentionDays}
              value={retentionDays}
              onChange={(e) => setRetentionDays(e.target.value)}
            />
          </Field>
        </SettingsSection>
        <SettingsSave mutation={update} />
      </SettingsForm>
      {org.role === Role.OWNER ? (
        <DangerSection
          title="Organizasyonu sil"
          action={
            <Button variant="destructive" size="sm" onClick={() => setDeleting(true)}>
              Organizasyonu sil
            </Button>
          }
        >
          Bütün projeler, hatalar, olaylar, anahtarlar, kanallar ve denetim kaydı kalıcı olarak silinir;
          üyeler organizasyona erişemez. Organizasyon hemen kaybolur, verileri arka planda temizlenir.
        </DangerSection>
      ) : null}
      <DeleteOrganizationDialog name={initial.name} open={deleting} onOpenChange={setDeleting} />
    </SettingsBody>
  );
}

function DeleteOrganizationDialog({
  name,
  open,
  onOpenChange,
}: {
  name: string;
  open: boolean;
  onOpenChange: (v: boolean) => void;
}) {
  const org = useOrg();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const del = useSensitiveMutation(OrganizationService.method.deleteOrganization, {
    onSuccess: async () => {
      toast.success(`${name} silindi`);
      await qc.invalidateQueries({ queryKey: sessionQuery.queryKey });
      void navigate({ to: "/", ignoreBlocker: true });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      tone="danger"
      icon={Trash2Icon}
      title={`${name} silinsin mi?`}
      description="Organizasyonun bütün projeleri, olayları, hataları, üyelikleri ve ayarları kalıcı olarak silinir. Bu işlem geri alınamaz."
      confirmText={org.slug}
      confirmLabel="Kalıcı olarak sil"
      pendingLabel="Siliniyor…"
      onConfirm={() => del.mutateAsync({ confirmSlug: org.slug }).catch(failWith)}
    />
  );
}

const rejectionReasons: Record<RejectionReason, string> = {
  [RejectionReason.UNSPECIFIED]: "Bilinmiyor",
  [RejectionReason.RATE_LIMIT]: "Dakikalık sınır aşıldı",
  [RejectionReason.QUOTA]: "Aylık kota doldu",
};

const rejectionColumns: DataColumn<ProjectRejections>[] = [
  {
    id: "project",
    header: "Proje",
    hideable: false,
    cell: (r) => <ProjectSettingsLink rejection={r} />,
  },
  { id: "reason", header: "Neden", hideable: false, value: (r) => rejectionReasons[r.reason] },
  {
    id: "count",
    header: "Kaybolan olay",
    hideable: false,
    align: "end",
    mobile: "trailing",
    value: (r) => r.count,
    cell: (r) => formatNumber(r.count),
  },
  {
    id: "last",
    header: "Son kayıp",
    hideable: false,
    align: "end",
    cell: (r) => <RelativeTime value={r.lastAt} className="text-muted-foreground" />,
  },
];

function ProjectSettingsLink({ rejection: r }: { rejection: ProjectRejections }) {
  const org = useOrg();
  return (
    <Link
      to="/o/$org/projects/$slug"
      params={{ org: org.slug, slug: r.project?.slug ?? "" }}
      className="font-medium text-link hover:underline"
    >
      {r.project?.name}
    </Link>
  );
}

export function Usage() {
  const q = useQuery(OrganizationService.method.getUsage, {});
  const u = q.data;
  if (!u) return <Skeleton className="my-6 h-72 w-full" />;
  const limit = u.limits?.monthlyEvents ?? 0n;
  const used = limit > 0n ? Number(u.eventsAccepted) / Number(limit) : 0;
  // Every day of the month up to today, including days without events.
  const [year, month] = u.month.split("-").map(Number);
  const byDate = new Map(u.days.map((d) => [d.date, d]));
  const today = new Date();
  const lastDay =
    year === today.getFullYear() && month === today.getMonth() + 1
      ? today.getDate()
      : new Date(year ?? 0, month ?? 0, 0).getDate();
  const dates = Array.from({ length: lastDay }, (_, i) => `${u.month}-${String(i + 1).padStart(2, "0")}`);
  const points = (pick: (d: DailyUsage) => bigint) =>
    dates.map((date) => {
      const d = byDate.get(date);
      return { t: new Date(`${date}T00:00:00`), v: d ? Number(pick(d)) : 0 };
    });
  const monthName = new Intl.DateTimeFormat("tr-TR", { month: "long", year: "numeric" }).format(
    new Date(year ?? 2000, (month ?? 1) - 1, 1),
  );
  return (
    <div className="grid grid-cols-1 gap-8 py-6 *:min-w-0 md:py-8">
      <TabHeader
        title="Kullanım"
        description={`${monthName} ayında alınan olaylar ve planınızın sınırları.`}
      />
      <StatStrip
        stats={[
          {
            label: "Kabul edilen olay",
            value: formatCompact(u.eventsAccepted),
            note: limit > 0n ? `kotanın %${Math.round(used * 100)} kadarı` : "kota sınırı yok",
          },
          {
            label: "Sınıra takılan",
            value: formatCompact(u.eventsRateLimited),
            note: "hız sınırı ya da kota",
          },
          { label: "Filtrelenen", value: formatCompact(u.eventsFiltered), note: "filtre ya da ortam" },
          {
            label: "Yapay zekâ analizi",
            value: formatNumber(u.aiRuns),
            note: u.limits?.monthlyAiRuns ? `sınır ${formatNumber(u.limits.monthlyAiRuns)}` : "sınır yok",
          },
        ]}
      />
      <section>
        <h2 className="mb-3 font-semibold text-md text-strong">Günlük dağılım</h2>
        <StackedBars
          height={180}
          step={86_400_000}
          layers={[
            {
              key: "accepted",
              label: "Kabul edilen",
              color: "var(--primary)",
              points: points((d) => d.accepted),
            },
            {
              key: "limited",
              label: "Reddedilen",
              color: "var(--level-warning)",
              points: points((d) => d.rateLimited),
            },
            {
              key: "filtered",
              label: "Filtrelenen",
              color: "var(--level-debug)",
              points: points((d) => d.filtered),
            },
          ]}
        />
      </section>
      {u.rejections.length > 0 ? (
        <section>
          <h2 className="font-semibold text-md text-strong">Kaybolan olaylar</h2>
          <p className="mt-0.5 mb-3 max-w-prose text-muted-foreground text-sm">
            Bu ay sınıra takıldığı için kaydedilmeyen olaylar. SDK'lar bir ret aldıktan sonra bir süre sustuğu
            için gerçek kayıp daha büyüktür.
          </p>
          <DataTable
            caption="Kaybolan olaylar"
            columns={rejectionColumns}
            rows={u.rejections}
            getRowId={(r) => `${r.project?.id}-${r.reason}`}
            itemLabel="kayıt"
            exportable={false}
          />
        </section>
      ) : null}
      {u.spans + u.spansDropped + u.logs + u.logsDropped > 0n ? (
        <section>
          <h2 className="font-semibold text-md text-strong">Performans izleri ve loglar</h2>
          <p className="mt-0.5 mb-3 max-w-prose text-muted-foreground text-sm">
            İsteklerin adımları ve log satırları olay kotasından düşülmez; sınırları ayrıdır.
          </p>
          <DescriptionList layout="grid" columns={2}>
            <DescriptionItem label="Saklanan adım">{formatNumber(u.spans)}</DescriptionItem>
            <DescriptionItem label="Sınıra takılan adım">{formatNumber(u.spansDropped)}</DescriptionItem>
            <DescriptionItem label="Saklanan log satırı">{formatNumber(u.logs)}</DescriptionItem>
            <DescriptionItem label="Sınıra takılan log satırı">{formatNumber(u.logsDropped)}</DescriptionItem>
          </DescriptionList>
        </section>
      ) : null}
      {u.limits ? (
        <section>
          <h2 className="mb-3 font-semibold text-md text-strong">Plan sınırları</h2>
          <DescriptionList layout="grid" columns={3}>
            <DescriptionItem label="Aylık olay">
              {u.limits.monthlyEvents ? formatNumber(u.limits.monthlyEvents) : "Sınırsız"}
            </DescriptionItem>
            <DescriptionItem label="Aylık yapay zekâ analizi">
              {u.limits.monthlyAiRuns ? formatNumber(u.limits.monthlyAiRuns) : "Sınırsız"}
            </DescriptionItem>
            <DescriptionItem label="Saklama süresi">
              {u.limits.retentionDays ? `${u.limits.retentionDays} gün` : "Sunucu varsayılanı"}
            </DescriptionItem>
            <DescriptionItem label="Proje">{u.limits.maxProjects || "Sınırsız"}</DescriptionItem>
            <DescriptionItem label="Üye">{u.limits.maxMembers || "Sınırsız"}</DescriptionItem>
            <DescriptionItem label="Aylık performans adımı">
              {u.limits.monthlySpans ? formatNumber(u.limits.monthlySpans) : "Sınırsız"}
            </DescriptionItem>
            <DescriptionItem label="Aylık log satırı">
              {u.limits.monthlyLogs ? formatNumber(u.limits.monthlyLogs) : "Sınırsız"}
            </DescriptionItem>
          </DescriptionList>
        </section>
      ) : null}
    </div>
  );
}

export function AuditLog() {
  const { transport } = useOrg();
  const q = useInfiniteQuery(
    OrganizationService.method.listAuditLog,
    { pageSize: 50, pageToken: "" },
    { pageParamKey: "pageToken", getNextPageParam: (last) => last.nextPageToken || undefined },
  );
  return (
    <AuditEntries
      title="Denetim kaydı"
      description="Üyelerin, projelerin, anahtarların ve ayarların kim tarafından ne zaman değiştirildiği."
      rows={q.data?.pages.flatMap((p) => p.entries) ?? []}
      loading={q.isPending}
      error={q.error}
      onRetry={() => void q.refetch()}
      onMore={q.hasNextPage ? () => void q.fetchNextPage() : undefined}
      loadingMore={q.isFetchingNextPage}
      loadPage={async (pageToken, signal) =>
        (
          await transport.unary(OrganizationService.method.listAuditLog, signal, undefined, undefined, {
            pageSize: 100,
            pageToken,
          })
        ).message
      }
      empty="Üyeler, projeler ve anahtarlar değiştikçe kimin neyi ne zaman yaptığı burada görünür."
    />
  );
}
