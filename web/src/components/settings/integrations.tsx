import { createConnectQueryKey, useMutation, useQuery } from "@connectrpc/connect-query";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { Field, FormError } from "@kentos/components/common/field";
import { PasswordInput } from "@kentos/components/common/input-group";
import { RecordList, RecordRow } from "@kentos/components/common/record-list";
import { UserAvatar } from "@kentos/components/common/user-avatar";
import { cn } from "@kentos/components/lib/utils";
import { Alert, AlertDescription } from "@kentos/components/ui/alert";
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
import { useNavigate } from "@tanstack/react-router";
import { CircleAlertIcon, ExternalLinkIcon, KeyRoundIcon, PlugIcon, UnplugIcon } from "lucide-react";
import { useEffect, useState } from "react";
import { toast } from "sonner";
import { SettingsBody, SettingsSection } from "@/components/app/settings";
import { GitHubMark } from "@/components/brand/github-mark";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState, ErrorState } from "@/components/common/states";
import { ToneBadge } from "@/components/issue/badges";
import { type Integration, IntegrationAuth, IntegrationService } from "@/gen/izci/api/v1/integration_pb";
import { ProjectService } from "@/gen/izci/api/v1/project_pb";
import { errorField, errorMessage, failWith } from "@/lib/errors";
import { useOrg } from "@/lib/org";
import { canAdmin } from "@/lib/session";

/** Messages for the result GitHub's installation callback reports. */
const installResults: Record<string, { ok: boolean; text: string }> = {
  connected: { ok: true, text: "GitHub App bağlandı." },
  requested: {
    ok: true,
    text: "Kurulum isteği gönderildi; GitHub organizasyon sahibi onaylayınca yeniden bağlayın.",
  },
  denied: {
    ok: false,
    text: "Kurulum doğrulanamadı: GitHub'da giriş yaptığınız hesap bu kuruluma erişemiyor.",
  },
  taken: { ok: false, text: "Bu GitHub App kurulumu başka bir organizasyona bağlı." },
  session: { ok: false, text: "Kurulumu başlatan oturum bulunamadı. Aynı tarayıcıdan yeniden deneyin." },
  forbidden: { ok: false, text: "GitHub bağlamak için organizasyonda yönetici olmalısınız." },
  oauth: {
    ok: false,
    text: "GitHub kullanıcı doğrulaması gelmedi. App ayarlarında kurulum sırasında yetkilendirmeyi açın.",
  },
  invalid: { ok: false, text: "Kurulum bağlantısının süresi dolmuş. Yeniden başlatın." },
  error: { ok: false, text: "Kurulum kaydedilemedi. Yeniden deneyin." },
};

function useInvalidateIntegrations() {
  const org = useOrg();
  const qc = useQueryClient();
  return () =>
    Promise.all(
      [IntegrationService, ProjectService].map((schema) =>
        qc.invalidateQueries({
          queryKey: createConnectQueryKey({ schema, transport: org.transport, cardinality: undefined }),
        }),
      ),
    );
}

