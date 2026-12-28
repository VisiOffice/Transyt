import { useEffect, useState } from "react";
import { UserPlus } from "lucide-react";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { Link } from "@astryxdesign/core/Link";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Selector } from "@astryxdesign/core/Selector";
import { useToast } from "@astryxdesign/core/Toast";
import { useInviteMember, useMe, useOrgMembers, useUpdateOrganization } from "../api/hooks";

const COMMON_TIMEZONES = [
  "UTC",
  "America/New_York",
  "America/Chicago",
  "America/Denver",
  "America/Los_Angeles",
  "America/Toronto",
  "Europe/London",
  "Europe/Berlin",
  "Europe/Paris",
  "Asia/Tokyo",
  "Asia/Singapore",
  "Australia/Sydney",
];

export default function SettingsPage() {
  const showToast = useToast();
  const { data: me } = useMe();
  const updateOrg = useUpdateOrganization();
  const invite = useInviteMember();
  const { data: orgMembers, isLoading: membersLoading } = useOrgMembers(
    Boolean(me?.supports_invites)
  );

  const [orgName, setOrgName] = useState("");
  const [timezone, setTimezone] = useState("America/Chicago");
  const [selectedMemberSub, setSelectedMemberSub] = useState("");

  useEffect(() => {
    if (me?.organization) {
      setOrgName(me.organization.name || "");
      setTimezone(me.organization.timezone || "America/Chicago");
    }
  }, [me]);

  const invitableMembers = (orgMembers || []).filter((m) => m.sub !== me?.sub);

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await updateOrg.mutateAsync({ name: orgName.trim(), timezone });
      showToast({ body: "Organisation settings saved" });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Save failed" });
    }
  };

  const handleInvite = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedMemberSub) return;
    try {
      const res = await invite.mutateAsync(selectedMemberSub);
      showToast({ body: `Invitation sent to ${res.name || res.email}` });
      setSelectedMemberSub("");
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Invite failed" });
    }
  };

  return (
    <Stack gap={5}>
      <Stack gap={1}>
        <Heading level={1}>Settings</Heading>
        <Text color="secondary">
          Organisation display preferences, timezone, and teammate access
        </Text>
      </Stack>

      <Card padding={5}>
        <form onSubmit={handleSave}>
          <Stack gap={4}>
            <Heading level={3}>Organisation</Heading>
            <TextInput
              label="Organisation ID"
              value={me?.organization?.id || ""}
              isReadOnly
            />
            <TextInput
              label="Display name"
              value={orgName}
              onChange={setOrgName}
              isReadOnly={Boolean(me?.supports_invites)}
              description={
                me?.supports_invites
                  ? "Managed by Visi Accounts."
                  : undefined
              }
            />
            <Selector
              label="Timezone"
              value={timezone}
              onChange={setTimezone}
              description="Used for event timestamps and daily digest scheduling."
              options={COMMON_TIMEZONES.map((tz) => ({ value: tz, label: tz }))}
            />
            <HStack justify="end">
              <Button
                type="submit"
                variant="primary"
                label="Save settings"
                isLoading={updateOrg.isPending}
              />
            </HStack>
          </Stack>
        </form>
      </Card>

      {me?.supports_invites && (
        <Card padding={5}>
          <form onSubmit={handleInvite}>
            <Stack gap={4}>
              <Stack gap={1}>
                <Heading level={3}>Invite Organisation Member</Heading>
                <Text type="supporting" color="secondary">
                  Choose an existing member from your Visi Accounts organisation. To add new people,{" "}
                  <Link href="https://accounts.visioffice.app/admin/apps" target="_blank">
                    manage members in Visi Accounts
                  </Link>
                  .
                </Text>
              </Stack>
              <HStack gap={2} align="end">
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
                  width="100%"
                />
                <Button
                  type="submit"
                  variant="primary"
                  label="Send Invite"
                  icon={<UserPlus size={15} />}
                  isDisabled={!selectedMemberSub}
                  isLoading={invite.isPending}
                />
              </HStack>
            </Stack>
          </form>
        </Card>
      )}
    </Stack>
  );
}
