import { createConnectQueryKey, useInfiniteQuery, useMutation, useQuery } from "@connectrpc/connect-query";
import { type DataColumn, DataTable } from "@kentos/components/common/data-table";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { RecordList, RecordRow } from "@kentos/components/common/record-list";
import { Button } from "@kentos/components/ui/button";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Trash2Icon } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { SettingsSection, TabHeader } from "@/components/app/settings";
import { RelativeTime } from "@/components/common/relative-time";
import { EmptyState, ErrorState } from "@/components/common/states";
import { ToneBadge } from "@/components/issue/badges";
import { type Project, ProjectService } from "@/gen/izci/api/v1/project_pb";
import {
  type ArtifactBundle,
  ArtifactFileKind,
  type DebugFile,
  DebugFileKind,
  SymbolService,
} from "@/gen/izci/api/v1/symbol_pb";
import { failWith } from "@/lib/errors";
import { formatBytes, toDate } from "@/lib/format";
import { useOrg } from "@/lib/org";
import { canAdmin } from "@/lib/session";
import { SnippetTabs } from "./snippet-tabs";
import type { Snippet } from "./snippets";

function guides(base: string, org: string, project: string): Snippet[] {
  return [
    {
      id: "vite",
      label: "Vite",
      language: "ts",
      intro:
        "Derleme sırasında kaynak eşlemelerini yükler ve betiklere debug kimliği ekler; sürüm adı vermek zorunlu değildir.",
      code: `// vite.config.ts (npm i -D @sentry/vite-plugin)
import { sentryVitePlugin } from "@sentry/vite-plugin";

export default defineConfig({
  build: { sourcemap: "hidden" },
  plugins: [
    sentryVitePlugin({
      url: "${base}",
      org: "${org}",
      project: "${project}",
      authToken: process.env.SENTRY_AUTH_TOKEN,
      sourcemaps: { filesToDeleteAfterUpload: ["dist/**/*.map"] },
    }),
  ],
});`,
    },
    {
      id: "webpack",
      label: "webpack",
      language: "js",
      intro: "Next.js, Create React App ve diğer webpack projelerinde aynı ayarlar geçerlidir.",
      code: `// webpack.config.js (npm i -D @sentry/webpack-plugin)
const { sentryWebpackPlugin } = require("@sentry/webpack-plugin");

module.exports = {
  devtool: "hidden-source-map",
  plugins: [
    sentryWebpackPlugin({
      url: "${base}",
      org: "${org}",
      project: "${project}",
      authToken: process.env.SENTRY_AUTH_TOKEN,
    }),
  ],
};`,
    },
    {
      id: "cli",
      label: "sentry-cli",
      language: "bash",
      intro: "Derlemeden sonra, yayından önce çalıştırın. inject komutu betiklere debug kimliği ekler.",
      code: `export SENTRY_URL=${base}
export SENTRY_AUTH_TOKEN=izk_…
sentry-cli sourcemaps inject ./dist
sentry-cli sourcemaps upload --org ${org} --project ${project} ./dist`,
    },
    {
      id: "flutter",
      label: "Flutter",
      language: "yaml",
      intro:
        "--obfuscate ve --split-debug-info ile derlenen uygulamaların yığın izleri ve hata türleri, sembol dosyaları ve karıştırma haritasıyla çözülür.",
      code: `# pubspec.yaml (dev_dependencies: sentry_dart_plugin)
sentry:
  url: ${base}
  org: ${org}
  project: ${project}
  auth_token: izk_…   # ya da SENTRY_AUTH_TOKEN ortam değişkeni
  upload_debug_symbols: true
  symbols_path: build/debug-info
  dart_symbol_map_path: build/app/obfuscation.map.json

# Derleme ve yükleme:
# flutter build apk --obfuscate --split-debug-info=build/debug-info \\
#   --extra-gen-snapshot-options=--save-obfuscation-map=build/app/obfuscation.map.json
# dart run sentry_dart_plugin`,
    },
  ];
}

const fileKindLabels: Record<ArtifactFileKind, string> = {
  [ArtifactFileKind.UNSPECIFIED]: "Dosya",
  [ArtifactFileKind.MINIFIED_SOURCE]: "Betik",
  [ArtifactFileKind.SOURCE_MAP]: "Kaynak eşlemesi",
  [ArtifactFileKind.SOURCE]: "Kaynak",
};

const debugKindLabels: Record<DebugFileKind, string> = {
  [DebugFileKind.UNSPECIFIED]: "Sembol dosyası",
  [DebugFileKind.ELF]: "ELF sembolleri",
  [DebugFileKind.MACHO]: "Mach-O dSYM",
  [DebugFileKind.DART_SYMBOL_MAP]: "Dart karıştırma haritası",
};

type Deleting = { kind: "bundle"; bundle: ArtifactBundle } | { kind: "file"; file: DebugFile };

