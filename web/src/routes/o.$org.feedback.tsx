import { createFileRoute } from "@tanstack/react-router";
import { MessageSquareTextIcon } from "lucide-react";
import { ListSearch, ProjectSelect } from "@/components/app/filters";
import { gutter, Page } from "@/components/app/page";
import { FeedbackList } from "@/components/feedback/feedback-list";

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
  return (
    <Page
      icon={MessageSquareTextIcon}
      title="Geri bildirim"
      description="Kullanıcıların uygulamalardan yazdıkları"
      filters={
        <ProjectSelect
          value={search.project ?? ""}
          onChange={(v) => void navigate({ search: (p) => ({ ...p, project: v || undefined }) })}
        />
      }
    >
      <div className={gutter}>
        <div className="card overflow-hidden max-sm:-mx-4 max-sm:rounded-none max-sm:border-x-0">
          <div className="border-b px-(--card-p) py-3">
            <ListSearch
              value={search.q ?? ""}
              onChange={(q) => void navigate({ search: (p) => ({ ...p, q: q || undefined }), replace: true })}
              placeholder="Mesajda, adda ya da e-postada ara"
              label="Geri bildirimlerde ara"
            />
          </div>
          <div className="px-(--card-p)">
            <FeedbackList project={search.project} query={search.q} />
          </div>
        </div>
      </div>
    </Page>
  );
}
