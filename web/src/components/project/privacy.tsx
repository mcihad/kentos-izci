import { clone, create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { RadioCard, RadioCardGroup, SwitchCard } from "@kentos/components/common/choice-card";
import { Field } from "@kentos/components/common/field";
import { FormGroup } from "@kentos/components/common/form-layout";
import { Input } from "@kentos/components/ui/input";
import { Textarea } from "@kentos/components/ui/textarea";
import { useState } from "react";
import { SettingsBody, SettingsForm, SettingsSave, SettingsSection } from "@/components/app/settings";
import { OrganizationService } from "@/gen/izci/api/v1/organization_pb";
import {
  InAppRulesSchema,
  IpStorage,
  PrivacySettingsSchema,
  type Project,
  ProjectSettingsSchema,
} from "@/gen/izci/api/v1/project_pb";
import { useOrg } from "@/lib/org";
import { canAdmin } from "@/lib/session";
import { lines, useUpdateProject } from "./use-project";

const ipOptions = [
  { value: IpStorage.FULL, label: "Tam adres", hint: "Hatanın hangi ağdan geldiğini ayırt etmek için." },
  { value: IpStorage.ANONYMIZED, label: "Anonimleştirilmiş", hint: "Son bölüm sıfırlanır: 85.105.12.0" },
  { value: IpStorage.NONE, label: "Saklanmasın", hint: "KVKK gereği IP adresi hiç kaydedilmez." },
];

export function ProjectPrivacy({ project }: { project: Project }) {
  const org = useOrg();
  const admin = canAdmin(org.role);
  const update = useUpdateProject();
  const s = project.settings;
  const [ip, setIp] = useState<IpStorage>(s?.privacy?.ipStorage || IpStorage.FULL);
  const [scrub, setScrub] = useState(s?.privacy?.scrubFields.join("\n") ?? "");
  const [safe, setSafe] = useState(s?.privacy?.safeFields.join("\n") ?? "");
  const [cookies, setCookies] = useState(s?.privacy?.storeCookieValues ?? false);
  const [bodies, setBodies] = useState(s?.privacy?.storeRequestBodies ?? true);
  const [attachments, setAttachments] = useState(!(s?.privacy?.discardAttachments ?? false));
  const [include, setInclude] = useState(s?.inApp?.include.join("\n") ?? "");
  const [exclude, setExclude] = useState(s?.inApp?.exclude.join("\n") ?? "");
  const [retention, setRetention] = useState(String(s?.privacy?.retentionDays ?? 0));
  // Projects keep their data at most as long as the organization does.
  const o = useQuery(OrganizationService.method.getOrganization, {}, { staleTime: 60_000 }).data
    ?.organization;
  const orgDays = o ? o.settings?.retentionDays || o.maxRetentionDays : 0;

  return (
    <SettingsBody>
      <SettingsForm
        onSubmit={(e) => {
          e.preventDefault();
          const settings = clone(ProjectSettingsSchema, project.settings ?? create(ProjectSettingsSchema));
          settings.privacy = create(PrivacySettingsSchema, {
            ipStorage: ip,
            scrubFields: lines(scrub),
            safeFields: lines(safe),
            storeCookieValues: cookies,
            storeRequestBodies: bodies,
            discardAttachments: !attachments,
            retentionDays: Math.max(0, Math.trunc(Number(retention) || 0)),
          });
          settings.inApp = create(InAppRulesSchema, { include: lines(include), exclude: lines(exclude) });
          update.mutate({ slug: project.slug, settings });
        }}
      >
        <SettingsSection
          title="İstemci IP adresi"
          description="Olaylarla gelen IP adreslerinin nasıl saklanacağı."
        >
          <RadioCardGroup
            value={String(ip)}
            onValueChange={(v) => setIp(Number(v) as IpStorage)}
            disabled={!admin}
            aria-label="İstemci IP adresi"
          >
            {ipOptions.map((o) => (
              <RadioCard key={o.value} value={String(o.value)} title={o.label} description={o.hint} />
            ))}
          </RadioCardGroup>
        </SettingsSection>

        <SettingsSection
          title="Saklama süresi"
          description={`Projenin olayları, ekleri ve geri bildirimleri bu kadar gün saklanır; süresi dolanlar birkaç saat içinde silinir.${
            orgDays
              ? ` Organizasyon verileri ${orgDays} gün saklıyor; proje daha kısa bir süre seçebilir.`
              : ""
          }`}
          columns={2}
        >
          <Field
            label="Saklama süresi (gün)"
            span="full"
            htmlFor="retention"
            hint="0: organizasyonun süresi. Kısaltmak kimliğinizi yeniden doğrulamanızı ister."
          >
            <Input
              id="retention"
              type="number"
              min={0}
              max={orgDays || 3650}
              value={retention}
              onChange={(e) => setRetention(e.target.value)}
              disabled={!admin}
            />
          </Field>
        </SettingsSection>

        <SettingsSection
          title="Hassas veriler"
          description="Parola, token, kart numarası ve T.C. kimlik numarası gibi değerler her zaman gizlenir; buradaki alanlar da gizlenir."
        >
          <FormGroup columns={2}>
            <Field
              label="Ek olarak gizlenecek alanlar"
              htmlFor="scrub"
              hint="Her satıra bir alan adı; büyük/küçük harf fark etmez."
            >
              <Textarea
                id="scrub"
                value={scrub}
                onChange={(e) => setScrub(e.target.value)}
                disabled={!admin}
                className="min-h-24 font-mono text-sm"
                placeholder={"iban\nvergi_no"}
              />
            </Field>
            <Field
              label="Gizlenmeyecek alanlar"
              htmlFor="safe"
              hint="Yanlışlıkla gizlenen, zararsız alanlar."
            >
              <Textarea
                id="safe"
                value={safe}
                onChange={(e) => setSafe(e.target.value)}
                disabled={!admin}
                className="min-h-24 font-mono text-sm"
              />
            </Field>
          </FormGroup>
          <div className="grid gap-2.5">
            <SwitchCard
              title="Çerez değerlerini sakla"
              description="Kapalıyken yalnız çerezlerin adları görünür."
              checked={cookies}
              onCheckedChange={setCookies}
              disabled={!admin}
            />
            <SwitchCard
              title="İstek gövdelerini sakla"
              description="Gizlenmesi gereken alanlar gövdede de gizlenir."
              checked={bodies}
              onCheckedChange={setBodies}
              disabled={!admin}
            />
            <SwitchCard
              title="Olay eklerini sakla"
              description="Ekran görüntüleri ve günlük dosyaları gizleme kurallarından geçmeden saklanır. Uygulama göndermiyorsa bu ayarın etkisi yoktur."
              checked={attachments}
              onCheckedChange={setAttachments}
              disabled={!admin}
            />
          </div>
        </SettingsSection>

        <SettingsSection
          title="Uygulama kodu"
          description="Yığın izinde hangi çerçevelerin sizin kodunuz sayılacağı. Gruplama ve “yalnız uygulama kodu” görünümü buna göre çalışır."
          columns={2}
        >
          <Field
            label="Uygulama kodu sayılacak önekler"
            htmlFor="inapp-include"
            hint="Her satıra bir modül, paket ya da yol."
          >
            <Textarea
              id="inapp-include"
              value={include}
              onChange={(e) => setInclude(e.target.value)}
              disabled={!admin}
              className="min-h-24 font-mono text-sm"
              placeholder={"KentOS.\ngithub.com/kentos/"}
            />
          </Field>
          <Field
            label="Kütüphane sayılacak önekler"
            htmlFor="inapp-exclude"
            hint="Her satıra bir modül, paket ya da yol."
          >
            <Textarea
              id="inapp-exclude"
              value={exclude}
              onChange={(e) => setExclude(e.target.value)}
              disabled={!admin}
              className="min-h-24 font-mono text-sm"
            />
          </Field>
        </SettingsSection>
        {admin ? <SettingsSave mutation={update} /> : null}
      </SettingsForm>
    </SettingsBody>
  );
}
