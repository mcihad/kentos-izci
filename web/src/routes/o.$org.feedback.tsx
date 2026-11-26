import { useQuery } from "@connectrpc/connect-query";
import { SearchInput } from "@kentos/components/common/input-group";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { createFileRoute } from "@tanstack/react-router";
import { MessageSquareTextIcon } from "lucide-react";
import { useState } from "react";
import { gutter, Page } from "@/components/app/page";
import { FeedbackList } from "@/components/feedback/feedback-list";
import { ProjectService } from "@/gen/izci/api/v1/project_pb";

type Search = { project?: string; q?: string };

export const Route = createFileRoute("/o/$org/feedback")({
  validateSearch: (s: Record<string, unknown>): Search => ({
    project: typeof s.project === "string" ? s.project : undefined,
    q: typeof s.q === "string" && s.q ? s.q : undefined,
  }),
  component: FeedbackPage,
});

function FeedbackPage() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const projects = useQuery(ProjectService.method.listProjects, {});
  const [draft, setDraft] = useState(search.q ?? "");
  return (
    <Page
      icon={MessageSquareTextIcon}
      title="Geri bildirim"
      description="Kullanıcıların uygulamalardan yazdıkları"
      filters={
        <Select
          value={search.project ?? "all"}
          onValueChange={(v) =>
            void navigate({ search: (p) => ({ ...p, project: v === "all" ? undefined : v }) })
          }
        >
          <SelectTrigger size="sm" className="w-44 text-sm" aria-label="Proje">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">Tüm projeler</SelectItem>
            {projects.data?.projects.map((p) => (
              <SelectItem key={p.slug} value={p.slug}>
                {p.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      }
    >
      <div className={gutter}>
        <div className="card overflow-hidden max-sm:-mx-4 max-sm:rounded-none max-sm:border-x-0">
          <form
            className="border-b px-4 py-3"
            onSubmit={(e) => {
              e.preventDefault();
              void navigate({ search: (p) => ({ ...p, q: draft.trim() || undefined }) });
            }}
          >
            <SearchInput
              value={draft}
              onValueChange={(v) => {
                setDraft(v);
                if (v === "") void navigate({ search: (p) => ({ ...p, q: undefined }) });
              }}
              placeholder="Mesajda, adda ya da e-postada ara"
              aria-label="Geri bildirimlerde ara"
            />
          </form>
          <div className="px-4 sm:px-(--card-p)">
            <FeedbackList project={search.project} query={search.q} />
          </div>
        </div>
      </div>
    </Page>
  );
}
