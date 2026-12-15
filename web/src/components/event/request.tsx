import { CodeBlock } from "@kentos/components/common/code-block";
import { copyText } from "@kentos/components/common/copy-button";
import { DescriptionItem, DescriptionList } from "@kentos/components/common/description-list";
import type { Language } from "@kentos/components/lib/highlight";
import { Badge } from "@kentos/components/ui/badge";
import { Button } from "@kentos/components/ui/button";
import { TerminalIcon } from "lucide-react";
import type { Request } from "@/gen/izci/ingest/v1/event_pb";
import { formatBytes } from "@/lib/format";

const filtered = "[Filtered]";

function quote(s: string): string {
  return `'${s.replaceAll("'", "'\\''")}'`;
}

/** Builds a cURL command that repeats the request (without scrubbed values). */
export function toCurl(r: Request): string {
  const url = quote(r.url + (r.queryString && !r.url.includes("?") ? `?${r.queryString}` : ""));
  const lines = [r.method && r.method !== "GET" ? `curl -X ${r.method} ${url}` : `curl ${url}`];
  for (const h of r.headers) {
    if (h.value === filtered || h.name.toLowerCase() === "content-length") continue;
    lines.push(`  -H ${quote(`${h.name}: ${h.value}`)}`);
  }
  if (r.body) lines.push(`  --data-raw ${quote(r.body)}`);
  return lines.join(" \\\n");
}

function pretty(body: string): { code: string; language?: Language } {
  try {
    return { code: JSON.stringify(JSON.parse(body), null, 2), language: "json" };
  } catch {
    return { code: body };
  }
}

/** Names and values as the client sent them; names may repeat. */
function Table({ title, rows }: { title: string; rows: [string, string][] }) {
  return (
    <div>
      <h4 className="mb-1.5 text-sm text-muted-foreground">{title}</h4>
      <DescriptionList divided labelWidth="12rem" className="rounded-lg border px-3.5">
        {rows.map(([k, v], i) => (
          <DescriptionItem
            // biome-ignore lint/suspicious/noArrayIndexKey: repeated header names are allowed
            key={`${k}-${i}`}
            label={<span className="font-mono text-xs">{k}</span>}
            mono
          >
            {v === filtered ? (
              <Badge size="sm" variant="secondary" className="font-sans">
                gizlendi
              </Badge>
            ) : (
              v
            )}
          </DescriptionItem>
        ))}
      </DescriptionList>
    </div>
  );
}

export function RequestView({ request: r }: { request: Request }) {
  const query = r.queryString ? [...new URLSearchParams(r.queryString).entries()] : [];
  const body = r.body ? pretty(r.body) : undefined;
  return (
    <div className="grid grid-cols-1 gap-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <p className="min-w-0 font-mono text-sm [overflow-wrap:anywhere]">
          {r.method ? <span className="mr-2 font-semibold">{r.method}</span> : null}
          {r.url}
        </p>
        <Button
          variant="outline"
          size="sm"
          onClick={() => void copyText(toCurl(r), "cURL komutu kopyalandı")}
        >
          <TerminalIcon className="size-4" />
          cURL olarak kopyala
        </Button>
      </div>
      {r.route ? (
        <p className="-mt-2 text-sm text-muted-foreground">
          Rota <span className="font-mono text-foreground">{r.route}</span>
        </p>
      ) : null}
      {query.length > 0 ? <Table title="Sorgu parametreleri" rows={query} /> : null}
      {r.headers.length > 0 ? (
        <Table title="Başlıklar" rows={r.headers.map((h) => [h.name, h.value])} />
      ) : null}
      {Object.keys(r.cookies).length > 0 ? <Table title="Çerezler" rows={Object.entries(r.cookies)} /> : null}
      {body ? (
        <div>
          <h4 className="mb-1.5 text-sm text-muted-foreground">
            Gövde {r.bodySize > 0n ? <span className="tabular">({formatBytes(r.bodySize)})</span> : null}
          </h4>
          <CodeBlock code={body.code} language={body.language} lineNumbers={false} maxHeight="20rem" />
        </div>
      ) : null}
      {Object.keys(r.env).length > 0 ? <Table title="Sunucu ortamı" rows={Object.entries(r.env)} /> : null}
    </div>
  );
}
