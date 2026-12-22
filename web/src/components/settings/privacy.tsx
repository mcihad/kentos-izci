import { create } from "@bufbuild/protobuf";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { Field } from "@kentos/components/common/field";
import { RecordList, RecordRow } from "@kentos/components/common/record-list";
import { Segmented } from "@kentos/components/common/segmented";
import { StatStrip } from "@kentos/components/common/stat-strip";
import { Button } from "@kentos/components/ui/button";
import { Checkbox } from "@kentos/components/ui/checkbox";
import { Input } from "@kentos/components/ui/input";
import { Label } from "@kentos/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { Link } from "@tanstack/react-router";
import { DownloadIcon, SearchIcon, Trash2Icon } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { SettingsBody, SettingsForm, SettingsSection } from "@/components/app/settings";
import { RelativeTime } from "@/components/common/relative-time";
import {
  type DataSubject,
  DataSubjectSchema,
  type FindSubjectDataResponse,
  PrivacyService,
} from "@/gen/izci/api/v1/privacy_pb";
import { ProjectService } from "@/gen/izci/api/v1/project_pb";
import { errorMessage, failWith } from "@/lib/errors";
import { formatNumber } from "@/lib/format";
import { useOrg } from "@/lib/org";

type Kind = "person" | "customer";

