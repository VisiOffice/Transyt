import { useState } from "react";
import { Outlet, useLocation, useNavigate } from "react-router-dom";
import {
  Activity,
  Bell,
  Check,
  ChevronsUpDown,
  FolderKanban,
  Key,
  LayoutDashboard,
  LogOut,
  PanelLeft,
  Send,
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
import { Breadcrumbs, BreadcrumbItem } from "@astryxdesign/core/Breadcrumbs";
import { Avatar } from "@astryxdesign/core/Avatar";
import {
  DropdownMenu,
  DropdownMenuDivider,
  DropdownMenuItem,
} from "@astryxdesign/core/DropdownMenu";
import { Button } from "@astryxdesign/core/Button";
import { Dialog, DialogHeader } from "@astryxdesign/core/Dialog";
import { Selector } from "@astryxdesign/core/Selector";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Text } from "@astryxdesign/core/Text";
import { Link } from "@astryxdesign/core/Link";
import { useToast } from "@astryxdesign/core/Toast";
import { useInviteMember, useMe, useOrgMembers, useProjects, useSwitchOrg } from "../api/hooks";
import { setStoredAdminToken } from "../api/client";

const PLATFORM_NAV = [
  { path: "/", label: "Dashboard", icon: LayoutDashboard },
  { path: "/events", label: "Events", icon: Activity },
  { path: "/endpoints", label: "Endpoints", icon: Webhook },
  { path: "/outbound", label: "Outbound", icon: Send },
  { path: "/alerts", label: "Alerts", icon: Bell },
  { path: "/api-keys", label: "API Keys", icon: Key },
  { path: "/settings", label: "Settings", icon: Settings },
];

function getBreadcrumbLabel(pathname: string): { section: string; detail?: string } {
  if (pathname === "/") return { section: "Dashboard" };
  if (pathname.startsWith("/events/")) return { section: "Events", detail: "Event Inspector" };
  if (pathname.startsWith("/events")) return { section: "Events" };
  if (pathname.startsWith("/endpoints/")) return { section: "Endpoints", detail: "Endpoint Details" };
  if (pathname.startsWith("/endpoints")) return { section: "Endpoints" };
  if (pathname.startsWith("/outbound")) return { section: "Outbound" };
  if (pathname.startsWith("/projects/")) return { section: "Projects", detail: "Project Settings" };
  if (pathname.startsWith("/alerts")) return { section: "Alerts" };
  if (pathname.startsWith("/api-keys")) return { section: "API Keys" };
  if (pathname.startsWith("/settings")) return { section: "Settings" };
  return { section: "Dashboard" };
}

