import { SearchInput } from "@kentos/components/common/input-group";
import { createFileRoute } from "@tanstack/react-router";
import { MessageSquareTextIcon } from "lucide-react";
import { useState } from "react";
import { ProjectSelect } from "@/components/app/filters";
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
  const [draft, setDraft] = useState(search.q ?? "");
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
          <div className="px-(--card-p)">
            <FeedbackList project={search.project} query={search.q} />
          </div>
        </div>
      </div>
    </Page>
  );
}
