import { useMutation, useQuery } from "@connectrpc/connect-query";
import { SecretValue } from "@kentos/components/common/copy-button";
import { Field } from "@kentos/components/common/field";
import { Button } from "@kentos/components/ui/button";
import { Skeleton } from "@kentos/components/ui/skeleton";
import { Link, useNavigate } from "@tanstack/react-router";
import { SendIcon } from "lucide-react";
import { toast } from "sonner";
import { SettingsBody, SettingsSection } from "@/components/app/settings";
import { type Project, ProjectService } from "@/gen/izci/api/v1/project_pb";
import { errorMessage } from "@/lib/errors";
import { useOrg } from "@/lib/org";
import { canWrite } from "@/lib/session";
import { SnippetTabs } from "./snippet-tabs";
import { setupSnippets } from "./snippets";

/** The snippet that fits the platform chosen for the project. */
const snippetOf: Record<string, string> = {
  go: "go",
  dotnet: "dotnet",
  node: "node",
  javascript: "browser",
  python: "python",
  flutter: "flutter",
};

export function ProjectSetup({ project }: { project: Project }) {
  const org = useOrg();
  const navigate = useNavigate();
  const ep = useQuery(ProjectService.method.getIngestEndpoints, { project: project.slug });
  const test = useMutation(ProjectService.method.sendTestEvent, {
    onSuccess: (res) =>
      toast.success("Test olayı alındı", {
        description: res.issueShortId ? `${res.issueShortId} hatası altında gruplandı.` : undefined,
        action: res.issueShortId
          ? {
              label: "Aç",
              onClick: () =>
                void navigate({
                  to: "/o/$org/issues/$issueId",
                  params: { org: org.slug, issueId: res.issueShortId },
                }),
            }
          : undefined,
      }),
    onError: (err) => toast.error(errorMessage(err)),
  });
  if (!ep.data) return <Skeleton className="my-6 h-72 w-full max-w-6xl" />;

  return (
    <SettingsBody>
      <SettingsSection
        title="Bağlantı bilgileri"
        description="Uygulamanızın ve SDK'ların olayları göndereceği adresler."
        labels="start"
        columns={1}
      >
        <Field label="Adres">
          <SecretValue value={ep.data.baseUrl} />
        </Field>
        <Field label="gRPC hedefi">
          <SecretValue value={ep.data.grpcTarget} />
        </Field>
        <Field label="Sentry DSN">
          <SecretValue value={ep.data.sentryDsnTemplate.replace("<key>", "<anahtar>")} />
        </Field>
        <p className="text-muted-foreground text-sm leading-relaxed">
          Kodlarda geçen <code className="font-mono text-xs">&lt;anahtar&gt;</code> ve{" "}
          <code className="font-mono text-xs">IZCI_KEY</code> yerine{" "}
          <Link
            from="/o/$org/projects/$slug"
            search={{ tab: "keys" }}
            className="text-foreground underline underline-offset-4"
          >
            Anahtarlar
          </Link>{" "}
          sekmesinde oluşturduğunuz, <code className="font-mono text-xs">izk_</code> ile başlayan anahtarı
          kullanın.
        </p>
      </SettingsSection>

      <SettingsSection
        title="Uygulamanıza ekleyin"
        description="Dilinizi seçip kodu kopyalayın; sonra bir test olayıyla bağlantıyı sınayın."
        actions={
          canWrite(org.role) ? (
            <Button
              variant="outline"
              size="sm"
              onClick={() => test.mutate({ project: project.slug })}
              loading={test.isPending}
              loadingText="Gönderiliyor…"
            >
              <SendIcon className="size-4" />
              Test olayı gönder
            </Button>
          ) : null
        }
      >
        <SnippetTabs
          label="Dil"
          snippets={setupSnippets(ep.data)}
          initial={snippetOf[project.platform] ?? "curl"}
        />
        <p className="text-muted-foreground text-sm leading-relaxed">
          Küçültülmüş JavaScript ya da karıştırılmış Flutter kodunun yığın izlerini okunur yapmak için{" "}
          <Link
            from="/o/$org/projects/$slug"
            search={{ tab: "symbols" }}
            className="text-foreground underline underline-offset-4"
          >
            Kaynak eşlemeleri
          </Link>{" "}
          sekmesine bakın.
        </p>
      </SettingsSection>
    </SettingsBody>
  );
}
