import { clone, create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { SwitchCard } from "@kentos/components/common/choice-card";
import { SecretValue } from "@kentos/components/common/copy-button";
import { Field } from "@kentos/components/common/field";
import { Input } from "@kentos/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { SettingsBody, SettingsForm, SettingsSave, SettingsSection } from "@/components/app/settings";
import {
  type Project,
  ProjectService,
  ProjectSettingsSchema,
  TraceSettingsSchema,
} from "@/gen/izci/api/v1/project_pb";
import { Level } from "@/gen/izci/ingest/v1/event_pb";
import { levels } from "@/lib/labels";
import { useOrg } from "@/lib/org";
import { canAdmin } from "@/lib/session";
import { useUpdateProject } from "./use-project";

const logLevels = [Level.DEBUG, Level.INFO, Level.WARNING, Level.ERROR, Level.FATAL];
const whole = (s: string) => Math.max(0, Math.trunc(Number(s) || 0));

/** Which traces and log lines are kept, and where OpenTelemetry sends them. */
export function ProjectTraces({ project }: { project: Project }) {
  const org = useOrg();
  const admin = canAdmin(org.role);
  const update = useUpdateProject();
  const t = project.settings?.traces;
  const [enabled, setEnabled] = useState(!t?.disabled);
  const [logs, setLogs] = useState(!t?.discardLogs);
  const [slow, setSlow] = useState(String(t?.slowThresholdMs || 1000));
  const [level, setLevel] = useState<Level>(t?.minLogLevel || Level.WARNING);
  const [spans, setSpans] = useState(String(t?.spansPerMinute ?? 0));
  const [lines, setLines] = useState(String(t?.logsPerMinute ?? 0));
  const [exceptions, setExceptions] = useState(!t?.ignoreOtlpExceptions);
  const ep = useQuery(ProjectService.method.getIngestEndpoints, { project: project.slug }).data;

  return (
    <SettingsBody>
      <SettingsForm
        onSubmit={(e) => {
          e.preventDefault();
          const settings = clone(ProjectSettingsSchema, project.settings ?? create(ProjectSettingsSchema));
          settings.traces = create(TraceSettingsSchema, {
            disabled: !enabled,
            discardLogs: !logs,
            slowThresholdMs: whole(slow),
            minLogLevel: level,
            spansPerMinute: whole(spans),
            logsPerMinute: whole(lines),
            ignoreOtlpExceptions: !exceptions,
          });
          update.mutate({ slug: project.slug, settings });
        }}
      >
        <SettingsSection
          title="Neler saklansın"
          description="Bu ayarlar hataları hiç etkilemez; hatalar her durumda kaydedilir."
        >
          <div className="grid gap-2.5">
            <SwitchCard
              title="Performans izleri ve loglar"
              description="İsteklerin adımları, süreleri ve logları. Kapatınca gelen veri atılır, uygulama hata almaz."
              checked={enabled}
              onCheckedChange={setEnabled}
              disabled={!admin}
            />
            <SwitchCard
              title="Loglar"
              description="Uygulamanın yazdığı log satırları. Kapatınca yalnız adımlar ve süreler saklanır."
              checked={enabled && logs}
              onCheckedChange={setLogs}
              disabled={!admin || !enabled}
            />
          </div>
        </SettingsSection>

        <SettingsSection
          title="Eşikler"
          description="Hatalı ve yavaş isteklerin adımları, sıradan isteklerinkinden uzun süre saklanır."
          columns={2}
        >
          <Field
            label="Yavaş istek eşiği (ms)"
            htmlFor="trace-slow"
            hint="Bu süreyi bulan istek yavaş sayılır."
          >
            <Input
              id="trace-slow"
              type="number"
              required
              min={1}
              max={600_000}
              value={slow}
              onChange={(e) => setSlow(e.target.value)}
              disabled={!admin}
            />
          </Field>
          <Field label="En düşük log düzeyi" htmlFor="trace-level" hint="Bundan düşük loglar atılır.">
            <Select value={String(level)} onValueChange={(v) => setLevel(Number(v))} disabled={!admin}>
              <SelectTrigger id="trace-level" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {logLevels.map((l) => (
                  <SelectItem key={l} value={String(l)}>
                    {levels[l].label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </SettingsSection>

        <SettingsSection
          title="Dakikalık sınırlar"
          description="Sınırı aşan adımlar ve loglar atılır. Hataların sınırı ayrıdır; bu veriler ondan düşülmez."
          columns={2}
        >
          <Field label="Adım" htmlFor="trace-spans" hint="0: sunucu varsayılanı.">
            <Input
              id="trace-spans"
              type="number"
              min={0}
              max={10_000_000}
              value={spans}
              onChange={(e) => setSpans(e.target.value)}
              disabled={!admin}
            />
          </Field>
          <Field label="Log satırı" htmlFor="trace-logs" hint="0: sunucu varsayılanı.">
            <Input
              id="trace-logs"
              type="number"
              min={0}
              max={10_000_000}
              value={lines}
              onChange={(e) => setLines(e.target.value)}
              disabled={!admin}
            />
          </Field>
        </SettingsSection>

        <SettingsSection
          title="OpenTelemetry istisnaları"
          description="Yalnız doğrudan İzci adresine gelen OpenTelemetry verisi için geçerlidir. Sentry SDK'ları hatayı zaten ayrıca gönderir."
        >
          <SwitchCard
            title="İstisnalardan hata kaydı aç"
            description="Uygulama hatalarını ayrıca bir Sentry ya da İzci SDK'sıyla gönderiyorsa kapatın; yoksa aynı hata iki kez görünür."
            checked={exceptions}
            onCheckedChange={setExceptions}
            disabled={!admin}
          />
        </SettingsSection>
        {admin ? <SettingsSave mutation={update} /> : null}
      </SettingsForm>

      {ep ? (
        <SettingsSection
          title="OpenTelemetry ile bağlanın"
          description="Sentry SDK'sı kullanan uygulamalar için gerekmez; onlar DSN ile gönderir. Metrikler hata vermeden kabul edilir ama saklanmaz."
          columns={1}
        >
          <Field label="OTLP adresi (HTTP)">
            <SecretValue value={ep.baseUrl} />
          </Field>
          <Field label="OTLP hedefi (gRPC)">
            <SecretValue value={ep.grpcTarget} />
          </Field>
          <Field label="Başlık">
            <SecretValue value="x-izci-key=<anahtar>" />
          </Field>
          <p className="text-muted-foreground text-sm leading-relaxed">
            Bu değerler <code className="font-mono text-xs">OTEL_EXPORTER_OTLP_ENDPOINT</code> ve{" "}
            <code className="font-mono text-xs">OTEL_EXPORTER_OTLP_HEADERS</code> değişkenlerine yazılır.
            Ayrıntılar{" "}
            <Link
              to="/o/$org/docs/$"
              params={{ org: org.slug, _splat: "izleme" }}
              className="text-foreground underline underline-offset-4"
            >
              izleme rehberinde
            </Link>
            .
          </p>
        </SettingsSection>
      ) : null}
    </SettingsBody>
  );
}
