import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import type { ReactNode } from "react";
import { TabHeader } from "@/components/app/settings";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState, ErrorState } from "@/components/common/states";
import type { AuditLogEntry } from "@/gen/izci/api/v1/organization_pb";
import { loadEveryPage, maxExportRows } from "@/lib/export";
import { toDate } from "@/lib/format";

const actionLabels: Record<string, string> = {
  "alert_rule.create": "Uyarı kuralı oluşturdu",
  "alert_rule.delete": "Uyarı kuralını sildi",
  "alert_rule.update": "Uyarı kuralını değiştirdi",
  "api_key.create": "API anahtarı oluşturdu",
  "api_key.revoke": "API anahtarını iptal etti",
  "api_key.update": "API anahtarını değiştirdi",
  "auth.login": "Giriş yaptı",
  "auth.login_failed": "Giriş denemesi başarısız",
  "auth.logout": "Çıkış yaptı",
  "auth.password_reset_request": "Parola sıfırlama bağlantısı istendi",
  "channel.create": "Bildirim kanalı ekledi",
  "channel.delete": "Bildirim kanalını kaldırdı",
  "channel.update": "Bildirim kanalını değiştirdi",
  "customer.update": "Müşteri bilgilerini değiştirdi",
  "event.delete": "Olayı sildi",
  "instance.setup": "İzci kurulumunu tamamladı",
  "integration.connect": "GitHub hesabı bağladı",
  "integration.delete": "GitHub bağlantısını kaldırdı",
  "invitation.create": "Üye davet etti",
  "invitation.revoke": "Daveti geri aldı",
  "issue.delete": "Hatayı sildi",
  "issue.merge": "Hataları birleştirdi",
  "issue.unmerge": "Birleştirilen hatayı ayırdı",
  "member.join": "Organizasyona katıldı",
  "member.remove": "Üyeyi çıkardı",
  "member.update": "Üyenin rolünü değiştirdi",
  "monitor.create": "Zamanlanmış görev izleyicisi oluşturdu",
  "monitor.delete": "Zamanlanmış görev izleyicisini sildi",
  "monitor.update": "Zamanlanmış görev izleyicisini değiştirdi",
  "organization.plan_update": "Planı değiştirdi",
  "organization.update": "Organizasyon ayarlarını değiştirdi",
  "owner_alias.update": "Sahip eşlemesini değiştirdi",
  "ownership.import_codeowners": "CODEOWNERS dosyasını içe aktardı",
  "ownership.update": "Sahiplik kurallarını değiştirdi",
  "privacy.delete": "Kişisel verileri sildi",
  "privacy.export": "Kişisel verileri dışa aktardı",
  "project.create": "Proje oluşturdu",
  "project.delete": "Projeyi sildi",
  "project.link_repository": "Depo bağladı",
  "project.unlink_repository": "Depo bağlantısını kaldırdı",
  "project.update": "Proje ayarlarını değiştirdi",
  "secrets.rotate": "Sırları yeni ana anahtarla yeniden mühürledi",
  "superadmin.access": "Sunucu yöneticisi olarak organizasyona girdi",
  "symbols.bundle.delete": "Kaynak eşleme paketini sildi",
  "symbols.debug_file.delete": "Sembol dosyasını sildi",
  "uptime.create": "Uptime denetimi ekledi",
  "uptime.delete": "Uptime denetimini sildi",
  "uptime.maintenance_end": "Bakımı bitirdi",
  "uptime.maintenance_start": "Bakım başlattı",
  "uptime.pause": "Uptime denetimini duraklattı",
  "uptime.resume": "Uptime denetimini sürdürdü",
  "uptime.update": "Uptime denetimini değiştirdi",
  "user.access_token.create": "Erişim anahtarı oluşturdu",
  "user.access_token.revoke": "Erişim anahtarını iptal etti",
  "user.admin_delete": "Kullanıcıyı sildi",
  "user.admin_update": "Kullanıcıyı değiştirdi",
  "user.create": "Kullanıcı oluşturdu",
  "user.delete": "Kullanıcı hesabını sildi",
  "user.password.change": "Parolasını değiştirdi",
  "user.password.reset": "Parolası sıfırlandı",
  "user.session.revoke": "Oturumlarını kapattı",
  "user.superadmin.grant": "Sunucu yöneticisi yaptı",
  "user.superadmin.revoke": "Sunucu yöneticiliğini kaldırdı",
  "user.two_factor.disable": "İki adımlı doğrulamayı kapattı",
  "user.two_factor.enable": "İki adımlı doğrulamayı açtı",
  "user.two_factor.recovery_codes": "Yeni kurtarma kodları oluşturdu",
  "user.two_factor.reset": "İki adımlı doğrulaması sıfırlandı",
};

