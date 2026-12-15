import { RecordList, RecordRow } from "@kentos/components/common/record-list";
import { Button } from "@kentos/components/ui/button";
import { DownloadIcon, FileIcon, FileTextIcon } from "lucide-react";
import type { EventAttachment } from "@/gen/izci/api/v1/event_pb";
import { formatBytes } from "@/lib/format";

const images = ["image/png", "image/jpeg", "image/gif", "image/webp"];
const texts = ["text/plain", "application/json"];

/** What an attachment is, in the words of the UI. */
function kind(a: EventAttachment): string {
  switch (a.attachmentType) {
    case "event.view_hierarchy":
      return "Görünüm hiyerarşisi";
    case "event.minidump":
      return "Minidump";
    case "event.applecrashreport":
      return "Apple çökme raporu";
  }
  if (images.includes(a.contentType)) return "Görsel";
  if (texts.includes(a.contentType)) return "Metin";
  return a.contentType;
}

function DownloadButton({ file }: { file: EventAttachment }) {
  return (
    <Button asChild variant="ghost" size="icon-sm">
      <a href={`${file.url}?download=1`} aria-label={`${file.name} indir`}>
        <DownloadIcon />
      </a>
    </Button>
  );
}

/**
 * Files sent with the event. Images show inline; text opens in a new tab;
 * everything else downloads (the server never renders HTML or scripts).
 */
export function Attachments({ files }: { files: EventAttachment[] }) {
  const shots = files.filter((f) => images.includes(f.contentType));
  const others = files.filter((f) => !images.includes(f.contentType));
  return (
    <div className="grid gap-4">
      {shots.length > 0 ? (
        <div className="flex flex-wrap gap-3">
          {shots.map((f) => (
            <figure key={f.id} className="w-[min(100%,15rem)]">
              <a
                href={f.url}
                target="_blank"
                rel="noreferrer"
                className="block overflow-hidden rounded-md border bg-muted/40"
              >
                <img src={f.url} alt={f.name} loading="lazy" className="max-h-72 w-full object-contain" />
              </a>
              <figcaption className="mt-1.5 flex items-center justify-between gap-2 text-xs text-muted-foreground">
                <span className="truncate font-mono" title={f.name}>
                  {f.name}
                </span>
                <DownloadButton file={f} />
              </figcaption>
            </figure>
          ))}
        </div>
      ) : null}
      {others.length > 0 ? (
        <RecordList aria-label="Dosyalar">
          {others.map((f) => {
            const text = texts.includes(f.contentType);
            const Icon = text ? FileTextIcon : FileIcon;
            return (
              <RecordRow
                key={f.id}
                leading={<Icon className="size-4 text-muted-foreground" />}
                title={
                  text ? (
                    <a href={f.url} target="_blank" rel="noreferrer" className="font-mono hover:underline">
                      {f.name}
                    </a>
                  ) : (
                    <span className="font-mono">{f.name}</span>
                  )
                }
                description={`${kind(f)}, ${formatBytes(f.sizeBytes)}`}
                actions={<DownloadButton file={f} />}
              />
            );
          })}
        </RecordList>
      ) : null}
    </div>
  );
}
