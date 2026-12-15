import { clone, create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { StackedBars } from "@kentos/components/charts/stacked-bars";
import { SwitchCard } from "@kentos/components/common/choice-card";
import { Field } from "@kentos/components/common/field";
import { FormGroup } from "@kentos/components/common/form-layout";
import { Meter } from "@kentos/components/common/meter";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { Textarea } from "@kentos/components/ui/textarea";
import { useState } from "react";
import { SettingsBody, SettingsForm, SettingsSave, SettingsSection } from "@/components/app/settings";
import {
  FilterReason,
  InboundFiltersSchema,
  type Project,
  ProjectService,
  ProjectSettingsSchema,
} from "@/gen/izci/api/v1/project_pb";
import { formatNumber } from "@/lib/format";
import { useOrg } from "@/lib/org";
import { canAdmin } from "@/lib/session";
import { useUpdateProject } from "./use-project";

const reasonLabels: Record<FilterReason, string> = {
  [FilterReason.UNSPECIFIED]: "Diğer",
  [FilterReason.ENVIRONMENT]: "Kayıt dışı ortam",
  [FilterReason.BROWSER_EXTENSION]: "Tarayıcı eklentisi",
  [FilterReason.WEB_CRAWLER]: "Bot",
  [FilterReason.LEGACY_BROWSER]: "Eski tarayıcı",
  [FilterReason.LOCALHOST]: "Yerel geliştirme",
  [FilterReason.ERROR_MESSAGE]: "Hata mesajı",
  [FilterReason.IP_ADDRESS]: "IP adresi",
  [FilterReason.RELEASE]: "Sürüm",
};

type Toggle = "browserExtensions" | "webCrawlers" | "legacyBrowsers" | "localhost";

const toggles: { key: Toggle; label: string; hint: string }[] = [
  {
    key: "browserExtensions",
    label: "Tarayıcı eklentileri",
    hint: "Eklenti betiklerinden (chrome-extension://, moz-extension:// …) gelen hataları, eklentilerin bilinen hatalarını ve ayrıntısız “Script error.” hatalarını atar.",
  },
  {
    key: "webCrawlers",
    label: "Botlar",
    hint: "Arama motoru botlarından, bağlantı önizleyicilerinden ve çalışma süresi denetleyicilerinden (Googlebot, Bingbot, Pingdom, Lighthouse …) gelen olayları atar.",
  },
  {
    key: "legacyBrowsers",
    label: "Eski tarayıcılar",
    hint: "Internet Explorer, Edge 18, Safari 11, Chrome 79, Firefox 77, Opera 66 ve öncesi ile Opera Mini ve eski Android tarayıcısından gelen olayları atar.",
  },
  {
    key: "localhost",
    label: "Yerel geliştirme",
    hint: "localhost, 127.0.0.1 ya da ::1 adresindeki sayfalardan ve bu adreslerden gönderilen olayları atar.",
  },
];

const lines = (s: string) =>
  s
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);

