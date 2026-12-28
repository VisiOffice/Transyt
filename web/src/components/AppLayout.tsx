import { useState } from "react";
import { Outlet, useLocation, useNavigate } from "react-router-dom";
import {
  Activity,
  Bell,
  Key,
  LayoutDashboard,
  LogOut,
  Settings,
  UserPlus,
  Webhook,
} from "lucide-react";
import { AppShell } from "@astryxdesign/core/AppShell";
import {
  SideNav,
  SideNavHeading,
  SideNavItem,
  SideNavSection,
} from "@astryxdesign/core/SideNav";
import { TopNav } from "@astryxdesign/core/TopNav";
import { Button } from "@astryxdesign/core/Button";
import { Dialog, DialogHeader } from "@astryxdesign/core/Dialog";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Selector } from "@astryxdesign/core/Selector";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Text } from "@astryxdesign/core/Text";
import { useToast } from "@astryxdesign/core/Toast";
import { useInviteMember, useMe, useSwitchOrg } from "../api/hooks";
import { setStoredAdminToken } from "../api/client";

const NAV_ITEMS = [
  { path: "/", label: "Dashboard", icon: LayoutDashboard },
  { path: "/events", label: "Events", icon: Activity },
  { path: "/endpoints", label: "Endpoints", icon: Webhook },
  { path: "/alerts", label: "Alerts", icon: Bell },
  { path: "/api-keys", label: "API Keys", icon: Key },
  { path: "/settings", label: "Settings", icon: Settings },
];

export function AppLayout() {
  const { data: me } = useMe();
  const switchOrg = useSwitchOrg();
  const inviteMember = useInviteMember();
  const showToast = useToast();
  const location = useLocation();
  const navigate = useNavigate();

  const [inviteOpen, setInviteOpen] = useState(false);
  const [inviteEmail, setInviteEmail] = useState("");

  const isSelected = (path: string) => {
    if (path === "/") return location.pathname === "/";
    return location.pathname === path || location.pathname.startsWith(path + "/");
  };

  const handleSignOut = () => {
    if (me?.signin_mode === "oidc") {
      window.location.href = "/auth/suite/logout";
      return;
    }
    setStoredAdminToken("");
    window.location.reload();
  };

  const handleInvite = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!inviteEmail.trim()) return;
    try {
      await inviteMember.mutateAsync(inviteEmail.trim());
      showToast({ body: `Invitation sent to ${inviteEmail.trim()}` });
      setInviteEmail("");
      setInviteOpen(false);
    } catch (err) {
      showToast({
        type: "error",
        body: err instanceof Error ? err.message : "Failed to send invitation",
      });
    }
  };

  const orgOptions = (me?.organizations || []).map((o) => ({
    value: o.id,
    label: o.name || o.slug || o.id.slice(0, 8),
  }));

  const sideNav = (
    <SideNav
      header={
        <SideNavHeading
          heading="Transyt"
          subheading={me?.organization?.name || "Webhook Gateway"}
          headingHref="/"
          onClick={undefined}
        />
      }
      footer={
        <Stack gap={2} padding={2}>
          {me?.email && (
            <Text type="supporting" color="secondary" maxLines={1}>
              {me.email}
            </Text>
          )}
          {me?.signin_mode !== "none" && (
            <Button
              variant="ghost"
              size="sm"
              label="Sign out"
              icon={<LogOut size={15} />}
              onClick={handleSignOut}
            />
          )}
        </Stack>
      }
    >
      <SideNavSection title="Workspace" isHeaderHidden>
        {NAV_ITEMS.map((item) => {
          const Icon = item.icon;
          return (
            <SideNavItem
              key={item.path}
              label={item.label}
              icon={<Icon size={16} />}
              isSelected={isSelected(item.path)}
              href={item.path}
              onClick={(e) => {
                e.preventDefault();
                navigate(item.path);
              }}
            />
          );
        })}
      </SideNavSection>
    </SideNav>
  );

  const topNav = (
    <TopNav
      endContent={
        <HStack gap={2} align="center">
          {orgOptions.length > 1 && me?.auth_method === "session" && (
            <Selector
              label="Organisation"
              isLabelHidden
              size="sm"
              width={200}
              options={orgOptions}
              value={me.organization.id}
              onChange={(orgId) => {
                if (orgId && orgId !== me.organization.id) {
                  switchOrg.mutate(orgId);
                }
              }}
            />
          )}
          {me?.supports_invites && (
            <Button
              variant="secondary"
              size="sm"
              label="Invite"
              icon={<UserPlus size={15} />}
              onClick={() => setInviteOpen(true)}
            />
          )}
        </HStack>
      }
    />
  );

  return (
    <>
      <AppShell sideNav={sideNav} topNav={topNav} contentPadding={6} variant="surface">
        <div className="page-container">
          <Outlet />
        </div>
      </AppShell>

      <Dialog isOpen={inviteOpen} onOpenChange={setInviteOpen} width={440} purpose="form">
        <DialogHeader
          title="Invite teammate"
          subtitle="Send an invitation through Visi Accounts to join this organisation."
          onOpenChange={setInviteOpen}
        />
        <form onSubmit={handleInvite}>
          <Stack gap={4} padding={4}>
            <TextInput
              label="Email address"
              type="email"
              value={inviteEmail}
              onChange={setInviteEmail}
              placeholder="teammate@company.com"
              isRequired
            />
            <HStack gap={2} justify="end">
              <Button
                variant="secondary"
                label="Cancel"
                onClick={() => setInviteOpen(false)}
              />
              <Button
                type="submit"
                variant="primary"
                label="Send invite"
                isLoading={inviteMember.isPending}
              />
            </HStack>
          </Stack>
        </form>
      </Dialog>
    </>
  );
}
