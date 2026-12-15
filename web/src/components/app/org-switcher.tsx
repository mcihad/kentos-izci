import { ActionMenu, type MenuLinkProps } from "@kentos/components/common/action-menu";
import { SidebarBrand } from "@kentos/components/layout/sidebar";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@kentos/components/ui/dialog";
import { Link } from "@tanstack/react-router";
import { PlusIcon } from "lucide-react";
import { useState } from "react";
import { Logo } from "@/components/brand/logo";
import { roleLabels } from "@/lib/labels";
import { useOrg } from "@/lib/org";
import { useSession } from "@/lib/session";
import { CreateOrganizationForm } from "./create-organization";

/** The organization switch at the top of the rail (the design system's module switch). */
export function OrgSwitcher() {
  const org = useOrg();
  const session = useSession();
  const [creating, setCreating] = useState(false);
  return (
    <>
      <ActionMenu
        title="Organizasyonlar"
        align="start"
        showDescriptions
        contentClassName="w-64"
        entries={[
          { type: "label", label: "Organizasyonlar" },
          ...(session?.memberships ?? []).map((m) => ({
            label: m.organization?.name ?? "",
            description: roleLabels[m.role],
            checked: m.organization?.slug === org.slug,
            renderLink: (props: MenuLinkProps) => (
              <Link to="/o/$org" params={{ org: m.organization?.slug ?? "" }} {...props} />
            ),
          })),
          { type: "separator" },
          { label: "Yeni organizasyon", icon: PlusIcon, onSelect: () => setCreating(true) },
        ]}
      >
        <SidebarBrand
          logo={<Logo inverse className="size-5" />}
          title={org.name}
          subtitle={`İzci · ${roleLabels[org.role]}`}
        />
      </ActionMenu>
      <Dialog open={creating} onOpenChange={setCreating}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Yeni organizasyon</DialogTitle>
            <DialogDescription>
              Organizasyonlar projeleri, hataları ve üyeleri birbirinden tamamen ayırır.
            </DialogDescription>
          </DialogHeader>
          <CreateOrganizationForm onDone={() => setCreating(false)} />
        </DialogContent>
      </Dialog>
    </>
  );
}
