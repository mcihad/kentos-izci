import { useQuery } from "@connectrpc/connect-query";
import { MultiSelectButton } from "@kentos/components/common/combobox";
import { FilterBar } from "@kentos/components/common/filter-bar";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { CalendarClockIcon, FolderIcon } from "lucide-react";
import type { ReactNode } from "react";
import { ProjectService } from "@/gen/izci/api/v1/project_pb";
import { periodKey, periodKeys, periods } from "@/lib/labels";

const noFacets = { facets: [], values: {}, onValuesChange: () => {} };

/**
 * The search field above a list, with `children` (a sort, a period) beside it:
 * the kit's FilterBar without facets. It asks the server once typing pauses.
 */
export function ListSearch({
  value,
  onChange,
  placeholder,
  label,
  children,
}: {
  value: string;
  onChange: (query: string) => void;
  /** What the search looks in: "Ad ya da e-posta". */
  placeholder: string;
  /** The field's name for screen readers: "Kullanıcı ara". */
  label: string;
  children?: ReactNode;
}) {
  return (
    <FilterBar
      {...noFacets}
      search={value}
      onSearchChange={(q) => onChange(q.trim())}
      searchDelay={300}
      searchPlaceholder={placeholder}
      searchLabel={label}
      searchMaxLength={200}
    >
      {children}
    </FilterBar>
  );
}

/** Period picker bound to a URL key such as "24h" or "14d". */
export function PeriodSelect({
  value,
  onChange,
  exclude = [],
  className,
}: {
  value: string;
  onChange: (key: string) => void;
  exclude?: string[];
  className?: string;
}) {
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger size="sm" className={className} aria-label="Dönem">
        <CalendarClockIcon className="size-3.5 text-muted-foreground" />
        <SelectValue />
      </SelectTrigger>
      <SelectContent align="end">
        {periods
          .filter((p) => !exclude.includes(periodKey(p.value)))
          .map((p) => (
            <SelectItem key={p.value} value={periodKey(p.value)}>
              {p.label}
            </SelectItem>
          ))}
      </SelectContent>
    </Select>
  );
}

export function parsePeriod(key: string | undefined, fallback: string) {
  const k = key && key in periodKeys ? key : fallback;
  return { key: k, value: periodKeys[k] ?? periodKeys[fallback] };
}

/** Multi-select of projects; an empty selection means all projects. */
export function ProjectFilter({ value, onChange }: { value: string[]; onChange: (slugs: string[]) => void }) {
  const projects = useQuery(ProjectService.method.listProjects, {}, { staleTime: 60_000 });
  return (
    <MultiSelectButton
      label="Proje"
      allLabel="Tüm projeler"
      countLabel={(n) => `${n} proje`}
      icon={FolderIcon}
      options={(projects.data?.projects ?? []).map((p) => ({
        value: p.slug,
        label: p.name,
        description: p.slug,
      }))}
      loading={projects.isPending}
      // Phones: the size of the selects beside it.
      className="max-md:data-[size=sm]:text-base"
      value={value}
      onValueChange={onChange}
    />
  );
}

/** Picker of one project; "" means all projects. */
export function ProjectSelect({ value, onChange }: { value: string; onChange: (slug: string) => void }) {
  const projects = useQuery(ProjectService.method.listProjects, {}, { staleTime: 60_000 });
  return (
    <Select value={value || "*"} onValueChange={(v) => onChange(v === "*" ? "" : v)}>
      <SelectTrigger size="sm" aria-label="Proje">
        <FolderIcon className="size-3.5 text-muted-foreground" />
        <SelectValue />
      </SelectTrigger>
      <SelectContent align="end">
        <SelectItem value="*">Tüm projeler</SelectItem>
        {projects.data?.projects.map((p) => (
          <SelectItem key={p.id} value={p.slug}>
            {p.name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
