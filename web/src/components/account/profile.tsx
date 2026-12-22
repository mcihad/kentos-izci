import { useMutation, useQuery } from "@connectrpc/connect-query";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { Field, FormError } from "@kentos/components/common/field";
import { PasswordInput } from "@kentos/components/common/input-group";
import { RecordList, RecordRow } from "@kentos/components/common/record-list";
import { Badge } from "@kentos/components/ui/badge";
import { Button } from "@kentos/components/ui/button";
import { Input } from "@kentos/components/ui/input";
import { useQueryClient } from "@tanstack/react-query";
import { KeyRoundIcon, Trash2Icon } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { DangerSection, SettingsBody, SettingsForm, SettingsSection } from "@/components/app/settings";
import { AuthService } from "@/gen/izci/api/v1/auth_pb";
import { UserService } from "@/gen/izci/api/v1/user_pb";
import { baseTransport } from "@/lib/api";
import { errorField, errorMessage, failWith } from "@/lib/errors";
import { useOrg } from "@/lib/org";
import { recentlyAuthenticated, requestReauth, useSensitiveMutation } from "@/lib/reauth";
import { sessionQuery, useSession } from "@/lib/session";

export function Profile() {
  const user = useSession()?.user;
  const qc = useQueryClient();
  const [name, setName] = useState(user?.name ?? "");
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const profile = useMutation(UserService.method.updateProfile, {
    transport: baseTransport,
    onSuccess: () => {
      toast.success("Profil kaydedildi");
      void qc.invalidateQueries({ queryKey: sessionQuery.queryKey });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const password = useMutation(AuthService.method.changePassword, {
    transport: baseTransport,
    onSuccess: () => {
      toast.success("Parolanız değiştirildi. Diğer cihazlardaki oturumlar kapatıldı.");
      setCurrent("");
      setNext("");
    },
  });
  if (!user) return null;
  return (
    <SettingsBody>
      <SettingsForm
        onSubmit={(e) => {
          e.preventDefault();
          profile.mutate({ name });
        }}
      >
        <SettingsSection
          title="Profil"
          description="Adınız yorumlarda, atamalarda ve denetim kaydında görünür."
          columns={2}
        >
          <Field label="Ad soyad" htmlFor="me-name">
            <Input id="me-name" required value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="E-posta">
            <Input value={user.email} disabled />
          </Field>
          <div>
            <Button
              type="submit"
              disabled={name.trim() === user.name}
              loading={profile.isPending}
              loadingText="Kaydediliyor…"
            >
              Kaydet
            </Button>
          </div>
        </SettingsSection>
      </SettingsForm>
      <SignInMethods linked={user.linkedProviders} />
      {user.hasPassword ? (
        <SettingsForm
          onSubmit={(e) => {
            e.preventDefault();
            password.mutate({ currentPassword: current, newPassword: next });
          }}
        >
          <SettingsSection
            title="Parola"
            description="Değiştirince diğer cihazlardaki oturumlarınız kapatılır."
            columns={2}
          >
            <Field label="Şu anki parola" htmlFor="pw-current" hint="Siz olduğunuzu doğrular.">
              <PasswordInput
                id="pw-current"
                autoComplete="current-password"
                required
                value={current}
                onChange={(e) => setCurrent(e.target.value)}
              />
            </Field>
            <Field
              label="Yeni parola"
              htmlFor="pw-new"
              hint="En az 10 karakter."
              error={
                password.error && errorField(password.error) === "new_password"
                  ? errorMessage(password.error)
                  : undefined
              }
            >
              <PasswordInput
                id="pw-new"
                autoComplete="new-password"
                minLength={10}
                required
                value={next}
                onChange={(e) => setNext(e.target.value)}
              />
            </Field>
            {password.error && errorField(password.error) !== "new_password" ? (
              <FormError message={errorMessage(password.error)} />
            ) : null}
            <div>
              <Button type="submit" loading={password.isPending} loadingText="Değiştiriliyor…">
                Parolayı değiştir
              </Button>
            </div>
          </SettingsSection>
        </SettingsForm>
      ) : (
        <SettingsSection title="Parola">
          <p className="text-muted-foreground text-sm">
            Hesabınız kimlik sağlayıcısıyla giriş yapıyor; parola tanımlı değil.
          </p>
        </SettingsSection>
      )}
      <DeleteAccount email={user.email} />
    </SettingsBody>
  );
}

/** Deletes the caller's account after they repeat its e-mail address. */
function DeleteAccount({ email }: { email: string }) {
  const [open, setOpen] = useState(false);
  const del = useSensitiveMutation(UserService.method.deleteAccount, {
    transport: baseTransport,
    // The session ended with the account: start over from the sign-in page.
    onSuccess: () => window.location.assign("/login"),
  });
  return (
    <>
      <DangerSection
        title="Hesabı sil"
        action={
          <Button variant="destructive" size="sm" onClick={() => setOpen(true)}>
            Hesabımı sil
          </Button>
        }
      >
        Üyelikleriniz, oturumlarınız, erişim anahtarlarınız ve bildirim tercihleriniz silinir. Yazdığınız
        yorumlar ve denetim kayıtları organizasyonlarda yazarsız olarak kalır; size atanan hatalar boşa çıkar.
        Tek sahibi olduğunuz organizasyonları önce başka birine devredin ya da silin.
      </DangerSection>
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        tone="danger"
        icon={Trash2Icon}
        title="Hesabınız silinsin mi?"
        description="Hesabınız, oturumlarınız ve erişim anahtarlarınız kalıcı olarak silinir; organizasyonlardaki üyelikleriniz kaldırılır. Bu işlem geri alınamaz."
        confirmText={email}
        confirmTextLabel={
          <span>
            Onaylamak için e-posta adresinizi yazın:{" "}
            <strong className="font-mono font-semibold">{email}</strong>
          </span>
        }
        confirmLabel="Hesabımı kalıcı olarak sil"
        pendingLabel="Siliniyor…"
        onConfirm={() => del.mutateAsync({ confirmEmail: email }).catch(failWith)}
      />
    </>
  );
}

/**
 * Identity providers the account can sign in with. Linking happens while
 * signed in, so that a provider never takes over an account just because
 * it reports the same e-mail address, and after a recent re-authentication.
 */
function SignInMethods({ linked }: { linked: string[] }) {
  const org = useOrg();
  const session = useSession();
  const providers = useQuery(AuthService.method.listAuthProviders, {}, { transport: baseTransport });
  const list = providers.data?.providers ?? [];
  if (list.length === 0) return null;
  const back = `/o/${org.slug}/account?tab=profile`;
  return (
    <SettingsSection
      title="Giriş yöntemleri"
      description="Bağladığınız kimlik sağlayıcısıyla da bu hesaba giriş yaparsınız."
    >
      <RecordList aria-label="Giriş yöntemleri">
        {list.map((p) => (
          <RecordRow
            key={p.id}
            leading={<KeyRoundIcon className="size-4 text-muted-foreground" />}
            title={p.displayName}
            actions={
              linked.includes(p.id) ? (
                <Badge variant="success">Bağlı</Badge>
              ) : (
                <Button asChild variant="outline" size="sm">
                  <a
                    href={`${p.loginUrl}?link=1&next=${encodeURIComponent(back)}`}
                    onClick={(e) => {
                      if (recentlyAuthenticated(session)) return;
                      e.preventDefault();
                      const href = e.currentTarget.href;
                      void requestReauth().then((ok) => {
                        if (ok) window.location.assign(href);
                      });
                    }}
                  >
                    Bağla
                  </a>
                </Button>
              )
            }
          />
        ))}
      </RecordList>
    </SettingsSection>
  );
}