/** Inbound filters: what is dropped at ingest, and how much was. */
export function ProjectFilters({ project }: { project: Project }) {
  const org = useOrg();
  const admin = canAdmin(org.role);
  const update = useUpdateProject();
  const f = project.settings?.filters;
  const [on, setOn] = useState<Record<Toggle, boolean>>({
    browserExtensions: f?.browserExtensions ?? false,
    webCrawlers: f?.webCrawlers ?? false,
    legacyBrowsers: f?.legacyBrowsers ?? false,
    localhost: f?.localhost ?? false,
  });
  const [environments, setEnvironments] = useState(project.settings?.ignoredEnvironments.join("\n") ?? "");
  const [messages, setMessages] = useState(f?.errorMessages.join("\n") ?? "");
  const [ips, setIps] = useState(f?.ipAddresses.join("\n") ?? "");
  const [releases, setReleases] = useState(f?.releases.join("\n") ?? "");
  const stats = useQuery(ProjectService.method.getFilterStats, { project: project.slug });

  const save = () => {
    const settings = clone(ProjectSettingsSchema, project.settings ?? create(ProjectSettingsSchema));
    settings.ignoredEnvironments = lines(environments.replaceAll(",", "\n")).map((e) => e.toLowerCase());
    settings.filters = create(InboundFiltersSchema, {
      ...on,
      errorMessages: lines(messages),
      ipAddresses: lines(ips),
      releases: lines(releases),
    });
    update.mutate({ slug: project.slug, settings });
  };

  // The last 30 days, with empty days filled in.
  const byDay = new Map((stats.data?.days ?? []).map((d) => [d.day, Number(d.count)]));
  const points = Array.from({ length: 30 }, (_, i) => {
    const t = new Date();
    t.setUTCHours(0, 0, 0, 0);
    t.setUTCDate(t.getUTCDate() - 29 + i);
    return { t, v: byDay.get(t.toISOString().slice(0, 10)) ?? 0 };
  });
  const total = Number(stats.data?.total ?? 0n);

  return (
    <SettingsBody>
      <SettingsSection
        title="Son 30 günde atılan olaylar"
        description="Filtrelere takılan olaylar saklanmaz; hız sınırına ve aylık kotaya da sayılmaz."
      >
        {stats.isPending ? (
          <Skeleton className="h-28 w-full" />
        ) : total === 0 ? (
          <p className="text-muted-foreground text-sm">Son 30 günde filtrelere takılan olay yok.</p>
        ) : (
          <div className="grid grid-cols-1 gap-x-8 gap-y-5 md:grid-cols-2">
            <div className="min-w-0">
              <p className="font-semibold text-2xl text-strong tabular">{formatNumber(total)}</p>
              <StackedBars
                layers={[{ key: "filtered", label: "Atılan", color: "var(--muted-foreground)", points }]}
                step={86_400_000}
                height={64}
              />
            </div>
            <div className="grid content-start gap-3">
              {(stats.data?.reasons ?? []).map((r) => (
                <Meter
                  key={r.reason}
                  size="sm"
                  label={reasonLabels[r.reason]}
                  value={Number(r.count)}
                  max={total}
                  valueText={formatNumber(r.count)}
                />
              ))}
            </div>
          </div>
        )}
      </SettingsSection>

      <SettingsForm
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <SettingsSection
          title="Hazır filtreler"
          description="Bilinen gürültü kaynaklarını tek dokunuşla eler."
        >
          <div className="grid gap-2.5">
            {toggles.map((t) => (
              <SwitchCard
                key={t.key}
                title={t.label}
                description={t.hint}
                checked={on[t.key]}
                disabled={!admin}
                onCheckedChange={(v) => setOn((s) => ({ ...s, [t.key]: v }))}
              />
            ))}
          </div>
        </SettingsSection>

        <SettingsSection
          title="Kendi filtreleriniz"
          description="Her satıra bir desen yazın; * her şeyle eşleşir, büyük küçük harf fark etmez."
        >
          <Field label="Hata mesajları" htmlFor="filter-messages" hint="Örnek: *ResizeObserver loop*">
            <Textarea
              id="filter-messages"
              rows={4}
              className="font-mono"
              placeholder={"*ResizeObserver loop*\nChunkLoadError*"}
              value={messages}
              disabled={!admin}
              onChange={(e) => setMessages(e.target.value)}
            />
          </Field>
          <Field
            label="IP adresleri"
            htmlFor="filter-ips"
            hint="Bir adres ya da aralık (10.0.0.0/8). Hem son kullanıcının hem olayı gönderen sunucunun adresine bakılır."
          >
            <Textarea
              id="filter-ips"
              rows={3}
              className="font-mono"
              placeholder={"203.0.113.7\n10.20.0.0/16"}
              value={ips}
              disabled={!admin}
              onChange={(e) => setIps(e.target.value)}
            />
          </Field>
          <FormGroup columns={2}>
            <Field label="Sürümler" htmlFor="filter-releases" hint="Geliştirme derlemeleri için *-dev.">
              <Textarea
                id="filter-releases"
                rows={3}
                className="font-mono"
                placeholder={"*-dev\nkalem-web@4.*"}
                value={releases}
                disabled={!admin}
                onChange={(e) => setReleases(e.target.value)}
              />
            </Field>
            <Field
              label="Kayıt dışı ortamlar"
              htmlFor="filter-envs"
              hint="Ortamın tam adı, örneğin development ya da test."
            >
              <Textarea
                id="filter-envs"
                rows={3}
                className="font-mono"
                value={environments}
                disabled={!admin}
                onChange={(e) => setEnvironments(e.target.value)}
              />
            </Field>
          </FormGroup>
        </SettingsSection>
        {admin ? <SettingsSave mutation={update}>Filtreleri kaydet</SettingsSave> : null}
      </SettingsForm>
    </SettingsBody>
  );
}
