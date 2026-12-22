import { useInfiniteQuery } from "@connectrpc/connect-query";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { SearchInput } from "@kentos/components/common/input-group";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState, ErrorState } from "@/components/common/states";
import type { EventSummary } from "@/gen/izci/api/v1/event_pb";
import { IssueService } from "@/gen/izci/api/v1/issue_pb";
import { loadEveryPage, maxExportRows } from "@/lib/export";
import { toDate } from "@/lib/format";
import { useOrg } from "@/lib/org";

const columns: DataColumn<EventSummary>[] = [
  {
    id: "time",
    header: "Zaman",
    hideable: false,
    value: (ev) => toDate(ev.receivedAt),
    cell: (ev) => <RelativeTime value={ev.receivedAt} className="whitespace-nowrap" />,
  },
  { id: "customer", header: "Müşteri", value: (ev) => ev.customer?.name || ev.customer?.key },
  { id: "user", header: "Kullanıcı", value: (ev) => ev.user },
  { id: "environment", header: "Ortam", value: (ev) => ev.environment, mobile: "trailing" },
  { id: "release", header: "Sürüm", value: (ev) => ev.release, className: "font-mono" },
  {
    id: "client",
    header: "Tarayıcı, işletim sistemi",
    value: (ev) => [ev.browser, ev.os].filter(Boolean).join(", "),
    className: "text-muted-foreground",
  },
  {
    id: "server",
    header: "Sunucu",
    value: (ev) => ev.serverName,
    className: "font-mono text-muted-foreground",
  },
];

/** The issue's events, newest first, filterable with event search keys. */
export function IssueEvents({ issueId, shortId }: { issueId: string; shortId: string }) {
  const org = useOrg();
  const [draft, setDraft] = useState("");
  const [query, setQuery] = useState("");
  const events = useInfiniteQuery(
    IssueService.method.listIssueEvents,
    { issueId, query, pageSize: 50, pageToken: "" },
    { pageParamKey: "pageToken", getNextPageParam: (last) => last.nextPageToken || undefined },
  );
  const rows = events.data?.pages.flatMap((p) => p.events) ?? [];
  return (
    <div className="py-4">
      <DataTable
        caption="Olaylar"
        columns={columns}
        rows={rows}
        getRowId={(ev) => ev.id}
        itemLabel="olay"
        manual
        loading={events.isPending}
        error={
          events.error ? <ErrorState error={events.error} onRetry={() => void events.refetch()} /> : undefined
        }
        empty={<EmptyState title="Eşleşen olay yok">Arama ifadesini değiştirin ya da temizleyin.</EmptyState>}
        onLoadMore={events.hasNextPage ? () => void events.fetchNextPage() : undefined}
        loadingMore={events.isFetchingNextPage}
        mobileSkipEmpty
        exportable={{
          fileName: `${shortId} olayları`,
          loadAll: (load) =>
            loadEveryPage(load, async (pageToken, signal) => {
              const { message } = await org.transport.unary(
                IssueService.method.listIssueEvents,
                signal,
                undefined,
                undefined,
                { issueId, query, pageSize: 100, pageToken },
              );
              return { rows: message.events, next: message.nextPageToken };
            }),
          maxRows: maxExportRows,
        }}
        toolbar={
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setQuery(draft.trim());
            }}
          >
            <SearchInput
              value={draft}
              onValueChange={(v) => {
                setDraft(v);
                if (v === "") setQuery("");
              }}
              placeholder="environment:production customer:sivas-belediyesi release:1.4.2 browser:Chrome*"
              aria-label="Olaylarda ara"
              className="font-mono [&_input]:placeholder:font-sans"
            />
          </form>
        }
        renderLink={(ev, props) => (
          <Link
            to="/o/$org/issues/$issueId"
            params={{ org: org.slug, issueId: shortId }}
            search={{ event: ev.id }}
            {...props}
          />
        )}
      />
    </div>
  );
}
