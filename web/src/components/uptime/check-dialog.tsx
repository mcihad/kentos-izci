import { useMutation, useQuery } from "@connectrpc/connect-query";
import { Field, FormError } from "@kentos/components/common/field";
import { cn } from "@kentos/components/lib/utils";
import { Button } from "@kentos/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@kentos/components/ui/collapsible";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@kentos/components/ui/dialog";
import { Input } from "@kentos/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { ChevronRightIcon } from "lucide-react";
import { useState } from "react";
import { FieldRow } from "@/components/app/field-row";
import { ProjectService } from "@/gen/izci/api/v1/project_pb";
import { type UptimeCheck, UptimeMethod, UptimeService } from "@/gen/izci/api/v1/uptime_pb";
import { errorField, errorMessage } from "@/lib/errors";
import { intervalLabel, intervals } from "@/lib/uptime";

type Form = {
  project: string;
  name: string;
  url: string;
  interval: string;
  threshold: string;
  method: UptimeMethod;
  status: string;
  text: string;
  timeout: string;
  environment: string;
};

function initial(c: UptimeCheck | undefined, project: string): Form {
  return {
    project: c?.project?.slug ?? project,
    name: c?.name ?? "",
    url: c?.url ?? "",
    interval: String(c?.intervalSeconds ?? 60),
    threshold: String(c?.failureThreshold ?? 3),
    method: c?.method || UptimeMethod.GET,
    status: c?.expectedStatus ?? "200-299",
    text: c?.expectedText ?? "",
    timeout: String(c?.timeoutSeconds ?? 10),
    environment: c?.environment ?? "production",
  };
}

const whole = (s: string) => {
  const n = Number(s);
  return Number.isInteger(n) && n > 0 ? n : 0;
};

/** What is wrong with a field, in words the server does not know. */
function fieldMessage(error: unknown, field: string): string | undefined {
  if (!error || errorField(error) !== field) return undefined;
  switch (field) {
    case "url":
      return error instanceof Error && error.message.includes("UPTIME_ALLOWED_NETWORKS")
        ? "Adres özel bir ağda. Sunucu yöneticisi bu ağı UPTIME_ALLOWED_NETWORKS ayarıyla açabilir."
        : "http:// ya da https:// ile başlayan tam bir adres girin. Adreste kullanıcı adı ve parola olamaz.";
    case "expected_status":
      return "100 ile 599 arasında kodlar ya da aralıklar girin. Örnek: 200-299,401";
    case "expected_text":
      return "Metin aramak için yöntem GET olmalı.";
    default:
      return errorMessage(error);
  }
}

const own = ["url", "expected_status", "expected_text"];

