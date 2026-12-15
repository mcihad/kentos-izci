import { create } from "@bufbuild/protobuf";
import { DurationSchema } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { ActionMenu, type MenuEntry } from "@kentos/components/common/action-menu";
import { SplitButton } from "@kentos/components/common/button-group";
import { UserAvatar } from "@kentos/components/common/user-avatar";
import { Button } from "@kentos/components/ui/button";
import {
  CheckIcon,
  ChevronDownIcon,
  EyeOffIcon,
  RotateCcwIcon,
  UserRoundIcon,
  UserRoundXIcon,
} from "lucide-react";
import { DeleteIssueButton } from "@/components/issue/delete-issue";
import { FollowButton } from "@/components/issue/follow-button";
import { IssueStatus, Priority } from "@/gen/izci/api/v1/common_pb";
import type { Issue } from "@/gen/izci/api/v1/issue_pb";
import { OrganizationService } from "@/gen/izci/api/v1/organization_pb";
import { priorityLabels } from "@/lib/labels";
import { useOrg } from "@/lib/org";
import { canAdmin } from "@/lib/session";
import { useTriage } from "@/lib/triage";

const hours = (h: number) => create(DurationSchema, { seconds: BigInt(h * 3600) });

/** Resolve, ignore, assign and prioritize one issue. */
export function TriageBar({ issue, writable }: { issue: Issue; writable: boolean }) {
  const s = issue.summary;
  const org = useOrg();
  const triage = useTriage();
  const members = useQuery(
    OrganizationService.method.listMembers,
    {},
    { enabled: writable, staleTime: 5 * 60_000 },
  );
  if (!s) return null;
  const ids = [s.id];
  const disabled = !writable || triage.pending;
  const resolveEntries: MenuEntry[] = [
    { label: "Sonraki sürümde çözüldü", onSelect: () => void triage.resolve(ids, { inNextRelease: true }) },
  ];
  if (issue.lastRelease) {
    resolveEntries.push({
      label: `${issue.lastRelease} sürümünde çözüldü`,
      onSelect: () => void triage.resolve(ids, { inRelease: issue.lastRelease }),
    });
  }
  const ignoreEntries: MenuEntry[] = [
    { label: "Süresiz yoksay", onSelect: () => void triage.ignore(ids) },
    { label: "Artış görülene kadar", onSelect: () => void triage.ignore(ids, { untilEscalating: true }) },
    { type: "separator" },
    { type: "label", label: "Belirli bir süre" },
    { label: "1 saat", onSelect: () => void triage.ignore(ids, { duration: hours(1) }) },
    { label: "24 saat", onSelect: () => void triage.ignore(ids, { duration: hours(24) }) },
    { label: "1 hafta", onSelect: () => void triage.ignore(ids, { duration: hours(24 * 7) }) },
    { type: "separator" },
    { type: "label", label: "Olay sayısına göre" },
    { label: "100 olay daha gelene kadar", onSelect: () => void triage.ignore(ids, { count: 100n }) },
    { label: "1.000 olay daha gelene kadar", onSelect: () => void triage.ignore(ids, { count: 1000n }) },
  ];
  const assignEntries: MenuEntry[] = [];
  if (s.assignee?.id !== triage.me) {
    assignEntries.push({
      label: "Bana ata",
      icon: UserRoundIcon,
      onSelect: () => void triage.assign(ids, triage.me),
    });
  }
  if (s.assignee) {
    assignEntries.push({
      label: "Atamayı kaldır",
      icon: UserRoundXIcon,
      onSelect: () => void triage.assign(ids, ""),
    });
  }
  assignEntries.push(
    { type: "separator" },
    { type: "label", label: "Üyeler" },
    ...(members.data?.members ?? []).map((m) => {
      const name = m.user?.name || m.user?.email || "";
      return {
        label: name,
        media: <UserAvatar name={name} src={m.user?.avatarUrl} size="xs" />,
        checked: s.assignee?.id === m.user?.id,
        onSelect: () => void triage.assign(ids, m.user?.id ?? ""),
      };
    }),
  );

  return (
    <div className="grid grid-cols-2 gap-2 sm:flex sm:flex-wrap sm:items-center">
      {s.status === IssueStatus.UNRESOLVED ? (
        <SplitButton
          size="sm"
          label="Çöz"
          icon={CheckIcon}
          menuLabel="Çözme seçenekleri"
          disabled={disabled}
          onClick={() => void triage.resolve(ids)}
          entries={resolveEntries}
          className="max-sm:w-full max-sm:[&>button:first-child]:flex-1"
        />
      ) : (
        <Button
          size="sm"
          variant="outline"
          className="max-sm:col-span-2"
          disabled={disabled}
          onClick={() => void triage.reopen(ids)}
        >
          <RotateCcwIcon className="size-4" />
          {s.status === IssueStatus.RESOLVED ? "Yeniden aç" : "Yoksaymayı kaldır"}
        </Button>
      )}
      {s.status === IssueStatus.UNRESOLVED ? (
        <ActionMenu title="Yoksay" align="start" entries={ignoreEntries}>
          <Button size="sm" variant="outline" disabled={disabled}>
            <EyeOffIcon className="size-4" />
            Yoksay
            <ChevronDownIcon className="size-4 text-muted-foreground" />
          </Button>
        </ActionMenu>
      ) : null}
      <ActionMenu title="Ata" align="start" entries={assignEntries} contentClassName="w-64">
        <Button size="sm" variant="outline" disabled={disabled} className="min-w-0 sm:max-w-52">
          {s.assignee ? (
            <UserAvatar name={s.assignee.name || s.assignee.email} src={s.assignee.avatarUrl} size="xs" />
          ) : (
            <UserRoundIcon className="size-4" />
          )}
          <span className="truncate">{s.assignee ? s.assignee.name || s.assignee.email : "Ata"}</span>
        </Button>
      </ActionMenu>
      <ActionMenu
        title="Öncelik"
        align="start"
        entries={[Priority.CRITICAL, Priority.HIGH, Priority.MEDIUM, Priority.LOW].map((p) => ({
          label: priorityLabels[p],
          checked: p === s.priority,
          onSelect: () => void triage.setPriority(ids, p),
        }))}
      >
        <Button size="sm" variant="outline" disabled={disabled} className="min-w-0">
          <span className="truncate">Öncelik: {priorityLabels[s.priority] || "Orta"}</span>
          <ChevronDownIcon className="size-4 text-muted-foreground" />
        </Button>
      </ActionMenu>
      {/* Viewers may follow too. */}
      <FollowButton issue={issue} />
      {canAdmin(org.role) ? <DeleteIssueButton issue={issue} /> : null}
    </div>
  );
}
