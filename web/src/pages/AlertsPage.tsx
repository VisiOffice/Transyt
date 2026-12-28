import { useEffect, useState } from "react";
import { Send } from "lucide-react";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { Switch } from "@astryxdesign/core/Switch";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Selector } from "@astryxdesign/core/Selector";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import { useAlertSettings, useTestSlack, useUpdateAlertSettings } from "../api/hooks";

const HOUR_OPTIONS = Array.from({ length: 24 }, (_, h) => ({
  value: String(h),
  label: `${String(h).padStart(2, "0")}:00`,
}));

export default function AlertsPage() {
  const showToast = useToast();
  const { data: settings, isLoading } = useAlertSettings();
  const update = useUpdateAlertSettings();
  const testSlack = useTestSlack();

  const [emailEnabled, setEmailEnabled] = useState(false);
  const [emailAddrs, setEmailAddrs] = useState("");
  const [slackEnabled, setSlackEnabled] = useState(false);
  const [slackURL, setSlackURL] = useState("");
  const [afterAttempts, setAfterAttempts] = useState("3");
  const [onExhausted, setOnExhausted] = useState(true);
  const [digestEnabled, setDigestEnabled] = useState(false);
  const [digestHour, setDigestHour] = useState("9");

  useEffect(() => {
    if (settings) {
      setEmailEnabled(settings.alert_email_enabled);
      setEmailAddrs((settings.alert_email_addresses || []).join(", "));
      setSlackEnabled(settings.alert_slack_enabled);
      setSlackURL(settings.alert_slack_webhook_url || "");
      setAfterAttempts(String(settings.alert_after_attempts ?? 3));
      setOnExhausted(settings.alert_on_exhausted);
      setDigestEnabled(settings.daily_digest_enabled);
      setDigestHour(String(settings.daily_digest_hour ?? 9));
    }
  }, [settings]);

  if (isLoading) {
    return (
      <Stack align="center" justify="center" height={240}>
        <Spinner />
      </Stack>
    );
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await update.mutateAsync({
        alert_email_enabled: emailEnabled,
        alert_email_addresses: emailAddrs
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
        alert_slack_enabled: slackEnabled,
        alert_slack_webhook_url: slackURL.trim(),
        alert_after_attempts: Math.min(10, Math.max(1, parseInt(afterAttempts, 10) || 3)),
        alert_on_exhausted: onExhausted,
        daily_digest_enabled: digestEnabled,
        daily_digest_hour: parseInt(digestHour, 10) || 9,
      });
      showToast({ body: "Alert settings saved" });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Save failed" });
    }
  };

  const handleTestSlack = async () => {
    try {
      const res = await testSlack.mutateAsync();
      showToast({
        type: res.success ? "info" : "error",
        body: res.success ? res.message || "Slack test sent" : res.error || "Slack test failed",
      });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Slack test failed" });
    }
  };

  return (
    <Stack gap={5}>
      <Stack gap={1}>
        <Heading level={1}>Alerts</Heading>
        <Text color="secondary">
          Get notified when webhook deliveries repeatedly fail or exhaust retries
        </Text>
      </Stack>

      <form onSubmit={handleSave}>
        <Stack gap={5}>
          <Card padding={5}>
            <Stack gap={4}>
              <Heading level={3}>Notification Channels</Heading>

              <Switch
                label="Email alerts"
                description="Send failure notifications via SMTP to the addresses below."
                value={emailEnabled}
                onChange={setEmailEnabled}
              />
              {emailEnabled && (
                <TextInput
                  label="Alert email addresses (comma-separated)"
                  value={emailAddrs}
                  onChange={setEmailAddrs}
                  placeholder="oncall@company.com, ops@company.com"
                />
              )}

              <Switch
                label="Slack alerts"
                description="Post failure notifications to a Slack Incoming Webhook."
                value={slackEnabled}
                onChange={setSlackEnabled}
              />
              {slackEnabled && (
                <HStack gap={2} align="end">
                  <TextInput
                    label="Slack Webhook URL"
                    type="url"
                    value={slackURL}
                    onChange={setSlackURL}
                    placeholder="https://hooks.slack.com/services/..."
                    width="100%"
                  />
                  <Button
                    variant="secondary"
                    label="Test"
                    icon={<Send size={14} />}
                    isLoading={testSlack.isPending}
                    onClick={handleTestSlack}
                  />
                </HStack>
              )}
            </Stack>
          </Card>

          <Card padding={5}>
            <Stack gap={4}>
              <Heading level={3}>Trigger Rules</Heading>

              <TextInput
                label="Early warning threshold (attempts)"
                value={afterAttempts}
                onChange={setAfterAttempts}
                description="Alert once when an event reaches this many failed attempts (1–10)."
                width={160}
              />

              <Switch
                label="Alert when retries are exhausted"
                description="Send an immediate alert when an event transitions to failed."
                value={onExhausted}
                onChange={setOnExhausted}
              />

              <Switch
                label="Daily failure digest"
                description="Send a daily summary of failed deliveries in your organisation's timezone."
                value={digestEnabled}
                onChange={setDigestEnabled}
              />

              {digestEnabled && (
                <Selector
                  label="Digest delivery hour (organisation timezone)"
                  value={digestHour}
                  onChange={setDigestHour}
                  options={HOUR_OPTIONS}
                  width={180}
                />
              )}

              <HStack justify="end">
                <Button
                  type="submit"
                  variant="primary"
                  label="Save alert settings"
                  isLoading={update.isPending}
                />
              </HStack>
            </Stack>
          </Card>
        </Stack>
      </form>
    </Stack>
  );
}
