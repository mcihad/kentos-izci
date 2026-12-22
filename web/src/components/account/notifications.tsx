import { clone, create } from "@bufbuild/protobuf";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { Field } from "@kentos/components/common/field";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { Switch } from "@kentos/components/ui/switch";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "sonner";
import { SettingsBody, SettingsForm, SettingsSave, SettingsSection } from "@/components/app/settings";
import {
  DigestFrequency,
  type NotificationChannels,
  NotificationChannelsSchema,
  type NotificationSettings,
  NotificationSettingsSchema,
  UserService,
} from "@/gen/izci/api/v1/user_pb";
import { baseTransport } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

type Kind = "assigned" | "mentioned" | "regressed" | "commented" | "usage";

type KindRow = { key: Kind; title: string; detail: string };

const kinds: KindRow[] = [
  {
    key: "assigned",
    title: "Bir hata bana atandığında",
    detail: "Bir üye ya da bir sahiplik kuralı atadığında.",
  },
  {
    key: "mentioned",
    title: "Bir yorumda anıldığımda",
    detail: "Yorumda @ ile e-posta adresinizin @ öncesi ya da tamamı yazıldığında.",
  },
  {
    key: "regressed",
    title: "Takip ettiğim hata geri döndüğünde",
    detail: "Çözülen hata yeniden görüldüğünde.",
  },
  { key: "commented", title: "Takip ettiğim hataya yorum yazıldığında", detail: "Kendi yorumlarınız hariç." },
  {
    key: "usage",
    title: "Kota dolarken ya da olay kaybolurken",
    detail: "Yalnız sahibi ya da yöneticisi olduğunuz organizasyonlar için.",
  },
];

/** Account tab: where personal notifications go besides the inbox. */
export function NotificationPreferences() {
  const q = useQuery(UserService.method.getNotificationSettings, {}, { transport: baseTransport });
  if (!q.data?.settings) return <Skeleton className="my-6 h-64 w-full max-w-6xl" />;
  return (
    <PreferencesForm
      initial={q.data.settings}
      emailAvailable={q.data.emailAvailable}
      telegramAvailable={q.data.telegramAvailable}
    />
  );
}

function PreferencesForm({
  initial,
  emailAvailable,
  telegramAvailable,
}: {
  initial: NotificationSettings;
  emailAvailable: boolean;
  telegramAvailable: boolean;
}) {
  const qc = useQueryClient();
  const [settings, setSettings] = useState(() => clone(NotificationSettingsSchema, initial));
  const save = useMutation(UserService.method.updateNotificationSettings, {
    transport: baseTransport,
    onSuccess: () => {
      toast.success("Bildirim tercihleri kaydedildi");
      void qc.invalidateQueries();
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const channelsOf = (k: Kind): NotificationChannels => settings[k] ?? create(NotificationChannelsSchema);
  const set = (k: Kind, field: "email" | "telegram", on: boolean) => {
    const next = clone(NotificationSettingsSchema, settings);
    next[k] = create(NotificationChannelsSchema, { ...channelsOf(k), [field]: on });
    setSettings(next);
  };

  const channel = (field: "email" | "telegram", header: string, available: boolean): DataColumn<KindRow> => ({
    id: field,
    header,
    hideable: false,
    align: "center",
    width: "8rem",
    cell: (k) => (
      <Switch
        checked={channelsOf(k.key)[field]}
        disabled={!available}
        onCheckedChange={(v) => set(k.key, field, v)}
        aria-label={`${k.title}: ${header}`}
      />
    ),
  });

  return (
    <SettingsBody>
      <SettingsForm
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate({ settings });
        }}
      >
        <SettingsSection
          title="Bildirimler"
          description={
            <>
              Hepsi üst çubuktaki bildirim kutusuna düşer; burada hangilerinin ayrıca e-postayla ya da
              Telegram'la gelmesini seçersiniz.
              <span className="mt-2 block">
                Size atanan, yorum yazdığınız ve anıldığınız hataları kendiliğinden takip edersiniz;
                diğerlerini hata sayfasındaki <b className="font-medium text-foreground">Takip et</b> ile
                eklersiniz.
              </span>
            </>
          }
        >
          <DataTable
            caption="Bildirim tercihleri"
            rows={kinds}
            getRowId={(k) => k.key}
            itemLabel="bildirim"
            exportable={false}
            columns={[
              {
                id: "kind",
                header: "Ne zaman",
                hideable: false,
                cell: (k) => (
                  <>
                    {k.title}
                    <span className="block whitespace-normal font-normal text-muted-foreground text-xs">
                      {k.detail}
                    </span>
                  </>
                ),
              },
              channel("email", "E-posta", emailAvailable),
              channel("telegram", "Telegram", telegramAvailable),
            ]}
          />
          {!emailAvailable || !telegramAvailable ? (
            <ul className="grid gap-1 text-muted-foreground text-sm">
              {!emailAvailable ? (
                <li>E-posta için sunucu yöneticisinin SMTP ayarlarını yapması gerekir.</li>
              ) : null}
              {!telegramAvailable ? (
                <li>Telegram için Telegram sekmesinden hesabınızı bota bağlayın (sunucuda bot ayarlıysa).</li>
              ) : null}
            </ul>
          ) : null}
        </SettingsSection>
        <SettingsSection
          title="Özet e-postası"
          description="Üyesi olduğunuz organizasyonların olay sayılarını, yeni, geri dönen ve en çok artan hatalarını özetler."
          columns={2}
        >
          <Field
            label="Sıklık"
            span="full"
            htmlFor="digest"
            hint="Günlük özet her sabah 08.00'de son 24 saati, haftalık özet pazartesi sabahı geçen haftayı kapsar."
          >
            <Select
              value={String(settings.digest)}
              disabled={!emailAvailable}
              onValueChange={(v) => {
                const next = clone(NotificationSettingsSchema, settings);
                next.digest = Number(v) as DigestFrequency;
                setSettings(next);
              }}
            >
              <SelectTrigger id="digest" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={String(DigestFrequency.UNSPECIFIED)}>Gönderilmesin</SelectItem>
                <SelectItem value={String(DigestFrequency.DAILY)}>Her gün</SelectItem>
                <SelectItem value={String(DigestFrequency.WEEKLY)}>Her hafta</SelectItem>
              </SelectContent>
            </Select>
          </Field>
        </SettingsSection>
        <SettingsSave mutation={save} />
      </SettingsForm>
    </SettingsBody>
  );
}
