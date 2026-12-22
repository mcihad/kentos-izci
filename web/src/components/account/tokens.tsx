import { create } from "@bufbuild/protobuf";
import { DurationSchema } from "@bufbuild/protobuf/wkt";
import { createConnectQueryKey, useMutation, useQuery } from "@connectrpc/connect-query";
import { CodeBlock } from "@kentos/components/common/code-block";
import { SecretValue } from "@kentos/components/common/copy-button";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { Field, FormError } from "@kentos/components/common/field";
import { RecordList, RecordRow } from "@kentos/components/common/record-list";
import { Badge } from "@kentos/components/ui/badge";
import { Button } from "@kentos/components/ui/button";
import { Checkbox } from "@kentos/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@kentos/components/ui/dialog";
import { Input } from "@kentos/components/ui/input";
import { Label } from "@kentos/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { useQueryClient } from "@tanstack/react-query";
import { KeyRoundIcon, PlusIcon } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { SettingsBody, SettingsSection } from "@/components/app/settings";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState } from "@/components/common/states";
import {
  type AccessToken,
  type CreateAccessTokenResponse,
  TokenScope,
  UserService,
} from "@/gen/izci/api/v1/user_pb";
import { baseTransport } from "@/lib/api";
import { errorMessage, failWith } from "@/lib/errors";
import { useOrg } from "@/lib/org";
import { useSensitiveMutation } from "@/lib/reauth";
import { useSession } from "@/lib/session";

const scopeLabels: Record<TokenScope, string> = {
  [TokenScope.UNSPECIFIED]: "",
  [TokenScope.READ]: "Okuma",
  [TokenScope.WRITE]: "Yazma",
  [TokenScope.AI]: "Yapay zekâ",
};

const expiries = [
  { value: "30", label: "30 gün" },
  { value: "90", label: "90 gün" },
  { value: "365", label: "1 yıl" },
  { value: "0", label: "Süresiz" },
];

/** Lifetimes an organization accepts (token_max_days, 0 = no limit). */
function expiryOptions(limit: number) {
  if (limit <= 0) return expiries;
  const out = expiries.filter((e) => e.value !== "0" && Number(e.value) < limit);
  if (limit <= 365) {
    out.push({
      value: String(limit),
      label: expiries.find((e) => e.value === String(limit))?.label ?? `${limit} gün`,
    });
  }
  return out;
}

export function Tokens() {
  const qc = useQueryClient();
  const list = useQuery(UserService.method.listAccessTokens, {}, { transport: baseTransport });
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState<AccessToken>();
  const revoke = useMutation(UserService.method.revokeAccessToken, {
    transport: baseTransport,
    onSuccess: () => {
      toast.success("Erişim anahtarı iptal edildi");
      void qc.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: UserService.method.listAccessTokens,
          transport: baseTransport,
          cardinality: "finite",
        }),
      });
    },
  });
  return (
    <SettingsBody>
      <SettingsSection
        title="Kişisel erişim anahtarları"
        description="MCP istemcileri (Claude Code, opencode, Cursor), betikler ve API için. Anahtar sizin yetkilerinizle çalışır."
        actions={
          <Button size="sm" onClick={() => setCreating(true)}>
            <PlusIcon className="size-4" />
            Anahtar oluştur
          </Button>
        }
      >
        {!list.data ? (
          <Skeleton className="h-32 w-full" />
        ) : list.data.tokens.length === 0 ? (
          <EmptyState icon={KeyRoundIcon} title="Henüz erişim anahtarınız yok" className="rounded-lg border">
            Bir yapay zekâ istemcisini ya da betiği İzci'ye bağlamak için anahtar oluşturun.
          </EmptyState>
        ) : (
          <RecordList aria-label="Kişisel erişim anahtarları">
            {list.data.tokens.map((t) => (
              <RecordRow
                key={t.id}
                title={t.name}
                badge={t.scopes.map((s) => (
                  <Badge key={s} variant="secondary">
                    {scopeLabels[s]}
                  </Badge>
                ))}
                description={
                  <>
                    <span className="font-mono text-xs">{t.prefix}…</span>,{" "}
                    {t.organization?.name ?? "tüm organizasyonlar"},{" "}
                    {t.lastUsedAt ? (
                      <>
                        son kullanım <RelativeTime value={t.lastUsedAt} />
                        {t.lastUsedIp ? ` (${t.lastUsedIp})` : null}
                      </>
                    ) : (
                      "hiç kullanılmadı"
                    )}
                    {t.expiresAt ? (
                      <>
                        , <RelativeTime value={t.expiresAt} upcoming /> sona eriyor
                      </>
                    ) : null}
                  </>
                }
                actions={
                  <Button
                    variant="ghost"
                    size="sm"
                    className="text-destructive"
                    onClick={() => setRevoking(t)}
                  >
                    İptal et
                  </Button>
                }
              />
            ))}
          </RecordList>
        )}
      </SettingsSection>
      <ConfirmDialog
        open={!!revoking}
        onOpenChange={(v) => !v && setRevoking(undefined)}
        tone="danger"
        icon={KeyRoundIcon}
        title={`“${revoking?.name ?? ""}” anahtarı iptal edilsin mi?`}
        description="Bu anahtarı kullanan istemciler ve betikler hemen erişimi kaybeder. Bu işlem geri alınamaz."
        confirmLabel="Anahtarı iptal et"
        pendingLabel="İptal ediliyor…"
        onConfirm={() => (revoking ? revoke.mutateAsync({ id: revoking.id }).catch(failWith) : undefined)}
      />
      <CreateTokenDialog open={creating} onOpenChange={setCreating} />
    </SettingsBody>
  );
}

function CreateTokenDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (v: boolean) => void }) {
  const org = useOrg();
  const session = useSession();
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [orgSlug, setOrgSlug] = useState(org.slug);
  const [write, setWrite] = useState(false);
  const [ai, setAi] = useState(false);
  const [expiry, setExpiry] = useState("90");
  // The chosen organization may limit how long tokens live.
  const limit = session?.memberships.find((m) => m.organization?.slug === orgSlug)?.tokenMaxDays ?? 0;
  const options = expiryOptions(limit);
  const chosen = options.some((o) => o.value === expiry) ? expiry : (options.at(-1)?.value ?? "30");
  const [created, setCreated] = useState<CreateAccessTokenResponse>();
  const createToken = useSensitiveMutation(UserService.method.createAccessToken, {
    transport: baseTransport,
    onSuccess: (res) => {
      setCreated(res);
      void qc.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: UserService.method.listAccessTokens,
          transport: baseTransport,
          cardinality: "finite",
        }),
      });
    },
  });
  const close = (v: boolean) => {
    onOpenChange(v);
    if (!v) {
      setCreated(undefined);
      setName("");
      createToken.reset();
    }
  };
  const mcpUrl = `${window.location.origin}/mcp`;
  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent className="sm:max-w-xl">
        {created ? (
          <>
            <DialogHeader>
              <DialogTitle>Erişim anahtarı oluşturuldu</DialogTitle>
              <DialogDescription>
                Anahtar yalnızca şimdi gösterilir. MCP istemcinize eklemek için komutu kullanabilirsiniz.
              </DialogDescription>
            </DialogHeader>
            <div className="grid gap-(--form-gap)">
              <SecretValue value={created.secret} />
              <div className="grid gap-1.5">
                <p className="font-medium text-sm">Claude Code</p>
                <CodeBlock
                  language="bash"
                  lineNumbers={false}
                  code={`claude mcp add --transport http izci ${mcpUrl} \\\n  --header "Authorization: Bearer ${created.secret}"`}
                />
              </div>
              <div className="grid gap-1.5">
                <p className="font-medium text-sm">opencode</p>
                <CodeBlock
                  filename="opencode.json"
                  code={JSON.stringify(
                    {
                      mcp: {
                        izci: {
                          type: "remote",
                          url: mcpUrl,
                          headers: { Authorization: `Bearer ${created.secret}` },
                        },
                      },
                    },
                    null,
                    2,
                  )}
                />
              </div>
              <div className="grid gap-1.5">
                <p className="font-medium text-sm">Cursor</p>
                <CodeBlock
                  filename=".cursor/mcp.json"
                  code={JSON.stringify(
                    {
                      mcpServers: {
                        izci: { url: mcpUrl, headers: { Authorization: `Bearer ${created.secret}` } },
                      },
                    },
                    null,
                    2,
                  )}
                />
              </div>
              <div className="grid gap-1.5">
                <p className="font-medium text-sm">Yerel süreç olarak (stdio)</p>
                <CodeBlock
                  language="bash"
                  lineNumbers={false}
                  code={`IZCI_TOKEN=${created.secret} izci mcp --url ${window.location.origin}`}
                />
              </div>
            </div>
            <DialogFooter>
              <Button onClick={() => close(false)}>Kaydettim, kapat</Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>Yeni erişim anahtarı</DialogTitle>
              <DialogDescription>Anahtara yalnızca ihtiyaç duyduğu yetkileri verin.</DialogDescription>
            </DialogHeader>
            <form
              className="grid gap-(--form-gap)"
              onSubmit={(e) => {
                e.preventDefault();
                const scopes = [TokenScope.READ];
                if (write) scopes.push(TokenScope.WRITE);
                if (ai) scopes.push(TokenScope.AI);
                const days = Number(chosen);
                createToken.mutate({
                  name,
                  organization: orgSlug,
                  scopes,
                  expiresIn:
                    days > 0 ? create(DurationSchema, { seconds: BigInt(days * 86_400) }) : undefined,
                });
              }}
            >
              <Field label="Ad" htmlFor="tok-name" hint="Örneğin: Claude Code, dizüstü">
                <Input
                  id="tok-name"
                  required
                  autoFocus
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </Field>
              <Field label="Organizasyon" htmlFor="tok-org">
                <Select value={orgSlug} onValueChange={setOrgSlug}>
                  <SelectTrigger id="tok-org" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {session?.memberships.map((m) => (
                      <SelectItem key={m.organization?.id} value={m.organization?.slug ?? ""}>
                        {m.organization?.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
              <fieldset className="grid gap-2">
                <legend className="mb-1 font-medium text-sm">Yetkiler</legend>
                <div className="flex items-center gap-2">
                  <Checkbox id="tok-read" checked disabled />
                  <Label htmlFor="tok-read" className="font-normal text-sm">
                    Okuma: hataları, olayları ve müşterileri görme
                  </Label>
                </div>
                <div className="flex items-center gap-2">
                  <Checkbox id="tok-write" checked={write} onCheckedChange={(v) => setWrite(v === true)} />
                  <Label htmlFor="tok-write" className="font-normal text-sm">
                    Yazma: hataları çözme, atama, yorum
                  </Label>
                </div>
                <div className="flex items-center gap-2">
                  <Checkbox id="tok-ai" checked={ai} onCheckedChange={(v) => setAi(v === true)} />
                  <Label htmlFor="tok-ai" className="font-normal text-sm">
                    Yapay zekâ: analiz başlatma ve çekme isteği açma
                  </Label>
                </div>
              </fieldset>
              <Field
                label="Geçerlilik"
                htmlFor="tok-exp"
                hint={
                  limit > 0
                    ? `Bu organizasyon erişim anahtarlarına en çok ${limit} gün izin veriyor.`
                    : undefined
                }
              >
                <Select value={chosen} onValueChange={setExpiry}>
                  <SelectTrigger id="tok-exp" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {options.map((e) => (
                      <SelectItem key={e.value} value={e.value}>
                        {e.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
              <FormError message={createToken.error ? errorMessage(createToken.error) : undefined} />
              <DialogFooter>
                <Button type="button" variant="ghost" onClick={() => close(false)}>
                  Vazgeç
                </Button>
                <Button type="submit" loading={createToken.isPending} loadingText="Oluşturuluyor…">
                  Anahtarı oluştur
                </Button>
              </DialogFooter>
            </form>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