const methods: Record<string, string> = {
  password: "parolayla",
  two_factor: "parola ve doğrulama koduyla",
  setup: "kurulumda",
  signup: "kayıt olurken",
  invitation: "daveti kabul ederken",
};

const reasons: Record<string, string> = {
  invalid_credentials: "hatalı e-posta ya da parola",
  account_disabled: "hesap devre dışı",
  too_many_attempts: "çok fazla deneme",
  second_factor: "hatalı doğrulama kodu",
};

/** The details worth showing of an entry's metadata, in Turkish. */
function details(e: AuditLogEntry): string {
  const m = e.metadata;
  const out: string[] = [];
  if (m.method) {
    out.push(
      m.method.startsWith("oidc:")
        ? `kimlik sağlayıcısıyla (${m.method.slice(5)})`
        : (methods[m.method] ?? m.method),
    );
  }
  if (m.device) out.push(m.device);
  if (m.reason) out.push(reasons[m.reason] ?? m.reason);
  if (m.via === "cli")
    out.push(`komut satırından${m.os_user ? ` (${m.os_user}${m.host ? `@${m.host}` : ""})` : ""}`);
  return out.join(", ");
}

const columns: DataColumn<AuditLogEntry>[] = [
  {
    id: "action",
    header: "İşlem",
    hideable: false,
    value: (e) => [actionLabels[e.action] ?? e.action, details(e)].filter(Boolean).join(": "),
    cell: (e) => (
      <>
        {actionLabels[e.action] ?? e.action}
        {details(e) ? (
          <span className="block font-normal text-muted-foreground text-xs">{details(e)}</span>
        ) : null}
      </>
    ),
  },
  {
    id: "target",
    header: "Hedef",
    hideable: false,
    className: "max-w-60 truncate text-muted-foreground",
    mobile: "subtitle",
    // A login targets the person who signed in; their name is in the next column.
    value: (e) => e.targetName || (e.targetId === e.actor?.id ? undefined : e.targetId),
  },
  {
    id: "actor",
    header: "Kişi",
    hideable: false,
    className: "max-w-48 truncate",
    value: (e) => e.actor?.name || e.actor?.email || "Sistem",
  },
  {
    id: "ip",
    header: "IP adresi",
    hideable: false,
    className: "font-mono text-xs text-muted-foreground",
    value: (e) => e.ipAddress,
  },
  {
    id: "time",
    header: "Zaman",
    hideable: false,
    align: "end",
    mobile: "trailing",
    value: (e) => toDate(e.createdAt),
    cell: (e) => <RelativeTime value={e.createdAt} className="text-muted-foreground" />,
  },
];

/** A tab with audit log entries, newest first. */
export function AuditEntries({
  title,
  description,
  rows,
  loading,
  error,
  onRetry,
  onMore,
  loadingMore,
  loadPage,
  empty,
}: {
  title: string;
  description: string;
  rows: AuditLogEntry[];
  loading: boolean;
  error: unknown;
  onRetry: () => void;
  /** Loads older entries; missing on the last page. */
  onMore?: () => void;
  loadingMore: boolean;
  /** Reads one page of the whole log, for the exported file. */
  loadPage: (
    pageToken: string,
    signal: AbortSignal,
  ) => Promise<{ entries: AuditLogEntry[]; nextPageToken: string }>;
  empty: ReactNode;
}) {
  return (
    <div className="grid grid-cols-1 gap-5 py-6 *:min-w-0 md:py-8">
      <TabHeader title={title} description={description} />
      <DataTable
        caption={title}
        columns={columns}
        rows={rows}
        getRowId={(e) => e.id}
        itemLabel="kayıt"
        manual
        loading={loading}
        error={error ? <ErrorState error={error} onRetry={onRetry} /> : undefined}
        empty={<EmptyState title="Henüz kayıt yok">{empty}</EmptyState>}
        onLoadMore={onMore}
        loadingMore={loadingMore}
        exportable={{
          loadAll: (load) =>
            loadEveryPage(load, async (pageToken, signal) => {
              const page = await loadPage(pageToken, signal);
              return { rows: page.entries, next: page.nextPageToken };
            }),
          maxRows: maxExportRows,
        }}
      />
    </div>
  );
}