/** Adds an address to check (check undefined) or edits one. */
export function CheckDialog({
  open,
  onOpenChange,
  check,
  defaultProject = "",
  onSaved,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  check?: UptimeCheck;
  defaultProject?: string;
  onSaved: (c: UptimeCheck) => void;
}) {
  const projects = useQuery(ProjectService.method.listProjects, {}, { enabled: open && !check });
  const [form, setForm] = useState(() => initial(check, defaultProject));
  const [more, setMore] = useState(false);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setForm((f) => ({ ...f, [k]: v }));
  // A field that was refused must not stay hidden.
  const reveal = (err: unknown) => {
    if (["expected_status", "expected_text"].includes(errorField(err))) setMore(true);
  };
  const createMutation = useMutation(UptimeService.method.createUptimeCheck, {
    onSuccess: (res) => res.check && onSaved(res.check),
    onError: reveal,
  });
  const updateMutation = useMutation(UptimeService.method.updateUptimeCheck, {
    onSuccess: (res) => res.check && onSaved(res.check),
    onError: reveal,
  });
  const pending = createMutation.isPending || updateMutation.isPending;
  const error = createMutation.error ?? updateMutation.error;
  const projectList = projects.data?.projects ?? [];
  const project = form.project || projectList[0]?.slug || "";
  const intervalList = intervals.some((i) => String(i.value) === form.interval)
    ? intervals
    : [{ value: Number(form.interval), label: intervalLabel(Number(form.interval)) }, ...intervals];

  const submit = () => {
    // The scheme is what people leave out most often.
    const typed = form.url.trim();
    const url =
      /^[a-z][a-z0-9+.-]*:/i.test(typed) && !/^[^/]+:\d+(\/|$)/.test(typed) ? typed : `https://${typed}`;
    const settings = {
      name: form.name.trim(),
      url,
      method: form.method,
      expectedStatus: form.status.trim(),
      expectedText: form.text.trim(),
      environment: form.environment.trim(),
      intervalSeconds: whole(form.interval) || 60,
      timeoutSeconds: whole(form.timeout) || 10,
      failureThreshold: whole(form.threshold) || 3,
    };
    if (check) updateMutation.mutate({ id: check.id, ...settings });
    else createMutation.mutate({ project, ...settings });
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        if (v) {
          setForm(initial(check, defaultProject));
          setMore(false);
        }
        createMutation.reset();
        updateMutation.reset();
        onOpenChange(v);
      }}
    >
      <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{check ? "Denetimi düzenle" : "Adres ekle"}</DialogTitle>
          <DialogDescription>
            İzci adrese düzenli olarak istek atar. Yanıt alamazsa projede bir hata kaydı açar, adres düzelince
            kaydı kapatır; ikisini de uyarı kurallarınız bildirir.
          </DialogDescription>
        </DialogHeader>
        <form
          className="grid gap-(--form-gap)"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          {check ? null : (
            <Field label="Proje" htmlFor="uptime-project">
              <Select value={project} onValueChange={(v) => set("project", v)}>
                <SelectTrigger id="uptime-project" className="w-full">
                  <SelectValue placeholder="Proje seçin" />
                </SelectTrigger>
                <SelectContent>
                  {projectList.map((p) => (
                    <SelectItem key={p.id} value={p.slug}>
                      {p.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          )}
          <Field label="Ad" htmlFor="uptime-name">
            <Input
              id="uptime-name"
              required
              maxLength={100}
              placeholder="Vatandaş portalı"
              value={form.name}
              onChange={(e) => set("name", e.target.value)}
            />
          </Field>
          <Field
            label="Adres"
            htmlFor="uptime-url"
            error={fieldMessage(error, "url")}
            hint="Uygulamanın veritabanına da bakan bir sağlık adresi (ör. /health), ana sayfadan daha çok şey söyler."
          >
            <Input
              id="uptime-url"
              required
              maxLength={2000}
              inputMode="url"
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
              placeholder="https://portal.example.com/health"
              value={form.url}
              onChange={(e) => set("url", e.target.value)}
            />
          </Field>
          <FieldRow>
            <Field label="Sıklık" htmlFor="uptime-interval" hint="Kesintide her dakika denetlenir.">
              <Select value={form.interval} onValueChange={(v) => set("interval", v)}>
                <SelectTrigger id="uptime-interval" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {intervalList.map((i) => (
                    <SelectItem key={i.value} value={String(i.value)}>
                      {i.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field label="Kesinti eşiği" htmlFor="uptime-threshold" hint="Art arda kaç hata kesinti sayılır.">
              <Input
                id="uptime-threshold"
                type="number"
                min={1}
                max={10}
                inputMode="numeric"
                value={form.threshold}
                onChange={(e) => set("threshold", e.target.value)}
              />
            </Field>
          </FieldRow>
          <Collapsible open={more} onOpenChange={setMore}>
            <CollapsibleTrigger asChild>
              <Button type="button" variant="ghost" size="sm" className="-ml-2.5">
                <ChevronRightIcon className={cn("transition-transform", more && "rotate-90")} />
                Yanıt ayarları
              </Button>
            </CollapsibleTrigger>
            <CollapsibleContent className="grid gap-(--form-gap) pt-3">
              <FieldRow>
                <Field
                  label="Beklenen durum kodları"
                  htmlFor="uptime-status"
                  error={fieldMessage(error, "expected_status")}
                  hint="Kod ya da aralık, virgülle ayırın."
                >
                  <Input
                    id="uptime-status"
                    className="font-mono"
                    placeholder="200-299"
                    value={form.status}
                    onChange={(e) => set("status", e.target.value)}
                  />
                </Field>
                <Field label="Yöntem" htmlFor="uptime-method" hint="HEAD sayfayı indirmez.">
                  <Select
                    value={String(form.method)}
                    onValueChange={(v) => set("method", Number(v) as UptimeMethod)}
                  >
                    <SelectTrigger id="uptime-method" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value={String(UptimeMethod.GET)}>GET</SelectItem>
                      <SelectItem value={String(UptimeMethod.HEAD)}>HEAD</SelectItem>
                    </SelectContent>
                  </Select>
                </Field>
              </FieldRow>
              <Field
                label="Sayfada aranacak metin"
                htmlFor="uptime-text"
                error={fieldMessage(error, "expected_text")}
                hint="İsteğe bağlı. Hata sayfasını da 200 ile döndüren uygulamalarda işe yarar."
              >
                <Input
                  id="uptime-text"
                  maxLength={200}
                  value={form.text}
                  onChange={(e) => set("text", e.target.value)}
                />
              </Field>
              <FieldRow>
                <Field label="Zaman sınırı (sn)" htmlFor="uptime-timeout" hint="En çok 30 saniye.">
                  <Input
                    id="uptime-timeout"
                    type="number"
                    min={1}
                    max={30}
                    inputMode="numeric"
                    value={form.timeout}
                    onChange={(e) => set("timeout", e.target.value)}
                  />
                </Field>
                <Field label="Ortam" htmlFor="uptime-environment" hint="Uyarı kuralları buna göre süzer.">
                  <Input
                    id="uptime-environment"
                    maxLength={64}
                    value={form.environment}
                    onChange={(e) => set("environment", e.target.value)}
                  />
                </Field>
              </FieldRow>
            </CollapsibleContent>
          </Collapsible>
          <FormError message={error && !own.includes(errorField(error)) ? errorMessage(error) : undefined} />
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              Vazgeç
            </Button>
            <Button
              type="submit"
              loading={pending}
              loadingText="Kaydediliyor…"
              disabled={!form.name.trim() || !form.url.trim() || (!check && !project)}
            >
              {check ? "Kaydet" : "Adresi ekle"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