/** GitHub connections of the organization. */
export function Integrations({ result }: { result?: string }) {
  const org = useOrg();
  const admin = canAdmin(org.role);
  const navigate = useNavigate();
  const list = useQuery(IntegrationService.method.listIntegrations, {});
  const status = useQuery(IntegrationService.method.getGitHubStatus, {});
  const [connecting, setConnecting] = useState(false);
  const invalidate = useInvalidateIntegrations();
  const install = useMutation(IntegrationService.method.startGitHubAppInstallation, {
    onSuccess: (res) => {
      window.location.assign(res.installUrl);
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  // The installation callback redirects here with ?github=<result>.
  useEffect(() => {
    if (!result) return;
    const r = installResults[result] ?? installResults.error;
    if (r) (r.ok ? toast.success : toast.error)(r.text, { duration: 8000 });
    void invalidate();
    void navigate({
      to: ".",
      search: (p: Record<string, unknown>) => ({ ...p, github: undefined }),
      replace: true,
    });
  }, [result, navigate, invalidate]);

  const items = list.data?.integrations ?? [];
  return (
    <SettingsBody>
      <SettingsSection
        title="GitHub"
        description="İzci, bağlı GitHub hesapları üzerinden depoları okur; yapay zekânın önerdiği düzeltmeleri dal ve çekme isteği olarak gönderir. Erişim anahtarları şifrelenerek saklanır."
        actions={
          admin ? (
            <div className="flex flex-wrap gap-2">
              {status.data?.appConfigured ? (
                <Button size="sm" loading={install.isPending} onClick={() => install.mutate({})}>
                  <GitHubMark className="size-4" />
                  GitHub App'i kur
                </Button>
              ) : null}
              <Button
                variant={status.data?.appConfigured ? "outline" : "default"}
                size="sm"
                onClick={() => setConnecting(true)}
              >
                <KeyRoundIcon className="size-4" />
                Erişim anahtarı ekle
              </Button>
            </div>
          ) : null
        }
      >
        {list.isPending ? (
          <Skeleton className="h-32 w-full" />
        ) : list.error ? (
          <ErrorState error={list.error} onRetry={() => void list.refetch()} />
        ) : items.length === 0 ? (
          <EmptyState icon={PlugIcon} title="Bağlı GitHub hesabı yok" className="rounded-lg border">
            Depoları yapay zekâya açmak ve düzeltmeleri çekme isteği olarak göndermek için bir hesap bağlayın.
            {status.data?.appConfigured
              ? ""
              : " Sunucuda GitHub App yapılandırılmadığı için erişim anahtarı kullanılır."}
          </EmptyState>
        ) : (
          <RecordList aria-label="GitHub hesapları">
            {items.map((i) => (
              <IntegrationRow key={i.id} integration={i} admin={admin} onChanged={() => void invalidate()} />
            ))}
          </RecordList>
        )}
      </SettingsSection>

      <ConnectTokenDialog open={connecting} onOpenChange={setConnecting} onDone={() => void invalidate()} />
    </SettingsBody>
  );
}

function IntegrationRow({
  integration: i,
  admin,
  onChanged,
}: {
  integration: Integration;
  admin: boolean;
  onChanged: () => void;
}) {
  const [confirm, setConfirm] = useState(false);
  const remove = useMutation(IntegrationService.method.deleteIntegration, {
    onSuccess: () => {
      toast.success("GitHub bağlantısı kaldırıldı");
      setConfirm(false);
      onChanged();
    },
  });
  const app = i.auth === IntegrationAuth.APP;
  return (
    <>
      <RecordRow
        leading={<UserAvatar name={i.accountLogin || i.name} src={i.accountAvatarUrl} />}
        title={i.accountLogin || i.name}
        badge={<ToneBadge tone="neutral">{app ? "GitHub App" : "Erişim anahtarı"}</ToneBadge>}
        description={
          <>
            {i.name}
            {i.createdBy ? `, ${i.createdBy.name || i.createdBy.email}` : ""},{" "}
            <RelativeTime value={i.createdAt} /> bağlandı
          </>
        }
        actions={
          admin ? (
            <>
              {app ? (
                <Button variant="ghost" size="sm" asChild>
                  <a
                    href={`https://github.com/settings/installations/${i.installationId}`}
                    target="_blank"
                    rel="noreferrer"
                  >
                    Ayarlar
                    <ExternalLinkIcon className="size-3.5" />
                  </a>
                </Button>
              ) : null}
              <Button variant="ghost" size="sm" className="text-destructive" onClick={() => setConfirm(true)}>
                Kaldır
              </Button>
            </>
          ) : null
        }
      >
        {!i.healthy ? (
          <Alert variant="destructive">
            <CircleAlertIcon />
            <AlertDescription>
              GitHub kimlik bilgilerini reddetti{i.statusMessage ? `: ${i.statusMessage}` : ""}
            </AlertDescription>
          </Alert>
        ) : null}
      </RecordRow>
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        tone="danger"
        icon={UnplugIcon}
        title="Bağlantı kaldırılsın mı?"
        description={`${i.accountLogin} bağlantısını kullanan projeler kaynak bağlantılarını korur, ancak yapay zekâ bu depoları okuyamaz ve düzeltme gönderemez.`}
        confirmLabel="Bağlantıyı kaldır"
        pendingLabel="Kaldırılıyor…"
        onConfirm={() => remove.mutateAsync({ id: i.id }).catch(failWith)}
      />
    </>
  );
}

function ConnectTokenDialog({
  open,
  onOpenChange,
  onDone,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
}) {
  const [name, setName] = useState("");
  const [token, setToken] = useState("");
  const connect = useMutation(IntegrationService.method.connectGitHubToken, {
    onSuccess: (res) => {
      toast.success(`${res.integration?.accountLogin ?? "GitHub"} hesabı bağlandı`);
      setName("");
      setToken("");
      onOpenChange(false);
      onDone();
    },
  });
  const tokenError =
    connect.error && errorField(connect.error) === "token" ? errorMessage(connect.error) : undefined;
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <form
          className="grid gap-5"
          onSubmit={(e) => {
            e.preventDefault();
            connect.mutate({ name: name.trim(), token: token.trim() });
          }}
        >
          <DialogHeader>
            <DialogTitle>GitHub erişim anahtarı ekle</DialogTitle>
            <DialogDescription>
              GitHub'da{" "}
              <a
                href="https://github.com/settings/personal-access-tokens/new"
                target="_blank"
                rel="noreferrer"
                className="text-link hover:underline"
              >
                ince ayarlı bir erişim anahtarı
              </a>{" "}
              oluşturun. İzci'nin kullanacağı depoları seçip şu izinleri verin: Contents ve Pull requests için
              okuma ve yazma, Metadata için okuma.
            </DialogDescription>
          </DialogHeader>
          <Field label="Ad" htmlFor="gh-name" hint="Bağlantıyı listede tanımak için, örneğin “KentOS botu”.">
            <Input
              id="gh-name"
              required
              maxLength={100}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Erişim anahtarı" htmlFor="gh-token" error={tokenError}>
            <PasswordInput
              id="gh-token"
              showLabel="Anahtarı göster"
              hideLabel="Anahtarı gizle"
              required
              autoComplete="off"
              spellCheck={false}
              value={token}
              onChange={(e) => setToken(e.target.value)}
              placeholder="github_pat_…"
              className={cn("font-mono text-sm")}
            />
          </Field>
          <FormError message={connect.error && !tokenError ? errorMessage(connect.error) : undefined} />
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              Vazgeç
            </Button>
            <Button type="submit" loading={connect.isPending} loadingText="Doğrulanıyor…">
              Doğrula ve bağla
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
