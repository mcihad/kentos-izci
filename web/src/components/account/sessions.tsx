import { createConnectQueryKey, useMutation, useQuery } from "@connectrpc/connect-query";
import { RecordList, RecordRow } from "@kentos/components/common/record-list";
import { Badge } from "@kentos/components/ui/badge";
import { Button } from "@kentos/components/ui/button";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { SettingsBody, SettingsSection } from "@/components/app/settings";
import { RelativeTime } from "@/components/common/relative-time";
import { UserService } from "@/gen/izci/api/v1/user_pb";
import { baseTransport } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

export function Sessions() {
  const qc = useQueryClient();
  const list = useQuery(UserService.method.listSessions, {}, { transport: baseTransport });
  const revoke = useMutation(UserService.method.revokeSession, {
    transport: baseTransport,
    onSuccess: (_, req) => {
      toast.success(req.allOthers ? "Diğer tüm oturumlar kapatıldı" : "Oturum kapatıldı");
      void qc.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: UserService.method.listSessions,
          transport: baseTransport,
          cardinality: "finite",
        }),
      });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  if (!list.data) return <Skeleton className="my-6 h-48 w-full max-w-6xl" />;
  const others = list.data.sessions.filter((s) => !s.current).length;
  return (
    <SettingsBody>
      <SettingsSection
        title="Açık oturumlar"
        description="Tanımadığınız bir oturum görürseniz kapatın ve parolanızı değiştirin."
        actions={
          others > 0 ? (
            <Button
              variant="outline"
              size="sm"
              disabled={revoke.isPending}
              loading={revoke.isPending && revoke.variables?.allOthers === true}
              onClick={() => revoke.mutate({ allOthers: true })}
            >
              Diğer oturumları kapat
            </Button>
          ) : null
        }
      >
        <RecordList aria-label="Açık oturumlar">
          {list.data.sessions.map((s) => (
            <RecordRow
              key={s.id}
              title={s.client || "Bilinmeyen istemci"}
              badge={s.current ? <Badge variant="success">bu cihaz</Badge> : null}
              description={
                <>
                  <span className="font-mono text-xs">{s.ipAddress}</span>, son etkinlik{" "}
                  <RelativeTime value={s.lastSeenAt} />, açılış <RelativeTime value={s.createdAt} />
                </>
              }
              actions={
                s.current ? null : (
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={revoke.isPending}
                    loading={revoke.isPending && revoke.variables?.id === s.id}
                    onClick={() => revoke.mutate({ id: s.id })}
                  >
                    Kapat
                  </Button>
                )
              }
            />
          ))}
        </RecordList>
      </SettingsSection>
    </SettingsBody>
  );
}
