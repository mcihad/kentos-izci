import { createConnectQueryKey, useMutation, useQuery, useTransport } from "@connectrpc/connect-query";
import { ActionMenu, type MenuEntry } from "@kentos/components/common/action-menu";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { Field } from "@kentos/components/common/field";
import { TableExport } from "@kentos/components/common/table-export";
import type { TableFileValue } from "@kentos/components/lib/table-file";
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
import { useQueryClient } from "@tanstack/react-query";
import { BookmarkIcon, PlusIcon, Trash2Icon, UsersIcon } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { IssueStatus, type StatsPeriod } from "@/gen/izci/api/v1/common_pb";
import { IssueService, type IssueSort, type IssueSummary } from "@/gen/izci/api/v1/issue_pb";
import { type SavedSearch, ViewService } from "@/gen/izci/api/v1/view_pb";
import { errorMessage, failWith } from "@/lib/errors";
import { loadEveryPage, maxExportRows } from "@/lib/export";
import { toDate } from "@/lib/format";
import { useOrg } from "@/lib/org";
import { canWrite } from "@/lib/session";

/** The search on screen. */
export type CurrentSearch = { query: string; sort: IssueSort; period: StatsPeriod; projects: string[] };

/** Saved searches of the issue list: apply one, save the current search, delete. */
export function SavedSearchMenu({
  current,
  onApply,
}: {
  current: CurrentSearch;
  onApply: (s: SavedSearch) => void;
}) {
  const org = useOrg();
  const qc = useQueryClient();
  const [saving, setSaving] = useState(false);
  const [removing, setRemoving] = useState<SavedSearch>();
  const list = useQuery(ViewService.method.listSavedSearches, {}, { staleTime: 60_000 });
  const invalidate = () =>
    qc.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: ViewService,
        transport: org.transport,
        cardinality: undefined,
      }),
    });
  const remove = useMutation(ViewService.method.deleteSavedSearch, {
    onSuccess: () => {
      toast.success("Kayıtlı arama silindi");
      void invalidate();
    },
  });
  const searches = list.data?.searches ?? [];
  const editable = searches.filter((s) => s.editable);
  const entries: MenuEntry[] = [
    ...(searches.length === 0 ? [{ type: "label" as const, label: "Henüz kayıtlı arama yok." }] : []),
    ...searches.map((s) => ({
      label: s.name,
      icon: s.shared ? UsersIcon : BookmarkIcon,
      description: s.shared ? "Organizasyonla paylaşıldı" : undefined,
      onSelect: () => onApply(s),
    })),
    { type: "separator" },
    { label: "Bu aramayı kaydet…", icon: PlusIcon, onSelect: () => setSaving(true) },
  ];
  if (editable.length > 0) {
    entries.push({
      type: "submenu",
      label: "Kayıtlı aramayı sil",
      icon: Trash2Icon,
      items: editable.map((s) => ({
        label: s.name,
        icon: Trash2Icon,
        variant: "destructive",
        onSelect: () => setRemoving(s),
      })),
    });
  }
  return (
    <>
      <ActionMenu title="Kayıtlı aramalar" entries={entries} showDescriptions contentClassName="w-72">
        <Button size="sm" variant="outline">
          <BookmarkIcon className="size-4" />
          Kayıtlı aramalar
        </Button>
      </ActionMenu>
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(v) => !v && setRemoving(undefined)}
        tone="danger"
        icon={Trash2Icon}
        title={`“${removing?.name ?? ""}” araması silinsin mi?`}
        description={
          removing?.shared
            ? "Arama organizasyondaki herkesin listesinden kalkar."
            : "Arama yalnız sizin listenizden kalkar; hatalar etkilenmez."
        }
        confirmLabel="Aramayı sil"
        pendingLabel="Siliniyor…"
        onConfirm={() => (removing ? remove.mutateAsync({ id: removing.id }).catch(failWith) : undefined)}
      />
      <SaveSearchDialog
        current={current}
        open={saving}
        onOpenChange={setSaving}
        onSaved={() => void invalidate()}
      />
    </>
  );
}

