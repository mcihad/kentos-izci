import { useMutation } from "@connectrpc/connect-query";
import { ActionMenu } from "@kentos/components/common/action-menu";
import { SidebarUser } from "@kentos/components/layout/sidebar";
import { type ThemeMode, useAppearance } from "@kentos/components/lib/theme";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  KeyboardIcon,
  LogOutIcon,
  MonitorIcon,
  MoonIcon,
  PaletteIcon,
  SunIcon,
  UserIcon,
} from "lucide-react";
import { AuthService } from "@/gen/izci/api/v1/auth_pb";
import { baseTransport } from "@/lib/api";
import { useOrg } from "@/lib/org";
import { useSession } from "@/lib/session";
import { appearanceFlag, useShortcutHelp } from "@/lib/shortcuts";

export function UserMenu() {
  const session = useSession();
  const org = useOrg();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const { appearance, setAppearance } = useAppearance();
  const showShortcuts = useShortcutHelp();
  const logout = useMutation(AuthService.method.logout, {
    transport: baseTransport,
    onSettled: () => {
      qc.clear();
      void navigate({ to: "/login" });
    },
  });
  const user = session?.user;

  return (
    <ActionMenu
      title={user?.name || user?.email || "Hesap"}
      description={user?.email}
      align="start"
      contentClassName="w-60"
      entries={[
        {
          label: "Hesabım",
          icon: UserIcon,
          renderLink: (props) => <Link to="/o/$org/account" params={{ org: org.slug }} {...props} />,
        },
        { label: "Klavye kısayolları", icon: KeyboardIcon, onSelect: showShortcuts },
        { label: "Görünümü özelleştir", icon: PaletteIcon, onSelect: () => appearanceFlag.set(true) },
        { type: "separator" },
        {
          type: "radio",
          label: "Tema",
          value: appearance.mode,
          onValueChange: (v) => setAppearance({ mode: v as ThemeMode }),
          options: [
            { value: "dark", label: "Koyu", icon: MoonIcon },
            { value: "light", label: "Açık", icon: SunIcon },
            { value: "system", label: "Sistem", icon: MonitorIcon },
          ],
        },
        { type: "separator" },
        { label: "Çıkış yap", icon: LogOutIcon, onSelect: () => logout.mutate({}) },
      ]}
    >
      <SidebarUser name={user?.name || user?.email || ""} description={user?.email} src={user?.avatarUrl} />
    </ActionMenu>
  );
}