export function AppLayout() {
  const { data: me } = useMe();
  const { data: projects } = useProjects();
  const switchOrg = useSwitchOrg();
  const inviteMember = useInviteMember();
  const showToast = useToast();
  const location = useLocation();
  const navigate = useNavigate();

  const [isCollapsed, setIsCollapsed] = useState(false);
  const [inviteOpen, setInviteOpen] = useState(false);
  const [selectedMemberSub, setSelectedMemberSub] = useState("");
  const { data: orgMembers, isLoading: membersLoading } = useOrgMembers(
    Boolean(inviteOpen && me?.supports_invites)
  );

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

  const invitableMembers = (orgMembers || []).filter((m) => m.sub !== me?.sub);

  const handleInvite = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedMemberSub) return;
    try {
      const res = await inviteMember.mutateAsync(selectedMemberSub);
      showToast({ body: `Invitation sent to ${res.name || res.email}` });
      setSelectedMemberSub("");
      setInviteOpen(false);
    } catch (err) {
      showToast({
        type: "error",
        body: err instanceof Error ? err.message : "Failed to send invitation",
      });
    }
  };

  const orgs = me?.organizations || [];
  const activeOrgId = me?.organization?.id;
  const activeOrgName = me?.organization?.name || "Transyt";
  const canSwitchOrg = orgs.length > 1 && me?.auth_method === "session";

  const orgMenu = canSwitchOrg ? (
    <>
      {orgs.map((org) => (
        <DropdownMenuItem
          key={org.id}
          label={org.name || org.slug || org.id.slice(0, 8)}
          description={org.role}
          icon={org.id === activeOrgId ? <Check size={14} /> : undefined}
          onClick={() => {
            if (org.id !== activeOrgId) {
              switchOrg.mutate(org.id);
            }
          }}
        />
      ))}
    </>
  ) : undefined;

  const userDisplayName = me?.name || me?.email?.split("@")[0] || "Account";
  const userEmail = me?.email || me?.role || "";

  const sideNav = (
    <SideNav
      collapsible={{
        isCollapsed,
        onCollapsedChange: setIsCollapsed,
        hasButton: false,
      }}
      header={
        <SideNavHeading
          icon={
            <span className="brand-mark" aria-hidden="true">
              <Webhook size={16} />
            </span>
          }
          heading={activeOrgName}
          subheading="Transyt"
          headingHref="/"
          menu={orgMenu}
        />
      }
      footer={
        <DropdownMenu
          placement="above"
          alignment="start"
          menuWidth={220}
          hasChevron={false}
          renderTrigger={(triggerProps) => (
            <button
              type="button"
              ref={triggerProps.ref as React.Ref<HTMLButtonElement>}
              onClick={triggerProps.onClick}
              onKeyDown={triggerProps.onKeyDown}
              aria-expanded={triggerProps["aria-expanded"]}
              aria-haspopup={triggerProps["aria-haspopup"]}
              className="sidebar-user-trigger"
              title={userEmail || userDisplayName}
            >
              <Avatar name={userDisplayName} size={32} shape="rounded" tooltip={false} />
              {!isCollapsed && (
                <>
                  <span className="sidebar-user-meta">
                    <Text size="sm" weight="semibold" maxLines={1}>
                      {userDisplayName}
                    </Text>
                    {userEmail && (
                      <Text type="supporting" color="secondary" maxLines={1}>
                        {userEmail}
                      </Text>
                    )}
                  </span>
                  <ChevronsUpDown size={14} style={{ opacity: 0.6, flexShrink: 0 }} />
                </>
              )}
            </button>
          )}
        >
          {me?.supports_invites && (
            <DropdownMenuItem
              label="Invite teammate"
              icon={<UserPlus size={14} />}
              onClick={() => setInviteOpen(true)}
            />
          )}
          <DropdownMenuItem
            label="Settings"
            icon={<Settings size={14} />}
            onClick={() => navigate("/settings")}
          />
          {me?.signin_mode !== "none" && (
            <>
              <DropdownMenuDivider />
              <DropdownMenuItem
                label="Sign out"
                icon={<LogOut size={14} />}
                onClick={handleSignOut}
              />
            </>
          )}
        </DropdownMenu>
      }
    >
      <SideNavSection title="Platform">
        {PLATFORM_NAV.map((item) => {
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

      {(projects?.length ?? 0) > 0 && (
        <SideNavSection title="Projects">
          {(projects || []).slice(0, 8).map((proj) => {
            const projPath = `/projects/${proj.id}`;
            return (
              <SideNavItem
                key={proj.id}
                label={proj.name}
                icon={<FolderKanban size={15} />}
                isSelected={location.pathname === projPath}
                href={projPath}
                onClick={(e) => {
                  e.preventDefault();
                  navigate(projPath);
                }}
              />
            );
          })}
        </SideNavSection>
      )}
    </SideNav>
  );

  const crumb = getBreadcrumbLabel(location.pathname);

  return (
    <>
      <AppShell sideNav={sideNav} contentPadding={0} variant="surface">
        <div className="main-shell">
          <header className="main-header">
            <div className="main-header-inner">
            <HStack gap={3} align="center">
              <Button
                variant="ghost"
                size="sm"
                isIconOnly
                label={isCollapsed ? "Expand sidebar" : "Collapse sidebar"}
                icon={<PanelLeft size={16} />}
                onClick={() => setIsCollapsed((c) => !c)}
              />
              <span className="main-header-divider" aria-hidden="true" />
              <Breadcrumbs>
                <BreadcrumbItem
                  href="/"
                  onClick={(e) => {
                    e.preventDefault();
                    navigate("/");
                  }}
                >
                  Transyt
                </BreadcrumbItem>
                <BreadcrumbItem
                  isCurrent={!crumb.detail}
                  onClick={
                    crumb.detail
                      ? (e) => {
                          e.preventDefault();
                          navigate(
                            crumb.section === "Events" ? "/events" : "/endpoints"
                          );
                        }
                      : undefined
                  }
                >
                  {crumb.section}
                </BreadcrumbItem>
                {crumb.detail && (
                  <BreadcrumbItem isCurrent>{crumb.detail}</BreadcrumbItem>
                )}
              </Breadcrumbs>
            </HStack>

            <HStack gap={2} align="center">
              {me?.supports_invites && (
                <Button
                  variant="secondary"
                  size="sm"
                  label="Invite"
                  icon={<UserPlus size={14} />}
                  onClick={() => setInviteOpen(true)}
                />
              )}
            </HStack>
            </div>
          </header>

          <div className="main-body">
            <div className="page-container">
              <Outlet />
            </div>
          </div>
        </div>
      </AppShell>

      <Dialog isOpen={inviteOpen} onOpenChange={setInviteOpen} width={460} purpose="form">
        <DialogHeader
          title="Invite organisation member"
          subtitle="Choose an existing member from your Visi Accounts organisation."
          onOpenChange={setInviteOpen}
        />
        <form onSubmit={handleInvite}>
          <Stack gap={4} padding={4}>
            <Selector
              label="Organisation member"
              value={selectedMemberSub}
              onChange={setSelectedMemberSub}
              isLoading={membersLoading}
              placeholder={
                invitableMembers.length > 0
                  ? "Select a member…"
                  : "No other members in this organisation"
              }
              isDisabled={invitableMembers.length === 0}
              options={invitableMembers.map((m) => ({
                value: m.sub,
                label: m.name || m.email,
                description: `${m.email} · ${m.role}`,
              }))}
              isRequired
            />
            <Text type="supporting" color="secondary">
              Need to add someone new to {activeOrgName}?{" "}
              <Link href="https://accounts.visioffice.app/admin/apps" target="_blank">
                Manage members in Visi Accounts
              </Link>
              .
            </Text>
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
                isDisabled={!selectedMemberSub}
                isLoading={inviteMember.isPending}
              />
            </HStack>
          </Stack>
        </form>
      </Dialog>
    </>
  );
}
