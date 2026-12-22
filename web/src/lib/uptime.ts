import type { Duration } from "@bufbuild/protobuf/wkt";
import {
  type UptimeBucket,
  type UptimeCheck,
  UptimeOutcome,
  UptimeReason,
  type UptimeResult,
  UptimeStatus,
} from "@/gen/izci/api/v1/uptime_pb";
import { formatCompact, toDate } from "@/lib/format";

/** A protobuf duration in milliseconds; 0 when there is none. */
export function millis(d: Duration | undefined): number {
  return d ? Number(d.seconds) * 1000 + d.nanos / 1e6 : 0;
}

const percent = new Intl.NumberFormat("tr-TR", {
  style: "percent",
  minimumFractionDigits: 2,
  maximumFractionDigits: 2,
  trailingZeroDisplay: "stripIfInteger",
  // An address that was down is never shown as up all the time.
  roundingMode: "floor",
});

/** %99,98; a dash when nothing was measured. */
export function formatAvailability(a: number | undefined): string {
  return a === undefined ? "—" : percent.format(a);
}

/** What the state of a check is called and how alarming it is. */
export type UptimeLook = {
  label: string;
  tone: "neutral" | "info" | "success" | "warning" | "danger";
  /** Pulses: somebody should look at it now. */
  live?: boolean;
};

/** The state of a check in words, the most important thing first. */
export function uptimeLook(c: UptimeCheck): UptimeLook {
  if (c.paused) return { label: "Duraklatıldı", tone: "neutral" };
  if (c.maintenanceUntil) return { label: "Bakımda", tone: "info" };
  if (c.status === UptimeStatus.DOWN) {
    return c.recoveringSince
      ? { label: "Düzeliyor", tone: "warning", live: true }
      : { label: "Erişilemiyor", tone: "danger", live: true };
  }
  if (c.lastResult?.outcome === UptimeOutcome.UNKNOWN) return { label: "Ölçülemiyor", tone: "neutral" };
  // Failed, but not often enough yet to be an outage.
  if (c.failures > 0) return { label: "Doğrulanıyor", tone: "warning" };
  if (c.status === UptimeStatus.UP) return { label: "Erişilebilir", tone: "success" };
  return { label: "İlk denetim bekleniyor", tone: "neutral" };
}

/** Whether a check needs somebody: it is down and nobody expects that. */
export function isDown(c: UptimeCheck): boolean {
  return c.status === UptimeStatus.DOWN && !c.paused && !c.maintenanceUntil;
}

const reasons: Record<UptimeReason, string> = {
  [UptimeReason.UNSPECIFIED]: "",
  [UptimeReason.DNS]: "Alan adı çözümlenemedi",
  [UptimeReason.REFUSED]: "Sunucu bağlantıyı reddetti",
  [UptimeReason.CONNECT]: "Sunucuya bağlanılamadı",
  [UptimeReason.TIMEOUT]: "Zamanında yanıt vermedi",
  [UptimeReason.CERTIFICATE_EXPIRED]: "Sertifikanın süresi dolmuş",
  [UptimeReason.CERTIFICATE_HOST]: "Sertifika başka bir alan adına ait",
  [UptimeReason.CERTIFICATE_UNTRUSTED]: "Sertifika güvenilir değil",
  [UptimeReason.TLS]: "TLS bağlantısı kurulamadı",
  [UptimeReason.STATUS]: "Beklenmeyen yanıt",
  [UptimeReason.TEXT]: "Beklenen metin sayfada yok",
  [UptimeReason.REDIRECTS]: "Çok fazla yönlendirme",
  [UptimeReason.PROTOCOL]: "Geçersiz HTTP yanıtı",
  [UptimeReason.BLOCKED]: "Adres izin verilmeyen bir ağda",
};

/** "Beklenmeyen yanıt: 503"; empty when nothing failed. */
export function describeReason(r: { reason: UptimeReason; statusCode: number } | undefined): string {
  if (!r) return "";
  const text = reasons[r.reason];
  return text && r.reason === UptimeReason.STATUS && r.statusCode ? `${text}: ${r.statusCode}` : text;
}

/** What to do about a failure whose cause is easy to miss. */
export function reasonHint(r: UptimeResult | undefined): string {
  switch (r?.reason) {
    case UptimeReason.BLOCKED:
      return "İzci varsayılan olarak yalnız internetten erişilen adresleri denetler. Kurum içi bir ağı sunucu yöneticisi UPTIME_ALLOWED_NETWORKS ayarıyla açar.";
    case UptimeReason.CERTIFICATE_UNTRUSTED:
      return "Sunucu ara sertifikaları göndermiyor ya da sertifika kurumsal bir otorite tarafından imzalanmış olabilir. Tarayıcılar bunu gizleyebilir, uygulamalar gizlemez.";
    case UptimeReason.TEXT:
      return "İzci sayfanın sunucudan gelen hâline bakar; tarayıcıda JavaScript'le eklenen metni görmez.";
    default:
      return "";
  }
}

/** Whole days until a certificate ends; negative once it has. */
export function daysLeft(c: UptimeCheck, now = Date.now()): number | undefined {
  const until = toDate(c.certificateExpiresAt);
  return until ? Math.floor((until.getTime() - now) / 86_400_000) : undefined;
}

export type BucketState = "none" | "up" | "partial" | "down";

/** How a stretch of time went; short buckets hold single requests and no measured time. */
export function bucketState(b: UptimeBucket): BucketState {
  if (b.checks === 0) return "none";
  const measured = millis(b.measured);
  if (measured === 0) return b.failed === 0 ? "up" : b.failed === b.checks ? "down" : "partial";
  const down = millis(b.down);
  if (down === 0) return "up";
  return down / measured > 0.5 ? "down" : "partial";
}

/** How often an address is checked, in words. */
export const intervals = [
  { value: 60, label: "Dakikada bir" },
  { value: 120, label: "2 dakikada bir" },
  { value: 300, label: "5 dakikada bir" },
  { value: 600, label: "10 dakikada bir" },
  { value: 1800, label: "30 dakikada bir" },
  { value: 3600, label: "Saatte bir" },
];

/** "Dakikada bir"; intervals set through the API may be any number of seconds. */
export function intervalLabel(seconds: number): string {
  return intervals.find((i) => i.value === seconds)?.label ?? `${seconds} saniyede bir`;
}

/** The width of the value axis the kit's StackedBars gives values up to `max`. */
export function chartAxis(max: number): number {
  const power = 10 ** Math.floor(Math.log10(Math.max(1, max)));
  const top = ([1, 2, 5, 10].find((m) => m * power >= max) ?? 10) * power;
  return formatCompact(top).length * 7 + 10;
}

/** The address without what every address has. */
export function shortAddress(url: string): string {
  return url.replace(/^https?:\/\//, "").replace(/\/$/, "");
}
