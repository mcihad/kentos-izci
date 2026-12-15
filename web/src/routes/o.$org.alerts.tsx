import { createConnectQueryKey, useMutation, useQuery } from "@connectrpc/connect-query";
import { ActionMenu, type MenuEntry } from "@kentos/components/common/action-menu";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { RecordList, RecordRow } from "@kentos/components/common/record-list";
import { cn } from "@kentos/components/lib/utils";
import { Alert, AlertDescription } from "@kentos/components/ui/alert";
import { Button } from "@kentos/components/ui/button";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { Switch } from "@kentos/components/ui/switch";
import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import {
  BellRingIcon,
  ChevronDownIcon,
  EllipsisIcon,
  HashIcon,
  MailIcon,
  MessageCircleIcon,
  MessagesSquareIcon,
  PencilIcon,
  PlusIcon,
  SendIcon,
  TicketIcon,
  Trash2Icon,
  TriangleAlertIcon,
  WebhookIcon,
} from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { ChannelDialog, type FormKind } from "@/components/alert/channel-dialog";
import { deliveryError, describeRule } from "@/components/alert/describe";
import { LinkChatDialog } from "@/components/alert/link-chat";
import { RuleDialog } from "@/components/alert/rule-dialog";
import { gutter, Page, Section } from "@/components/app/page";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState } from "@/components/common/states";
import { type AlertRule, AlertService, type Channel, ChannelKind } from "@/gen/izci/api/v1/alert_pb";
import { errorMessage, failWith } from "@/lib/errors";
import { useOrg } from "@/lib/org";
import { canAdmin } from "@/lib/session";

export const Route = createFileRoute("/o/$org/alerts")({
  component: AlertsPage,
});

const chatTypes: Record<string, string> = {
  private: "Özel sohbet",
  group: "Grup",
  supergroup: "Grup",
  channel: "Kanal",
};

const kindIcons: Record<ChannelKind, typeof MailIcon> = {
  [ChannelKind.UNSPECIFIED]: BellRingIcon,
  [ChannelKind.TELEGRAM]: MessageCircleIcon,
  [ChannelKind.EMAIL]: MailIcon,
  [ChannelKind.SLACK]: HashIcon,
  [ChannelKind.TEAMS]: MessagesSquareIcon,
  [ChannelKind.WEBHOOK]: WebhookIcon,
  [ChannelKind.JIRA]: TicketIcon,
};

/** What a channel is and where it delivers, in one line. */
function channelTarget(c: Channel): string {
  switch (c.kind) {
    case ChannelKind.TELEGRAM:
      return `Telegram, ${(chatTypes[c.telegram?.type ?? ""] ?? "sohbet").toLocaleLowerCase("tr-TR")}${c.telegram?.threadId ? ", bir konu" : ""}`;
    case ChannelKind.EMAIL: {
      const [first, ...rest] = c.emailRecipients;
      return `E-posta, ${first ?? ""}${rest.length ? ` ve ${rest.length} alıcı daha` : ""}`;
    }
    case ChannelKind.SLACK:
      return `Slack, ${c.urlHint}`;
    case ChannelKind.TEAMS:
      return `Microsoft Teams, ${c.urlHint}`;
    case ChannelKind.WEBHOOK:
      return `Webhook, ${c.urlHint}${c.signed ? ", imzalı" : ""}`;
    case ChannelKind.JIRA:
      return `Jira, ${c.jira?.projectKey} projesi (${c.jira?.issueType})`;
    default:
      return "Kanal";
  }
}

const addable: { kind: FormKind | ChannelKind.TELEGRAM; label: string }[] = [
  { kind: ChannelKind.TELEGRAM, label: "Telegram sohbeti" },
  { kind: ChannelKind.EMAIL, label: "E-posta" },
  { kind: ChannelKind.SLACK, label: "Slack" },
  { kind: ChannelKind.TEAMS, label: "Microsoft Teams" },
  { kind: ChannelKind.WEBHOOK, label: "Webhook" },
  { kind: ChannelKind.JIRA, label: "Jira" },
];

