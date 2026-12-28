import { useEffect, useState } from "react";
import { UserPlus } from "lucide-react";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Selector } from "@astryxdesign/core/Selector";
import { useToast } from "@astryxdesign/core/Toast";
import { useInviteMember, useMe, useUpdateOrganization } from "../api/hooks";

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

  const [orgName, setOrgName] = useState("");
  const [timezone, setTimezone] = useState("America/Chicago");
  const [inviteEmail, setInviteEmail] = useState("");

  useEffect(() => {
    if (me?.organization) {
      setOrgName(me.organization.name || "");
      setTimezone(me.organization.timezone || "America/Chicago");
    }
  }, [me]);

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
    if (!inviteEmail.trim()) return;
    try {
      await invite.mutateAsync(inviteEmail.trim());
      showToast({ body: `Invitation sent to ${inviteEmail.trim()}` });
      setInviteEmail("");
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
                <Heading level={3}>Invite Teammate</Heading>
                <Text type="supporting" color="secondary">
                  Invitations, roles, and seats are managed through Visi Accounts.
                </Text>
              </Stack>
              <HStack gap={2} align="end">
                <TextInput
                  label="Email address"
                  type="email"
                  value={inviteEmail}
                  onChange={setInviteEmail}
                  placeholder="teammate@company.com"
                  width="100%"
                />
                <Button
                  type="submit"
                  variant="primary"
                  label="Send Invite"
                  icon={<UserPlus size={15} />}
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
