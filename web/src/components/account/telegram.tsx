import { useMutation } from "@connectrpc/connect-query";
import { SecretValue } from "@kentos/components/common/copy-button";
import { RecordList, RecordRow } from "@kentos/components/common/record-list";
import { Badge } from "@kentos/components/ui/badge";
import { Button } from "@kentos/components/ui/button";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { SettingsBody, SettingsSection } from "@/components/app/settings";
import { RelativeTime } from "@/components/common/relative-time";
import { UserService } from "@/gen/izci/api/v1/user_pb";
import { baseTransport } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { sessionQuery, useSession } from "@/lib/session";

export function Telegram() {
  const user = useSession()?.user;
  const qc = useQueryClient();
  const code = useMutation(UserService.method.createTelegramAccountLinkCode, {
    transport: baseTransport,
    onError: (err) => toast.error(errorMessage(err)),
  });
  const unlink = useMutation(UserService.method.unlinkTelegramAccount, {
    transport: baseTransport,
    onSuccess: () => {
      toast.success("Telegram hesabınızın bağlantısı kaldırıldı");
      void qc.invalidateQueries({ queryKey: sessionQuery.queryKey });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const tg = user?.telegram;
  return (
    <SettingsBody>
      <SettingsSection
        title="Telegram hesabı"
        description="Hesabınızı bağladığınızda Telegram bildirimlerindeki “Çöz”, “Yoksay” ve “Analiz et” düğmeleri sizin adınıza çalışır."
      >
        {tg && tg.userId !== 0n ? (
          <RecordList aria-label="Telegram hesabı">
            <RecordRow
              title={tg.username ? `@${tg.username}` : "Telegram hesabı"}
              badge={<Badge variant="success">Bağlı</Badge>}
              description={
                <>
                  <RelativeTime value={tg.linkedAt} /> bağlandı
                </>
              }
              actions={
                <Button
                  variant="ghost"
                  size="sm"
                  className="text-destructive"
                  loading={unlink.isPending}
                  onClick={() => unlink.mutate({})}
                >
                  Bağlantıyı kaldır
                </Button>
              }
            />
          </RecordList>
        ) : code.data ? (
          <div className="grid gap-3">
            <p className="text-sm leading-relaxed">
              Telegram'da <span className="font-medium">@{code.data.botUsername}</span> botuna aşağıdaki
              komutu gönderin. Kod <RelativeTime value={code.data.expiresAt} upcoming /> geçersiz olur.
            </p>
            <SecretValue value={`/ben ${code.data.code}`} />
            {code.data.link ? (
              <div>
                <Button asChild>
                  <a href={code.data.link} target="_blank" rel="noreferrer">
                    Telegram'da aç
                  </a>
                </Button>
              </div>
            ) : null}
          </div>
        ) : (
          <div>
            <Button onClick={() => code.mutate({})} loading={code.isPending}>
              Telegram hesabını bağla
            </Button>
          </div>
        )}
      </SettingsSection>
    </SettingsBody>
  );
}