function AlertsPage() {
  const org = useOrg();
  const admin = canAdmin(org.role);
  const qc = useQueryClient();
  const status = useQuery(AlertService.method.getNotificationStatus, {});
  const channels = useQuery(AlertService.method.listChannels, {});
  const rules = useQuery(AlertService.method.listAlertRules, {});
  const [linking, setLinking] = useState(false);
  const [removing, setRemoving] = useState<{ channel?: Channel; rule?: AlertRule }>();
  const [editing, setEditing] = useState<AlertRule | "new">();
  const [channelForm, setChannelForm] = useState<{ kind: FormKind; channel?: Channel }>();
  const refresh = () =>
    qc.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: AlertService,
        transport: org.transport,
        cardinality: undefined,
      }),
    });
  const fail = (err: unknown) => toast.error(errorMessage(err));
  const updateChannel = useMutation(AlertService.method.updateChannel, {
    onSuccess: () => void refresh(),
    onError: fail,
  });
  const deleteChannel = useMutation(AlertService.method.deleteChannel, {
    onSuccess: () => {
      toast.success("Kanal kaldırıldı");
      void refresh();
    },
  });
  const test = useMutation(AlertService.method.sendTestNotification, {
    onSuccess: () => toast.success("Test bildirimi sıraya alındı. Birkaç saniye içinde kanala ulaşır."),
    onError: fail,
  });
  const updateRule = useMutation(AlertService.method.updateAlertRule, {
    onSuccess: () => void refresh(),
    onError: fail,
  });
  const deleteRule = useMutation(AlertService.method.deleteAlertRule, {
    onSuccess: () => {
      toast.success("Kural silindi");
      void refresh();
    },
  });
  const chs: Channel[] = channels.data?.channels ?? [];
  const telegram = status.data?.telegramConfigured ?? true;
  const email = status.data?.emailConfigured ?? true;
  const unavailable = (k: ChannelKind) =>
    k === ChannelKind.TELEGRAM ? !telegram : k === ChannelKind.EMAIL ? !email : false;

  const toggleRule = (r: AlertRule, enabled: boolean) =>
    updateRule.mutate({
      id: r.id,
      rule: {
        name: r.name,
        project: r.project?.slug ?? "",
        enabled,
        trigger: r.trigger,
        filters: r.filters,
        channelIds: r.channelIds,
        throttle: r.throttle,
      },
    });

  return (
    <Page icon={BellRingIcon} title="Uyarılar" description="Hangi hataların hangi kanallara bildirileceği">
      <div className={cn("space-y-4", gutter)}>
        <Section
          title="Kanallar"
          bleed
          description={
            status.data?.telegramBotUsername
              ? `Telegram bildirimlerini @${status.data.telegramBotUsername} gönderir.`
              : undefined
          }
          actions={
            admin ? (
              <ActionMenu
                title="Kanal ekle"
                showDescriptions
                contentClassName="w-64"
                entries={addable.map((a) => {
                  const off = unavailable(a.kind);
                  return {
                    label: a.label,
                    icon: kindIcons[a.kind],
                    description: off ? "Sunucuda yapılandırılmamış" : undefined,
                    disabled: off,
                    onSelect: () =>
                      a.kind === ChannelKind.TELEGRAM ? setLinking(true) : setChannelForm({ kind: a.kind }),
                  };
                })}
              >
                <Button size="sm">
                  <PlusIcon className="size-4" />
                  Kanal ekle
                  <ChevronDownIcon className="size-3.5 opacity-70" />
                </Button>
              </ActionMenu>
            ) : null
          }
        >
          {!channels.data ? (
            <Skeleton className="m-5 h-24" />
          ) : chs.length === 0 ? (
            <EmptyState icon={BellRingIcon} title="Kanal yok" className="py-10">
              E-posta, Slack, Teams, Telegram, webhook ya da Jira ekleyin; yeni ve geri dönen hatalar oraya
              gelsin.
            </EmptyState>
          ) : (
            <RecordList flush aria-label="Kanallar">
              {chs.map((c) => {
                const Icon = kindIcons[c.kind] ?? BellRingIcon;
                const entries: MenuEntry[] = [
                  {
                    label: "Test bildirimi gönder",
                    icon: SendIcon,
                    disabled: test.isPending || unavailable(c.kind),
                    onSelect: () => test.mutate({ channelId: c.id }),
                  },
                ];
                if (c.kind !== ChannelKind.TELEGRAM) {
                  entries.push({
                    label: "Düzenle",
                    icon: PencilIcon,
                    onSelect: () => setChannelForm({ kind: c.kind as FormKind, channel: c }),
                  });
                }
                entries.push(
                  { type: "separator" },
                  {
                    label: "Kanalı kaldır",
                    icon: Trash2Icon,
                    variant: "destructive",
                    onSelect: () => setRemoving({ channel: c }),
                  },
                );
                return (
                  <RecordRow
                    key={c.id}
                    leading={<Icon className="size-5 text-muted-foreground" aria-hidden />}
                    title={c.name}
                    description={
                      <>
                        {channelTarget(c)}, {c.project ? `${c.project.name} projesi` : "tüm projeler"},{" "}
                        {c.lastDeliveryAt ? (
                          <>
                            son bildirim <RelativeTime value={c.lastDeliveryAt} />
                          </>
                        ) : (
                          "henüz bildirim gitmedi"
                        )}
                      </>
                    }
                    actions={
                      admin ? (
                        <>
                          <Switch
                            checked={!c.muted}
                            onCheckedChange={(on) =>
                              updateChannel.mutate({ id: c.id, name: c.name, muted: !on })
                            }
                            aria-label={`${c.name} bildirimleri açık`}
                          />
                          <ActionMenu title={c.name} entries={entries}>
                            <Button variant="ghost" size="icon-sm" aria-label={`${c.name} için işlemler`}>
                              <EllipsisIcon />
                            </Button>
                          </ActionMenu>
                        </>
                      ) : null
                    }
                  >
                    {c.lastError ? (
                      <Alert variant="destructive">
                        <TriangleAlertIcon />
                        <AlertDescription>
                          Son gönderim başarısız: {deliveryError(c.lastError)}
                        </AlertDescription>
                      </Alert>
                    ) : null}
                  </RecordRow>
                );
              })}
            </RecordList>
          )}
        </Section>

        <Section
          title="Kurallar"
          bleed
          actions={
            admin ? (
              <Button
                size="sm"
                variant="outline"
                disabled={chs.length === 0}
                onClick={() => setEditing("new")}
              >
                <PlusIcon className="size-4" />
                Kural ekle
              </Button>
            ) : null
          }
        >
          {!rules.data ? (
            <Skeleton className="m-5 h-24" />
          ) : rules.data.rules.length === 0 ? (
            <EmptyState icon={BellRingIcon} title="Kural yok" className="py-10">
              {chs.length === 0
                ? "Önce bir kanal ekleyin; ilk kanalla birlikte iki temel kural eklenir."
                : "Bir kural ekleyerek başlayın."}
            </EmptyState>
          ) : (
            <RecordList flush aria-label="Kurallar">
              {rules.data.rules.map((r) => (
                <RecordRow
                  key={r.id}
                  title={<span className={cn(!r.enabled && "text-muted-foreground")}>{r.name}</span>}
                  description={
                    <>
                      {describeRule(r, chs)}
                      {r.lastTriggeredAt ? (
                        <>
                          {" "}
                          Son tetiklenme <RelativeTime value={r.lastTriggeredAt} />.
                        </>
                      ) : null}
                    </>
                  }
                  actions={
                    <>
                      <Switch
                        checked={r.enabled}
                        disabled={!admin}
                        onCheckedChange={(on) => toggleRule(r, on)}
                        aria-label={`${r.name} kuralı açık`}
                      />
                      {admin ? (
                        <ActionMenu
                          title={r.name}
                          entries={[
                            { label: "Düzenle", icon: PencilIcon, onSelect: () => setEditing(r) },
                            { type: "separator" },
                            {
                              label: "Kuralı sil",
                              icon: Trash2Icon,
                              variant: "destructive",
                              onSelect: () => setRemoving({ rule: r }),
                            },
                          ]}
                        >
                          <Button variant="ghost" size="icon-sm" aria-label={`${r.name} için işlemler`}>
                            <EllipsisIcon />
                          </Button>
                        </ActionMenu>
                      ) : null}
                    </>
                  }
                />
              ))}
            </RecordList>
          )}
        </Section>
      </div>
      <ConfirmDialog
        open={removing !== undefined}
        onOpenChange={(v) => !v && setRemoving(undefined)}
        tone="danger"
        icon={Trash2Icon}
        title={
          removing?.channel
            ? `“${removing.channel.name}” kanalı kaldırılsın mı?`
            : `“${removing?.rule?.name ?? ""}” kuralı silinsin mi?`
        }
        description={
          removing?.channel
            ? "Kanala bir daha bildirim gitmez; onu kullanan kurallar diğer kanallarına bildirmeyi sürdürür."
            : "Bu kuralın koşulları için bir daha bildirim gitmez."
        }
        confirmLabel={removing?.channel ? "Kanalı kaldır" : "Kuralı sil"}
        pendingLabel={removing?.channel ? "Kaldırılıyor…" : "Siliniyor…"}
        onConfirm={() =>
          removing?.channel
            ? deleteChannel.mutateAsync({ id: removing.channel.id }).catch(failWith)
            : deleteRule.mutateAsync({ id: removing?.rule?.id ?? "" }).catch(failWith)
        }
      />
      <LinkChatDialog open={linking} onOpenChange={setLinking} />
      {channelForm ? (
        <ChannelDialog
          key={channelForm.channel?.id ?? channelForm.kind}
          kind={channelForm.kind}
          channel={channelForm.channel}
          open
          onOpenChange={(v) => !v && setChannelForm(undefined)}
          onSaved={() => void refresh()}
        />
      ) : null}
      {editing ? (
        <RuleDialog
          key={editing === "new" ? "new" : editing.id}
          rule={editing === "new" ? undefined : editing}
          channels={chs}
          open
          onOpenChange={(v) => !v && setEditing(undefined)}
        />
      ) : null}
    </Page>
  );
}
