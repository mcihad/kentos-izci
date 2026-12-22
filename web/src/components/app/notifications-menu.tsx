import { createConnectQueryKey, useMutation, useQuery } from "@connectrpc/connect-query";
import { NotificationPanel } from "@kentos/components/common/notification-panel";
import { Button } from "@kentos/components/ui/button";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  AtSignIcon,
  type BellIcon,
  GaugeIcon,
  MessageSquareIcon,
  RotateCcwIcon,
  UserRoundCheckIcon,
} from "lucide-react";
import { useState } from "react";
import { type UserNotification, UserNotificationKind, UserService } from "@/gen/izci/api/v1/user_pb";
import { baseTransport } from "@/lib/api";
import { toDate } from "@/lib/format";
import { useOrg } from "@/lib/org";

const listKey = createConnectQueryKey({
  schema: UserService.method.listNotifications,
  transport: baseTransport,
  cardinality: undefined,
});

/** What happened, in a short sentence. */
function sentence(n: UserNotification): string {
  const actor = n.actor?.name || n.actor?.email || "";
  switch (n.kind) {
    case UserNotificationKind.ASSIGNED:
      if (actor) return `${actor} size atadı`;
      return n.text ? `Sahiplik kuralıyla size atandı (${n.text})` : "Size atandı";
    case UserNotificationKind.MENTIONED:
      return `${actor} sizi bir yorumda andı`;
    case UserNotificationKind.REGRESSED:
      return "Takip ettiğiniz hata geri döndü";
    case UserNotificationKind.COMMENTED:
      return `${actor} yorum yazdı`;
    case UserNotificationKind.USAGE:
      return n.title;
    default:
      return "Bildirim";
  }
}

/** The issue, then what was written; the organization when it is another one. */
function body(n: UserNotification, here: string): string {
  const elsewhere = n.organization && n.organization.slug !== here ? `${n.organization.name}, ` : "";
  if (n.kind === UserNotificationKind.USAGE) return `${elsewhere}${n.text}`;
  const issue = `${n.issue?.shortId}: ${n.issue?.title}`;
  const text = n.text && n.kind !== UserNotificationKind.ASSIGNED ? `“${n.text}”` : "";
  return `${elsewhere}${issue}${text ? `. ${text}` : ""}`;
}

const icons = {
  [UserNotificationKind.ASSIGNED]: UserRoundCheckIcon,
  [UserNotificationKind.MENTIONED]: AtSignIcon,
  [UserNotificationKind.REGRESSED]: RotateCcwIcon,
  [UserNotificationKind.COMMENTED]: MessageSquareIcon,
  [UserNotificationKind.USAGE]: GaugeIcon,
} as Record<UserNotificationKind, typeof BellIcon>;

/** The bell of the top bar: the member's personal notifications. */
export function NotificationsMenu() {
  const org = useOrg();
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const list = useQuery(
    UserService.method.listNotifications,
    { pageSize: 20 },
    { transport: baseTransport, refetchInterval: 60_000, refetchOnWindowFocus: true },
  );
  const markRead = useMutation(UserService.method.markNotificationsRead, {
    transport: baseTransport,
    onSuccess: () => void qc.invalidateQueries({ queryKey: listKey }),
  });
  const items = list.data?.notifications ?? [];

  return (
    <NotificationPanel
      open={open}
      onOpenChange={setOpen}
      loading={list.isPending}
      unreadCount={list.data?.unreadCount ?? 0}
      items={items.map((n) => ({
        id: n.id,
        title: sentence(n),
        body: body(n, org.slug),
        time: toDate(n.createdAt) ?? new Date(),
        read: n.read,
        icon: icons[n.kind],
        tone:
          n.kind === UserNotificationKind.REGRESSED || n.kind === UserNotificationKind.USAGE
            ? "warning"
            : "neutral",
      }))}
      onItemClick={(item) => {
        if (!item.read) markRead.mutate({ ids: [item.id] });
        setOpen(false);
      }}
      renderLink={(item, props) => {
        const n = items.find((x) => x.id === item.id);
        if (n?.kind === UserNotificationKind.USAGE) {
          return (
            <Link
              to="/o/$org/settings"
              params={{ org: n.organization?.slug ?? org.slug }}
              search={{ tab: "usage" }}
              {...props}
            />
          );
        }
        return (
          <Link
            to="/o/$org/issues/$issueId"
            params={{ org: n?.organization?.slug ?? org.slug, issueId: n?.issue?.shortId ?? "" }}
            {...props}
          />
        );
      }}
      onMarkAllRead={() => markRead.mutate({ all: true })}
      listProps={{
        emptyDescription:
          "Size atanan hatalar, anıldığınız yorumlar ve takip ettiğiniz hatalardaki gelişmeler burada görünür. Yöneticiler olay kotası uyarılarını da burada görür.",
      }}
      footer={
        <Button variant="link" size="sm" asChild>
          <Link
            to="/o/$org/account"
            params={{ org: org.slug }}
            search={{ tab: "notifications" }}
            onClick={() => setOpen(false)}
          >
            Bildirim tercihleri
          </Link>
        </Button>
      }
    />
  );
}