/** Source maps and debug files: how to upload them, and what is uploaded. */
export function ProjectSymbols({ project }: { project: Project }) {
  const org = useOrg();
  const admin = canAdmin(org.role);
  const qc = useQueryClient();
  const ep = useQuery(ProjectService.method.getIngestEndpoints, { project: project.slug });
  const [deleting, setDeleting] = useState<Deleting>();
  const bundles = useInfiniteQuery(
    SymbolService.method.listArtifactBundles,
    { project: project.slug, pageSize: 20, pageToken: "" },
    { pageParamKey: "pageToken", getNextPageParam: (last) => last.nextPageToken || undefined },
  );
  const files = useInfiniteQuery(
    SymbolService.method.listDebugFiles,
    { project: project.slug, pageSize: 20, pageToken: "" },
    { pageParamKey: "pageToken", getNextPageParam: (last) => last.nextPageToken || undefined },
  );
  const refresh = () => {
    void qc.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: SymbolService,
        transport: org.transport,
        cardinality: undefined,
      }),
    });
  };
  const onDone = (msg: string) => () => {
    toast.success(msg);
    setDeleting(undefined);
    refresh();
  };
  const deleteBundle = useMutation(SymbolService.method.deleteArtifactBundle, {
    onSuccess: onDone("Paket silindi"),
  });
  const deleteFile = useMutation(SymbolService.method.deleteDebugFile, {
    onSuccess: onDone("Sembol dosyası silindi"),
  });
  const bundleRows = bundles.data?.pages.flatMap((p) => p.bundles) ?? [];
  const fileRows = files.data?.pages.flatMap((p) => p.files) ?? [];

  return (
    <div className="grid grid-cols-1 gap-10 py-6 *:min-w-0 md:py-8">
      <div className="max-w-6xl">
        <SettingsSection
          title="Yükleme"
          description={
            <>
              Küçültülmüş JavaScript ve karıştırılmış Flutter kodunun yığın izleri, yüklediğiniz dosyalarla
              özgün dosya, satır ve fonksiyon adlarına çevrilir. Sentry'nin derleme eklentileri ve sentry-cli
              olduğu gibi çalışır; anahtar olarak{" "}
              <Link
                from="/o/$org/projects/$slug"
                search={{ tab: "keys" }}
                className="text-foreground underline underline-offset-4"
              >
                yükleme izinli bir API anahtarı
              </Link>{" "}
              verin.
            </>
          }
        >
          {ep.data ? (
            <SnippetTabs
              label="Araç"
              snippets={guides(ep.data.baseUrl, org.slug, project.slug)}
              initial={project.platform === "dart" ? "flutter" : "vite"}
            />
          ) : (
            <Skeleton className="h-64 w-full" />
          )}
        </SettingsSection>
      </div>

      <section className="grid grid-cols-1 gap-5 *:min-w-0">
        <TabHeader
          title="Kaynak eşleme paketleri"
          description="Derleme eklentilerinin ve sentry-cli'nin yüklediği betikler ve eşlemeleri."
        />
        {bundles.isPending ? (
          <Skeleton className="h-32 w-full" />
        ) : bundles.error ? (
          <ErrorState error={bundles.error} onRetry={() => void bundles.refetch()} />
        ) : bundleRows.length === 0 ? (
          <EmptyState title="Henüz kaynak eşlemesi yüklenmedi" className="rounded-lg border">
            Derleme eklentisi ya da sentry-cli ilk yüklemeyi yaptığında paketler burada listelenir.
          </EmptyState>
        ) : (
          <>
            <RecordList aria-label="Kaynak eşleme paketleri">
              {bundleRows.map((b) => (
                <BundleRow
                  key={b.id}
                  bundle={b}
                  onDelete={admin ? () => setDeleting({ kind: "bundle", bundle: b }) : undefined}
                />
              ))}
            </RecordList>
            {bundles.hasNextPage ? (
              <div>
                <Button
                  variant="outline"
                  size="sm"
                  loading={bundles.isFetchingNextPage}
                  onClick={() => void bundles.fetchNextPage()}
                >
                  Daha fazla paket göster
                </Button>
              </div>
            ) : null}
          </>
        )}
      </section>

      <section className="grid grid-cols-1 gap-5 *:min-w-0">
        <TabHeader
          title="Sembol dosyaları"
          description="Derlenmiş mobil ve masaüstü uygulamaların yığın izlerini çözen dosyalar."
        />
        <DataTable
          caption="Sembol dosyaları"
          columns={fileColumns(admin ? (file) => setDeleting({ kind: "file", file }) : undefined)}
          rows={fileRows}
          getRowId={(f) => f.id}
          itemLabel="dosya"
          manual
          loading={files.isPending}
          error={
            files.error ? <ErrorState error={files.error} onRetry={() => void files.refetch()} /> : undefined
          }
          empty={
            <EmptyState title="Henüz sembol dosyası yüklenmedi">
              Flutter uygulamasını --split-debug-info ile derleyip sentry_dart_plugin ya da sentry-cli
              debug-files upload ile yüklediğinizde burada listelenir.
            </EmptyState>
          }
          onLoadMore={files.hasNextPage ? () => void files.fetchNextPage() : undefined}
          loadingMore={files.isFetchingNextPage}
        />
      </section>

      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(v) => !v && setDeleting(undefined)}
        tone="danger"
        icon={Trash2Icon}
        title={deleting?.kind === "file" ? "Sembol dosyası silinsin mi?" : "Paket silinsin mi?"}
        description={
          deleting?.kind === "file" ? (
            <>
              <strong className="text-foreground">{deleting.file.name}</strong> silinince bu derlemeden gelen
              yeni hataların yığın izleri çözülmez. Kayıtlı hatalar değişmez.
            </>
          ) : deleting?.kind === "bundle" ? (
            <>
              {deleting.bundle.release ? (
                <strong className="text-foreground">{deleting.bundle.release}</strong>
              ) : (
                "Bu"
              )}{" "}
              paketi silinince bu dosyalarla gelen yeni hataların yığın izleri çözülmez. Kayıtlı hatalar
              değişmez.
            </>
          ) : null
        }
        confirmLabel="Sil"
        pendingLabel="Siliniyor…"
        onConfirm={() => {
          if (deleting?.kind === "bundle")
            return deleteBundle
              .mutateAsync({ project: project.slug, id: deleting.bundle.id })
              .catch(failWith);
          if (deleting?.kind === "file")
            return deleteFile.mutateAsync({ project: project.slug, id: deleting.file.id }).catch(failWith);
          return undefined;
        }}
      />
    </div>
  );
}