/** Organization tab: find, export and delete what izci keeps about a person or a customer (KVKK). */
export function PrivacyRequests() {
  const org = useOrg();
  const transport = useTransport();
  const projects = useQuery(ProjectService.method.listProjects, {}, { staleTime: 60_000 });
  const [kind, setKind] = useState<Kind>("person");
  const [email, setEmail] = useState("");
  const [userId, setUserId] = useState("");
  const [username, setUsername] = useState("");
  const [ip, setIp] = useState("");
  const [customer, setCustomer] = useState("");
  const [project, setProject] = useState("*");
  // The subject of the last search: export and delete act on what was shown.
  const [subject, setSubject] = useState<DataSubject>();
  const [found, setFound] = useState<FindSubjectDataResponse>();
  const [busy, setBusy] = useState<"find" | "export" | "delete">();
  const [progress, setProgress] = useState(0);
  const [confirming, setConfirming] = useState(false);

  const find = async (s: DataSubject) => {
    setBusy("find");
    try {
      const res = await transport.unary(
        PrivacyService.method.findSubjectData,
        undefined,
        undefined,
        undefined,
        {
          subject: s,
        },
      );
      setSubject(s);
      setFound(res.message);
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setBusy(undefined);
    }
  };

  const exportData = async () => {
    if (!subject) return;
    setBusy("export");
    setProgress(0);
    try {
      const events: unknown[] = [];
      let feedback: unknown[] = [];
      let pageToken = "";
      do {
        const res = await transport.unary(
          PrivacyService.method.exportSubjectData,
          undefined,
          undefined,
          undefined,
          {
            subject,
            pageSize: 500,
            pageToken,
          },
        );
        for (const e of res.message.eventsJson) events.push(JSON.parse(e));
        if (!pageToken) feedback = res.message.feedbackJson.map((f) => JSON.parse(f));
        pageToken = res.message.nextPageToken;
        setProgress(events.length);
      } while (pageToken);
      const file = {
        exported_at: new Date().toISOString(),
        organization: org.slug,
        subject: {
          email: subject.email || undefined,
          user_id: subject.userId || undefined,
          username: subject.username || undefined,
          ip_address: subject.ipAddress || undefined,
          customer: subject.customer || undefined,
          project: subject.project || undefined,
        },
        events,
        feedback,
      };
      const url = URL.createObjectURL(
        new Blob([JSON.stringify(file, null, 2)], { type: "application/json" }),
      );
      const a = document.createElement("a");
      a.href = url;
      a.download = `izci-kisisel-veri-${new Date().toISOString().slice(0, 10)}.json`;
      a.click();
      URL.revokeObjectURL(url);
      toast.success(`${formatNumber(events.length)} olay dışa aktarıldı`);
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setBusy(undefined);
    }
  };

  const deleteData = async () => {
    if (!subject) return;
    setBusy("delete");
    setProgress(0);
    try {
      let deleted = 0n;
      let requests = 0n;
      for (;;) {
        const res = await transport.unary(
          PrivacyService.method.deleteSubjectData,
          undefined,
          undefined,
          undefined,
          {
            subject,
          },
        );
        deleted += res.message.events;
        requests += res.message.requests;
        setProgress(Number(deleted + requests));
        if (res.message.done) break;
      }
      setConfirming(false);
      toast.success(
        requests > 0n
          ? `${formatNumber(deleted)} olay, ${formatNumber(requests)} istek ve bağlı veriler silindi`
          : `${formatNumber(deleted)} olay ve bağlı veriler silindi`,
      );
      await find(subject);
    } catch (err) {
      setBusy(undefined);
      // The confirmation dialog shows the failure.
      failWith(err);
    }
  };

  const person = kind === "person";
  const filled = person ? [email, userId, username, ip].some((v) => v.trim()) : customer.trim() !== "";

  return (
    <SettingsBody>
      <SettingsForm
        onSubmit={(e) => {
          e.preventDefault();
          const s = create(DataSubjectSchema, {
            project: project === "*" ? "" : project,
            ...(person
              ? {
                  email: email.trim(),
                  userId: userId.trim(),
                  username: username.trim(),
                  ipAddress: ip.trim(),
                }
              : { customer: customer.trim() }),
          });
          void find(s);
        }}
      >
        <SettingsSection
          title="Kişisel veri talepleri"
          description="KVKK ve GDPR kapsamındaki bilgi edinme ve silme taleplerinde bir kişinin ya da müşterinin İzci'deki olaylarını, eklerini ve geri bildirimlerini bulun, JSON olarak dışa aktarın ya da silin. Dışa aktarmalar ve silmeler denetim kaydına yazılır."
          columns={2}
        >
          <Segmented
            value={kind}
            onValueChange={setKind}
            label="Talep kimin için"
            options={[
              { value: "person", label: "Kişi" },
              { value: "customer", label: "Müşteri" },
            ]}
          />
          {person ? (
            <>
              <Field label="E-posta" htmlFor="dsr-email">
                <Input id="dsr-email" type="email" value={email} onChange={(e) => setEmail(e.target.value)} />
              </Field>
              <Field label="Kullanıcı adı" htmlFor="dsr-username">
                <Input id="dsr-username" value={username} onChange={(e) => setUsername(e.target.value)} />
              </Field>
              <Field label="Kullanıcı kimliği" htmlFor="dsr-id" hint="Uygulamanın gönderdiği user.id">
                <Input id="dsr-id" value={userId} onChange={(e) => setUserId(e.target.value)} />
              </Field>
              <Field label="IP adresi" htmlFor="dsr-ip" hint="Anonimleştirilmiş adresler .0 ile biter.">
                <Input
                  id="dsr-ip"
                  value={ip}
                  onChange={(e) => setIp(e.target.value)}
                  className="font-mono text-sm"
                />
              </Field>
              <p className="text-muted-foreground text-sm leading-relaxed">
                Kişiyi tanıtan bilgilerin hepsini yazın: bunlardan herhangi biri geçen olaylar kişiye sayılır.
                Bir IP adresi birden çok kişiye ait olabilir; yalnız gerekirse kullanın.
              </p>
            </>
          ) : (
            <Field
              label="Müşteri anahtarı"
              htmlFor="dsr-customer"
              span="full"
              hint="Olaylardaki customer.id, örneğin sivas-belediyesi. Müşterinin olayları, istekleri ve logları kapsanır."
            >
              <Input
                id="dsr-customer"
                value={customer}
                onChange={(e) => setCustomer(e.target.value)}
                className="font-mono text-sm"
              />
            </Field>
          )}
          <Field label="Proje" span="full" htmlFor="dsr-project">
            <Select value={project} onValueChange={setProject}>
              <SelectTrigger id="dsr-project" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="*">Bütün projeler</SelectItem>
                {projects.data?.projects.map((p) => (
                  <SelectItem key={p.id} value={p.slug}>
                    {p.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <div>
            <Button
              type="submit"
              disabled={!filled || (busy !== undefined && busy !== "find")}
              loading={busy === "find"}
              loadingText="Aranıyor…"
            >
              <SearchIcon className="size-4" />
              Verileri bul
            </Button>
          </div>
        </SettingsSection>
      </SettingsForm>

      {found && subject ? (
        <SettingsSection
          title="Bulunan veriler"
          description="Silmeden önce gerekiyorsa dışa aktarın; silinen veriler geri getirilemez."
        >
          <StatStrip
            stats={[
              { label: "Olay", value: formatNumber(found.events) },
              { label: "Hata", value: formatNumber(found.issues) },
              { label: "Ek", value: formatNumber(found.attachments) },
              { label: "Geri bildirim", value: formatNumber(found.feedback) },
              // Requests are only known for a customer.
              ...(subject?.customer ? [{ label: "İstek", value: formatNumber(found.requests) }] : []),
            ]}
          />
          {found.latest.length > 0 ? (
            <RecordList aria-label="Son olaylar">
              {found.latest.map((e) => (
                <RecordRow
                  key={e.id}
                  title={
                    <Link
                      to="/o/$org/issues/$issueId"
                      params={{ org: org.slug, issueId: e.issueShortId || e.id }}
                      search={{ event: e.id }}
                      className="hover:underline"
                    >
                      {e.title}
                    </Link>
                  }
                  description={
                    <>
                      <span className="font-mono text-xs">{e.issueShortId}</span>
                      {e.userLabel ? `, ${e.userLabel}` : ""}, <RelativeTime value={e.receivedAt} />
                    </>
                  }
                />
              ))}
            </RecordList>
          ) : null}
          {found.events > 0n || found.feedback > 0n || found.requests > 0n ? (
            <div className="flex flex-wrap gap-2">
              <Button
                variant="outline"
                disabled={busy !== undefined}
                loading={busy === "export"}
                loadingText={`Dışa aktarılıyor… ${formatNumber(progress)} olay`}
                onClick={() => void exportData()}
              >
                <DownloadIcon className="size-4" />
                JSON olarak dışa aktar
              </Button>
              <Button variant="destructive" disabled={busy !== undefined} onClick={() => setConfirming(true)}>
                <Trash2Icon className="size-4" />
                Verileri sil
              </Button>
            </div>
          ) : (
            <p className="text-muted-foreground text-sm">Bu bilgilerle eşleşen bir kayıt yok.</p>
          )}
        </SettingsSection>
      ) : null}

      {found ? (
        <DeleteSubjectDialog
          found={found}
          open={confirming}
          onOpenChange={(v) => busy !== "delete" && setConfirming(v)}
          progress={progress}
          onConfirm={deleteData}
        />
      ) : null}
    </SettingsBody>
  );
}

function DeleteSubjectDialog({
  found,
  open,
  onOpenChange,
  progress,
  onConfirm,
}: {
  found: FindSubjectDataResponse;
  open: boolean;
  onOpenChange: (v: boolean) => void;
  progress: number;
  onConfirm: () => Promise<void>;
}) {
  const [sure, setSure] = useState(false);
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(v) => {
        onOpenChange(v);
        if (!v) setSure(false);
      }}
      tone="danger"
      icon={Trash2Icon}
      title="Veriler kalıcı olarak silinsin mi?"
      description={
        <>
          {formatNumber(found.events)} olay, ekleri ve {formatNumber(found.feedback)} geri bildirim silinir;
          hatalardaki etkilenen kullanıcı ve etiket kayıtları da kaldırılır.
          {found.requests > 0n
            ? ` Müşterinin ${formatNumber(found.requests)} isteği, bu isteklerin adımları ve loglar da silinir.`
            : ""}{" "}
          Hatalar ve sayaçları kalır. Bu işlem geri alınamaz.
        </>
      }
      confirmLabel="Kalıcı olarak sil"
      pendingLabel={`Siliniyor… ${formatNumber(progress)} kayıt`}
      confirmDisabled={!sure}
      onConfirm={onConfirm}
    >
      <div className="flex items-start gap-2.5">
        <Checkbox
          id="dsr-sure"
          checked={sure}
          onCheckedChange={(v) => setSure(v === true)}
          className="mt-0.5"
        />
        <Label htmlFor="dsr-sure" className="font-normal text-sm leading-relaxed">
          Silmeden önce gerekiyorsa verileri dışa aktardım; silinen veriler geri getirilemez.
        </Label>
      </div>
    </ConfirmDialog>
  );
}