function SaveSearchDialog({
  current,
  open,
  onOpenChange,
  onSaved,
}: {
  current: CurrentSearch;
  open: boolean;
  onOpenChange: (v: boolean) => void;
  onSaved: () => void;
}) {
  const org = useOrg();
  const [name, setName] = useState("");
  const [shared, setShared] = useState(false);
  const save = useMutation(ViewService.method.saveSearch, {
    onSuccess: () => {
      toast.success("Arama kaydedildi");
      setName("");
      onOpenChange(false);
      onSaved();
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Aramayı kaydet</DialogTitle>
          <DialogDescription>
            Arama ifadesi, projeler, sıralama ve dönem saklanır:{" "}
            <code className="font-mono text-foreground text-xs">{current.query}</code>
          </DialogDescription>
        </DialogHeader>
        <form
          className="grid gap-(--form-gap)"
          onSubmit={(e) => {
            e.preventDefault();
            save.mutate({
              search: {
                name,
                query: current.query,
                sort: current.sort,
                statsPeriod: current.period,
                projects: current.projects,
                shared,
              },
            });
          }}
        >
          <Field label="Ad" htmlFor="search-name">
            <Input
              id="search-name"
              required
              maxLength={100}
              value={name}
              onChange={(e) => setName(e.target.value)}
              autoFocus
            />
          </Field>
          {canWrite(org.role) ? (
            <div className="flex items-start gap-2.5">
              <Checkbox
                id="search-shared"
                checked={shared}
                onCheckedChange={(v) => setShared(v === true)}
                className="mt-0.5"
              />
              <Label htmlFor="search-shared" className="grid gap-0.5 font-normal text-sm">
                <span>Organizasyonla paylaş</span>
                <span className="text-muted-foreground text-xs">
                  Bütün üyeler görür; yalnız siz ve yöneticiler değiştirir.
                </span>
              </Label>
            </div>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              Vazgeç
            </Button>
            <Button
              type="submit"
              disabled={!name.trim()}
              loading={save.isPending}
              loadingText="Kaydediliyor…"
            >
              Kaydet
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

const statusText: Record<number, string> = {
  [IssueStatus.UNRESOLVED]: "Açık",
  [IssueStatus.RESOLVED]: "Çözüldü",
  [IssueStatus.IGNORED]: "Yoksayıldı",
};

const statusWord = (s: IssueStatus) => statusText[s] ?? "";

/** The columns of the exported issue list. */
const exportColumns: [header: string, value: (i: IssueSummary) => TableFileValue][] = [
  ["Kısa kimlik", (i) => i.shortId],
  ["Başlık", (i) => i.title],
  ["Proje", (i) => i.project?.name],
  ["Durum", (i) => statusWord(i.status)],
  ["Dönemdeki olay", (i) => i.periodCount],
  ["Toplam olay", (i) => i.timesSeen],
  ["Kullanıcı", (i) => i.usersCount],
  ["Müşteri", (i) => i.customersCount],
  ["Atanan", (i) => i.assignee?.email],
  ["İlk görülme", (i) => toDate(i.firstSeen)],
  ["Son görülme", (i) => toDate(i.lastSeen)],
  ["Bağlantı", (i) => i.permalink],
];

/** Saves every issue of the search on screen as a file. */
export function IssueExport({ current, count }: { current: CurrentSearch; count?: number }) {
  const transport = useTransport();
  return (
    <TableExport
      title="Hatalar"
      fileName="izci-hatalar"
      columns={exportColumns.map(([header]) => header)}
      disabled={count === 0}
      scopes={[
        {
          id: "all",
          label: "Tüm sonuçlar",
          count,
          limit: maxExportRows,
          rows: async (load) => {
            const issues = await loadEveryPage(load, async (pageToken, signal) => {
              const { message } = await transport.unary(
                IssueService.method.listIssues,
                signal,
                undefined,
                undefined,
                {
                  query: current.query,
                  sort: current.sort,
                  statsPeriod: current.period,
                  projects: current.projects,
                  pageSize: 100,
                  pageToken,
                },
              );
              return { rows: message.issues, next: message.nextPageToken };
            });
            return issues.map((i) => exportColumns.map(([, value]) => value(i)));
          },
        },
      ]}
    />
  );
}