function DeleteButton({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <Button
      variant="ghost"
      size="icon-sm"
      className="text-muted-foreground"
      aria-label={label}
      onClick={onClick}
    >
      <Trash2Icon />
    </Button>
  );
}

function fileColumns(onDelete?: (file: DebugFile) => void): DataColumn<DebugFile>[] {
  const columns: DataColumn<DebugFile>[] = [
    {
      id: "name",
      header: "Dosya",
      hideable: false,
      value: (f) => (f.arch ? `${f.name} (${f.arch})` : f.name),
      cell: (f) => (
        <span className="block font-mono text-sm [overflow-wrap:anywhere]">
          {f.name}
          {f.arch ? <span className="block font-normal text-muted-foreground text-xs">{f.arch}</span> : null}
        </span>
      ),
    },
    {
      id: "kind",
      header: "Tür",
      hideable: false,
      mobile: "subtitle",
      value: (f) => debugKindLabels[f.kind],
    },
    {
      id: "debug-id",
      header: "Debug kimliği",
      hideable: false,
      className: "font-mono text-xs text-muted-foreground",
      value: (f) => f.debugId,
    },
    {
      id: "size",
      header: "Boyut",
      hideable: false,
      align: "end",
      value: (f) => f.sizeBytes,
      cell: (f) => formatBytes(f.sizeBytes),
    },
    {
      id: "created",
      header: "Yüklendi",
      hideable: false,
      align: "end",
      value: (f) => toDate(f.createdAt),
      cell: (f) => <RelativeTime value={f.createdAt} className="text-muted-foreground" />,
    },
    {
      id: "used",
      header: "Son kullanım",
      hideable: false,
      align: "end",
      value: (f) => toDate(f.lastUsedAt),
      cell: (f) => (
        <span className="text-muted-foreground">
          {f.lastUsedAt ? <RelativeTime value={f.lastUsedAt} /> : "henüz yok"}
        </span>
      ),
    },
  ];
  if (onDelete) {
    columns.push({
      id: "actions",
      header: "İşlemler",
      hideable: false,
      align: "end",
      width: "3.5rem",
      mobile: "trailing",
      cell: (f) => <DeleteButton label={`${f.name} dosyasını sil`} onClick={() => onDelete(f)} />,
    });
  }
  return columns;
}

function BundleRow({ bundle: b, onDelete }: { bundle: ArtifactBundle; onDelete?: () => void }) {
  const shown = b.files.slice(0, 4);
  return (
    <RecordRow
      title={b.release ? <span className="font-mono">{b.release}</span> : "Sürümsüz paket"}
      badge={
        <>
          {b.dist ? <ToneBadge tone="neutral">{b.dist}</ToneBadge> : null}
          {b.files.some((f) => f.debugId) ? <ToneBadge tone="info">debug kimlikli</ToneBadge> : null}
        </>
      }
      description={
        <>
          {b.fileCount} dosya, {formatBytes(b.sizeBytes)}, <RelativeTime value={b.createdAt} /> yüklendi,{" "}
          {b.lastUsedAt ? (
            <>
              son kullanım <RelativeTime value={b.lastUsedAt} />
            </>
          ) : (
            "henüz kullanılmadı"
          )}
        </>
      }
      actions={onDelete ? <DeleteButton label="Paketi sil" onClick={onDelete} /> : null}
    >
      <ul className="grid gap-0.5">
        {shown.map((f) => (
          <li key={f.url} className="flex min-w-0 items-baseline gap-2 text-xs">
            <span className="w-24 shrink-0 text-muted-foreground">{fileKindLabels[f.kind]}</span>
            <span className="min-w-0 truncate font-mono">{f.url}</span>
          </li>
        ))}
        {b.fileCount > shown.length ? (
          <li className="text-muted-foreground text-xs">ve {b.fileCount - shown.length} dosya daha</li>
        ) : null}
      </ul>
    </RecordRow>
  );
}
