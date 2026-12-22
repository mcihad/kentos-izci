import { clone, create } from "@bufbuild/protobuf";
import { useMutation } from "@connectrpc/connect-query";
import { ConfirmDialog } from "@kentos/components/common/dialogs";
import { Field } from "@kentos/components/common/field";
import { Button } from "@kentos/components/ui/button";
import { Input } from "@kentos/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kentos/components/ui/select";
import { useNavigate } from "@tanstack/react-router";
import { Trash2Icon } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import {
  DangerSection,
  SettingsBody,
  SettingsForm,
  SettingsSave,
  SettingsSection,
} from "@/components/app/settings";
import { Role } from "@/gen/izci/api/v1/common_pb";
import { type Project, ProjectService, ProjectSettingsSchema } from "@/gen/izci/api/v1/project_pb";
import { errorMessage, failWith } from "@/lib/errors";
import { useOrg } from "@/lib/org";
import { platformOptions } from "@/lib/platforms";
import { canAdmin } from "@/lib/session";
import { useInvalidateProjects, useUpdateProject } from "./use-project";

export function ProjectGeneral({ project }: { project: Project }) {
  const org = useOrg();
  const admin = canAdmin(org.role);
  const update = useUpdateProject();
  const [name, setName] = useState(project.name);
  const [platform, setPlatform] = useState(project.platform || "other");
  const [rate, setRate] = useState(
    project.settings?.rateLimitPerMinute ? String(project.settings.rateLimitPerMinute) : "",
  );
  const [deleting, setDeleting] = useState(false);

  return (
    <SettingsBody>
      <SettingsForm
        onSubmit={(e) => {
          e.preventDefault();
          const settings = clone(ProjectSettingsSchema, project.settings ?? create(ProjectSettingsSchema));
          settings.rateLimitPerMinute = Number(rate) || 0;
          update.mutate({
            slug: project.slug,
            name,
            platform: platform === "other" ? "" : platform,
            settings,
          });
        }}
      >
        <SettingsSection
          title="Proje"
          description="Listelerde, bildirimlerde ve hata kimliklerinde görünür."
          columns={2}
        >
          <Field label="Proje adı" htmlFor="p-name" hint="Değiştirmek bağlantıları bozmaz.">
            <Input
              id="p-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              disabled={!admin}
              required
            />
          </Field>
          <Field label="Kısa ad" hint="Hata kimliklerinin başı; değiştirilemez.">
            <Input value={project.slug} disabled className="font-mono text-sm" />
          </Field>
          <Field label="Platform" span="full" htmlFor="p-platform">
            <Select value={platform} onValueChange={setPlatform} disabled={!admin}>
              <SelectTrigger id="p-platform" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {platformOptions.map((p) => (
                  <SelectItem key={p.value} value={p.value}>
                    {p.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </SettingsSection>
        <SettingsSection
          title="Hız sınırı"
          description="Bir hata döngüye girdiğinde projenin aylık kotayı tüketmesini önler."
          columns={2}
        >
          <Field
            label="Dakikalık olay sınırı"
            span="full"
            htmlFor="p-rate"
            hint="Boş ya da 0: yalnızca organizasyon kotası uygulanır."
          >
            <Input
              id="p-rate"
              type="number"
              min={0}
              value={rate}
              onChange={(e) => setRate(e.target.value)}
              disabled={!admin}
            />
          </Field>
        </SettingsSection>
        {admin ? <SettingsSave mutation={update} /> : null}
      </SettingsForm>

      {org.role === Role.OWNER ? (
        <DangerSection
          title="Projeyi sil"
          action={
            <Button variant="destructive" size="sm" onClick={() => setDeleting(true)}>
              Projeyi sil
            </Button>
          }
        >
          Projenin tüm hataları, olayları ve anahtarları kalıcı olarak silinir. Anahtarlarla gelen olaylar
          hemen reddedilir.
        </DangerSection>
      ) : null}
      <DeleteProjectDialog project={project} open={deleting} onOpenChange={setDeleting} />
    </SettingsBody>
  );
}

function DeleteProjectDialog({
  project,
  open,
  onOpenChange,
}: {
  project: Project;
  open: boolean;
  onOpenChange: (v: boolean) => void;
}) {
  const org = useOrg();
  const navigate = useNavigate();
  const invalidate = useInvalidateProjects();
  const del = useMutation(ProjectService.method.deleteProject, {
    onSuccess: () => {
      toast.success(`${project.name} silindi`);
      void invalidate();
      void navigate({ to: "/o/$org/projects", params: { org: org.slug }, ignoreBlocker: true });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      tone="danger"
      icon={Trash2Icon}
      title={`${project.name} silinsin mi?`}
      description="Projenin bütün olayları, hataları, anahtarları, sürümleri ve kaynak eşlemeleri kalıcı olarak silinir. Bu işlem geri alınamaz."
      confirmText={project.slug}
      confirmLabel="Kalıcı olarak sil"
      pendingLabel="Siliniyor…"
      onConfirm={() => del.mutateAsync({ slug: project.slug, confirmSlug: project.slug }).catch(failWith)}
    />
  );
}
