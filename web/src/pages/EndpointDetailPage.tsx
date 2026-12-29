import { useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import {
  ArrowLeft,
  Copy,
  Eye,
  EyeOff,
  Pencil,
  Plus,
  RefreshCw,
  Send,
  Trash2,
} from "lucide-react";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { Stack, HStack, StackItem } from "@astryxdesign/core/Stack";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { Badge } from "@astryxdesign/core/Badge";
import { Banner } from "@astryxdesign/core/Banner";
import { Switch } from "@astryxdesign/core/Switch";
import { TextInput } from "@astryxdesign/core/TextInput";
import { TextArea } from "@astryxdesign/core/TextArea";
import { Selector } from "@astryxdesign/core/Selector";
import { TabList, Tab } from "@astryxdesign/core/TabList";
import { Table } from "@astryxdesign/core/Table";
import { AlertDialog } from "@astryxdesign/core/AlertDialog";
import { Dialog, DialogHeader } from "@astryxdesign/core/Dialog";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { StatusDot } from "@astryxdesign/core/StatusDot";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import {
  useCreateDestination,
  useDeleteDestination,
  useDestinations,
  useEvents,
  useMe,
  useProviderAccount,
  useRotateAccountDeliverySecret,
  useRotateAccountSecret,
  useTestDelivery,
  useTestDestination,
  useUpdateDestination,
  useUpdateProviderAccount,
} from "../api/hooks";
import type { AlertMode, Destination, DestinationType, SigningScheme, TestDeliveryResult, WebhookEvent } from "../api/types";
import { formatTimestamp, getProviderHint, maskSecret, statusDotVariant } from "../lib/format";

export default function EndpointDetailPage() {
  const { id = "" } = useParams();
  const navigate = useNavigate();
  const showToast = useToast();

  const { data: me } = useMe();
  const { data: account, isLoading } = useProviderAccount(id);
  const { data: destinations } = useDestinations(id);
  const { data: recentEvents } = useEvents({
    provider: account?.provider,
    account_slug: account?.account_slug,
    per_page: 25,
  });

  const updateAccount = useUpdateProviderAccount(id);
  const rotateSecret = useRotateAccountSecret(id);
  const rotateDeliverySecret = useRotateAccountDeliverySecret(id);
  const testDelivery = useTestDelivery(id);

  const createDest = useCreateDestination(id);
  const updateDest = useUpdateDestination(id);
  const deleteDest = useDeleteDestination(id);
  const testDest = useTestDestination(id);

  const [tab, setTab] = useState("setup");
  const [deliveryURL, setDeliveryURL] = useState("");
  const [newSigningSecret, setNewSigningSecret] = useState("");
  const [skipSig, setSkipSig] = useState(false);
  const [showWebhookSecret, setShowWebhookSecret] = useState(false);
  const [confirmRotate, setConfirmRotate] = useState(false);
  const [replacingSecret, setReplacingSecret] = useState(false);
  const [showDeliverySecret, setShowDeliverySecret] = useState(false);
  const [testResult, setTestResult] = useState<TestDeliveryResult | null>(null);

  // Destination modal (supports both create AND edit!)
  const [destModalOpen, setDestModalOpen] = useState(false);
  const [editingDest, setEditingDest] = useState<Destination | null>(null);
  const [destType, setDestType] = useState<DestinationType>("webhook");
  const [destName, setDestName] = useState("");
  const [destTarget, setDestTarget] = useState("");
  const [destCondition, setDestCondition] = useState("");
  const [destAlertMode, setDestAlertMode] = useState<AlertMode>("immediate");
  const [destFailThreshold, setDestFailThreshold] = useState("1");
  const [destTimeMinutes, setDestTimeMinutes] = useState("");
  const [destTemplate, setDestTemplate] = useState("");
  const [destSigningScheme, setDestSigningScheme] = useState<SigningScheme>("transyt");

  useEffect(() => {
    if (account) {
      setDeliveryURL(account.delivery_url || "");
      setSkipSig(account.skip_signature_verification);
    }
  }, [account]);

  if (isLoading) {
    return (
      <Stack align="center" justify="center" height={240}>
        <Spinner />
      </Stack>
    );
  }

  if (!account) {
    return (
      <EmptyState
        title="Endpoint not found"
        actions={<Button label="Back to Endpoints" onClick={() => navigate("/endpoints")} />}
      />
    );
  }

  const hint = getProviderHint(account.provider);
  const effectiveURL = account.delivery_url || account.project_delivery_url;
  const tz = me?.organization?.timezone;
  const hasSecret = Boolean(account.webhook_secret);
  const needsSecret = hint.authMode === "hmac";
  const setupChanged =
    skipSig !== account.skip_signature_verification || newSigningSecret.trim() !== "";

  const openCreateDest = () => {
    setEditingDest(null);
    setDestType("webhook");
    setDestName("");
    setDestTarget("");
    setDestCondition("");
    setDestAlertMode("immediate");
    setDestFailThreshold("1");
    setDestTimeMinutes("");
    setDestTemplate("");
    setDestSigningScheme("transyt");
    setDestModalOpen(true);
  };

  const openEditDest = (d: Destination) => {
    setEditingDest(d);
    setDestType(d.destination_type);
    setDestName(d.name);
    if (d.destination_type === "webhook") {
      setDestTarget(String(d.config.url || ""));
    } else if (d.destination_type === "email") {
      const addrs = Array.isArray(d.config.addresses) ? d.config.addresses : [];
      setDestTarget(addrs.join(", "));
    } else {
      setDestTarget(String(d.config.webhook_url || ""));
    }
    setDestCondition(d.condition || "");
    setDestAlertMode(d.alert_mode || "immediate");
    setDestFailThreshold(String(d.failure_threshold || 1));
    setDestTimeMinutes(d.time_threshold_minutes ? String(d.time_threshold_minutes) : "");
    setDestTemplate(d.payload_template || "");
    setDestSigningScheme(d.signing_scheme || "transyt");
    setDestModalOpen(true);
  };

  const handleSaveDestination = async (e: React.FormEvent) => {
    e.preventDefault();
    let config: Record<string, unknown> = {};
    if (destType === "webhook") {
      config = { url: destTarget.trim() };
    } else if (destType === "email") {
      config = {
        addresses: destTarget
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
        include_payload: true,
      };
    } else {
      config = { webhook_url: destTarget.trim() };
    }

    const payload = {
      name: destName.trim(),
      config,
      condition: destCondition.trim(),
      alert_mode: destAlertMode,
      failure_threshold: Math.max(1, parseInt(destFailThreshold, 10) || 1),
      time_threshold_minutes: destTimeMinutes.trim() ? parseInt(destTimeMinutes, 10) : null,
      payload_template: destTemplate,
      signing_scheme: destSigningScheme,
    };

    try {
      if (editingDest) {
        await updateDest.mutateAsync({ destId: editingDest.id, ...payload });
        showToast({ body: "Destination updated" });
      } else {
        await createDest.mutateAsync({ destination_type: destType, ...payload });
        showToast({ body: "Destination added" });
      }
      setDestModalOpen(false);
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Save failed" });
    }
  };

  const handleSaveSetup = async () => {
    const secret = skipSig ? "" : newSigningSecret.trim();
    try {
      await updateAccount.mutateAsync({
        skip_signature_verification: skipSig,
        signing_secret_current: secret || undefined,
      });
      setNewSigningSecret("");
      setReplacingSecret(false);
      showToast({ body: secret ? "Signing secret saved" : "Verification settings saved" });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Save failed" });
    }
  };

  const handleRotateSecret = async () => {
    try {
      await rotateSecret.mutateAsync();
      setConfirmRotate(false);
      showToast({ body: "New signing secret generated. The previous one is still accepted." });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Rotate failed" });
    }
  };

  const handleSaveDelivery = async () => {
    try {
      await updateAccount.mutateAsync({ delivery_url: deliveryURL.trim() });
      showToast({ body: "Delivery URL updated" });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Update failed" });
    }
  };

  const handleTestDelivery = async () => {
    setTestResult(null);
    try {
      const res = await testDelivery.mutateAsync();
      setTestResult(res);
    } catch (err) {
      setTestResult({
        success: false,
        message: err instanceof Error ? err.message : "Delivery test failed",
      });
    }
  };

  return (
    <Stack gap={5}>
      <HStack justify="between" align="center" wrap="wrap" gap={3}>
        <HStack gap={3} align="center">
          <Button
            variant="ghost"
            size="sm"
            label="Endpoints"
            icon={<ArrowLeft size={15} />}
            onClick={() => navigate("/endpoints")}
          />
          <Stack gap={0.5}>
            <HStack gap={2} align="center">
              <Heading level={1}>{hint.label}</Heading>
              <Badge
                variant={account.enabled ? "success" : "neutral"}
                label={account.enabled ? "Active" : "Disabled"}
              />
            </HStack>
            <Text type="code" color="secondary">
              {account.account_slug}
            </Text>
          </Stack>
        </HStack>
        <Switch
          label="Enabled"
          value={account.enabled}
          onChange={async (checked) => {
            await updateAccount.mutateAsync({ enabled: checked });
            showToast({ body: checked ? "Endpoint enabled" : "Endpoint disabled" });
          }}
        />
      </HStack>

      <TabList value={tab} onChange={setTab} hasDivider>
        <Tab value="setup" label="Setup & Verification" />
        <Tab value="delivery" label={`Delivery & Destinations (${destinations?.length ?? 0})`} />
        <Tab value="events" label="Recent Events" />
      </TabList>

      {tab === "setup" && (
        <Stack gap={5}>
          {hint.note && <Banner status="info" title={`${hint.label} setup`} description={hint.note} />}

          <Card padding={5}>
            <Stack gap={4}>
              <Heading level={3}>Ingest URL</Heading>
              <HStack gap={2} align="end">
                <StackItem size="fill">
                  <TextInput
                    label="Configure this URL in your provider's webhook dashboard"
                    value={
                      hint.authMode === "url_key" && account.webhook_secret
                        ? `${account.webhook_url}?key=${account.webhook_secret}`
                        : account.webhook_url
                    }
                    isReadOnly
                    width="100%"
                  />
                </StackItem>
                <Button
                  variant="secondary"
                  label="Copy"
                  icon={<Copy size={15} />}
                  onClick={() => {
                    const url =
                      hint.authMode === "url_key" && account.webhook_secret
                        ? `${account.webhook_url}?key=${account.webhook_secret}`
                        : account.webhook_url;
                    navigator.clipboard.writeText(url);
                    showToast({ body: "Ingest URL copied" });
                  }}
                />
              </HStack>
            </Stack>
          </Card>

          <Card padding={5}>
            <Stack gap={4}>
              <Heading level={3}>Signature Verification</Heading>

              <Switch
                label="Skip signature verification"
                description="Only enable if the provider doesn't sign payloads or during initial payload inspection."
                value={skipSig}
                onChange={setSkipSig}
              />

              {!skipSig && (
                <>
                  {!hasSecret && needsSecret && (
                    <Banner
                      status="warning"
                      title="No signing secret saved"
                      description={`Events from ${hint.label} are rejected until you paste its signing secret below and save.`}
                    />
                  )}

                  <HStack gap={2} align="end">
                    <StackItem size="fill">
                      <TextInput
                        label="Current signing secret"
                        value={
                          showWebhookSecret
                            ? account.webhook_secret || ""
                            : maskSecret(account.webhook_secret)
                        }
                        placeholder="None saved"
                        autoComplete="off"
                        isReadOnly
                        width="100%"
                      />
                    </StackItem>
                    {hasSecret && (
                      <>
                        <Button
                          variant="secondary"
                          isIconOnly
                          label={showWebhookSecret ? "Hide secret" : "Show secret"}
                          icon={showWebhookSecret ? <EyeOff size={15} /> : <Eye size={15} />}
                          onClick={() => setShowWebhookSecret((v) => !v)}
                        />
                        <Button
                          variant="secondary"
                          isIconOnly
                          label="Copy secret"
                          icon={<Copy size={15} />}
                          onClick={() => {
                            navigator.clipboard.writeText(account.webhook_secret || "");
                            showToast({ body: "Signing secret copied" });
                          }}
                        />
                      </>
                    )}
                    {hasSecret && (
                      <Button
                        variant="secondary"
                        label={replacingSecret ? "Cancel" : "Replace"}
                        icon={replacingSecret ? undefined : <Pencil size={15} />}
                        onClick={() => {
                          setNewSigningSecret("");
                          setReplacingSecret((v) => !v);
                        }}
                      />
                    )}
                    <Button
                      variant="secondary"
                      label={hasSecret ? "Rotate" : "Generate"}
                      icon={<RefreshCw size={15} />}
                      isLoading={rotateSecret.isPending}
                      onClick={() => setConfirmRotate(true)}
                    />
                  </HStack>

                  {(!hasSecret || replacingSecret) && (
                    <TextInput
                      label={hasSecret ? "New signing secret" : "Add signing secret"}
                      type="password"
                      autoComplete="new-password"
                      value={newSigningSecret}
                      onChange={setNewSigningSecret}
                      placeholder={`Paste the signing secret from ${hint.label}`}
                      description={
                        hasSecret
                          ? "The current secret is still accepted after you save."
                          : "Shows above once saved."
                      }
                    />
                  )}
                </>
              )}

              <HStack justify="end">
                <Button
                  variant="primary"
                  label="Save verification settings"
                  isLoading={updateAccount.isPending}
                  isDisabled={!setupChanged}
                  onClick={handleSaveSetup}
                />
              </HStack>
            </Stack>
          </Card>
        </Stack>
      )}

      {tab === "delivery" && (
        <Stack gap={5}>
          <Card padding={5}>
            <Stack gap={4}>
              <Heading level={3}>Primary Push Delivery</Heading>
              <TextInput
                label="Delivery URL"
                type="url"
                value={deliveryURL}
                onChange={setDeliveryURL}
                placeholder={
                  account.project_delivery_url
                    ? `Inherited from project: ${account.project_delivery_url}`
                    : "Leave empty for notification-only mode"
                }
                description={
                  effectiveURL
                    ? `Effective target: ${effectiveURL}`
                    : "No primary URL set — events will only fan out to destinations below."
                }
              />

              <HStack gap={2} align="end">
                <StackItem size="fill">
                  <TextInput
                    label="Endpoint delivery secret (X-Transyt-Signature)"
                    value={
                      showDeliverySecret
                        ? account.delivery_secret || ""
                        : maskSecret(account.delivery_secret)
                    }
                    description="Project delivery secret takes precedence when this endpoint belongs to a project."
                    placeholder="None saved"
                    autoComplete="off"
                    isReadOnly
                    width="100%"
                  />
                </StackItem>
                <Button
                  variant="secondary"
                  isIconOnly
                  label="Toggle visibility"
                  icon={showDeliverySecret ? <EyeOff size={15} /> : <Eye size={15} />}
                  onClick={() => setShowDeliverySecret((s) => !s)}
                />
                <Button
                  variant="secondary"
                  label="Rotate"
                  icon={<RefreshCw size={15} />}
                  isLoading={rotateDeliverySecret.isPending}
                  onClick={async () => {
                    await rotateDeliverySecret.mutateAsync();
                    showToast({ body: "Delivery secret rotated" });
                  }}
                />
              </HStack>

              {testResult && (
                <Banner
                  status={testResult.success ? "success" : "error"}
                  title={testResult.message}
                  description={testResult.response_body || testResult.delivery_url}
                />
              )}

              <HStack gap={2} justify="end">
                <Button
                  variant="secondary"
                  label="Send test webhook"
                  icon={<Send size={15} />}
                  isLoading={testDelivery.isPending}
                  onClick={handleTestDelivery}
                />
                <Button
                  variant="primary"
                  label="Save delivery URL"
                  isLoading={updateAccount.isPending}
                  onClick={handleSaveDelivery}
                />
              </HStack>
            </Stack>
          </Card>

          <Stack gap={3}>
            <HStack justify="between" align="center">
              <Stack gap={0.5}>
                <Heading level={3}>Fan-Out Destinations</Heading>
                <Text type="supporting" color="secondary">
                  Route matching events to additional webhooks, Slack, Discord, or email
                </Text>
              </Stack>
              <Button
                variant="primary"
                size="sm"
                label="Add Destination"
                icon={<Plus size={15} />}
                onClick={openCreateDest}
              />
            </HStack>

            {(destinations?.length ?? 0) > 0 ? (
              <Table<Destination>
                data={destinations || []}
                idKey="id"
                hasHover
                columns={[
                  { key: "name", header: "Name" },
                  {
                    key: "type",
                    header: "Type",
                    renderCell: (d) => <Badge variant="info" label={d.destination_type} />,
                  },
                  {
                    key: "condition",
                    header: "Condition",
                    renderCell: (d) => (
                      <Text type="code" maxLines={1}>
                        {d.condition || "All events"}
                      </Text>
                    ),
                  },
                  {
                    key: "mode",
                    header: "Alert Mode",
                    renderCell: (d) => (
                      <Text type="supporting">
                        {d.alert_mode}
                        {d.alert_mode === "threshold" ? ` (${d.failure_threshold}+)` : ""}
                        {d.time_threshold_minutes ? ` · ${d.time_threshold_minutes}m` : ""}
                      </Text>
                    ),
                  },
                  {
                    key: "enabled",
                    header: "Enabled",
                    renderCell: (d) => (
                      <Switch
                        label={`Toggle ${d.name}`}
                        isLabelHidden
                        size="sm"
                        value={d.enabled}
                        onChange={(checked) =>
                          updateDest.mutate({ destId: d.id, enabled: checked })
                        }
                      />
                    ),
                  },
                  {
                    key: "actions",
                    header: "",
                    renderCell: (d) => (
                      <HStack gap={1} justify="end">
                        <Button
                          variant="ghost"
                          size="sm"
                          isIconOnly
                          label="Test destination"
                          icon={<Send size={14} />}
                          onClick={async () => {
                            const res = await testDest.mutateAsync(d.id);
                            showToast({
                              type: res.success ? "info" : "error",
                              body: res.message,
                            });
                          }}
                        />
                        <Button
                          variant="ghost"
                          size="sm"
                          isIconOnly
                          label="Edit destination"
                          icon={<Pencil size={14} />}
                          onClick={() => openEditDest(d)}
                        />
                        <Button
                          variant="ghost"
                          size="sm"
                          isIconOnly
                          label="Delete destination"
                          icon={<Trash2 size={14} />}
                          onClick={async () => {
                            if (!window.confirm(`Delete destination "${d.name}"?`)) return;
                            await deleteDest.mutateAsync(d.id);
                            showToast({ body: "Destination deleted" });
                          }}
                        />
                      </HStack>
                    ),
                  },
                ]}
              />
            ) : (
              <EmptyState
                title="No fan-out destinations"
                description="Add a webhook, Slack, Discord, or email destination with optional routing conditions."
                isCompact
              />
            )}
          </Stack>
        </Stack>
      )}

      {tab === "events" && (
        <Stack gap={3}>
          {(recentEvents?.events.length ?? 0) > 0 ? (
            <Table<WebhookEvent>
              data={recentEvents?.events || []}
              idKey="id"
              hasHover
              density="compact"
              columns={[
                {
                  key: "status",
                  header: "Status",
                  renderCell: (ev) => (
                    <HStack gap={2} align="center">
                      <StatusDot variant={statusDotVariant(ev.delivery_status)} label={ev.delivery_status} />
                      <Text type="supporting">{ev.delivery_status}</Text>
                    </HStack>
                  ),
                },
                {
                  key: "type",
                  header: "Event Type",
                  renderCell: (ev) => (
                    <Button
                      variant="ghost"
                      size="sm"
                      label={ev.event_type}
                      onClick={() => navigate(`/events/${ev.id}`)}
                    />
                  ),
                },
                {
                  key: "attempts",
                  header: "Attempts",
                  renderCell: (ev) => <Text>{ev.delivery_attempts}</Text>,
                },
                {
                  key: "received",
                  header: "Received",
                  renderCell: (ev) => (
                    <Text type="supporting" color="secondary">
                      {formatTimestamp(ev.received_at, tz)}
                    </Text>
                  ),
                },
              ]}
            />
          ) : (
            <EmptyState
              title="No events received on this endpoint yet"
              description="Send a webhook from your provider or use 'Send test webhook' under the Delivery tab."
            />
          )}
        </Stack>
      )}

      {/* Add / Edit Destination Dialog */}
      <AlertDialog
        isOpen={confirmRotate}
        onOpenChange={setConfirmRotate}
        title={hasSecret ? "Replace with a random secret?" : "Generate a random secret?"}
        description={`Only do this if ${hint.label} lets you enter your own secret. If ${hint.label} gives you the secret, paste it on this page instead, or new events may be rejected.`}
        actionLabel={hasSecret ? "Rotate secret" : "Generate secret"}
        isActionLoading={rotateSecret.isPending}
        onAction={handleRotateSecret}
      />

      <Dialog isOpen={destModalOpen} onOpenChange={setDestModalOpen} width={580} purpose="form">
        <DialogHeader
          title={editingDest ? "Edit destination" : "Add destination"}
          subtitle="Route events with expr-lang conditions, independent retries, and optional payload templates."
          onOpenChange={setDestModalOpen}
        />
        <form onSubmit={handleSaveDestination}>
          <Stack gap={4} padding={4}>
            {!editingDest && (
              <Selector
                label="Destination type"
                value={destType}
                onChange={(v) => setDestType(v as DestinationType)}
                options={[
                  { value: "webhook", label: "Webhook (HTTP POST)" },
                  { value: "awen", label: "Awen (Channel / Agent Webhook)" },
                  { value: "slack", label: "Slack Webhook" },
                  { value: "discord", label: "Discord Webhook" },
                  { value: "email", label: "Email (SMTP)" },
                ]}
              />
            )}
            <TextInput
              label="Name"
              value={destName}
              onChange={setDestName}
              placeholder="e.g. Awen #ops or Billing Webhook"
              isRequired
            />
            <TextInput
              label={
                destType === "email"
                  ? "Email addresses (comma-separated)"
                  : destType === "webhook"
                  ? "Webhook URL"
                  : `${destType.charAt(0).toUpperCase() + destType.slice(1)} Webhook URL`
              }
              value={destTarget}
              onChange={setDestTarget}
              placeholder={
                destType === "email"
                  ? "ops@company.com, oncall@company.com"
                  : "https://..."
              }
              isRequired
            />
            {(destType === "webhook" || destType === "awen") && (
              <Selector
                label="Signing header format"
                value={destSigningScheme}
                onChange={(v) => setDestSigningScheme(v as SigningScheme)}
                options={[
                  { value: "transyt", label: "Transyt (X-Transyt-Signature)" },
                  { value: "standard_webhooks", label: "Standard Webhooks (webhook-signature)" },
                ]}
              />
            )}
            <TextArea
              label="Condition expression"
              value={destCondition}
              onChange={setDestCondition}
              placeholder='event_type == "charge.failed" || delivery_failed'
              description='Variables: event_type, provider, account_slug, delivery_failed, payload["field"]'
              rows={2}
              isOptional
            />
            <TextArea
              label="Payload template"
              value={destTemplate}
              onChange={setDestTemplate}
              placeholder='[{{ provider }}] {{ event_type }} — {{ default(get(payload, "data.object.id"), external_id) }} ({{ event_url }})'
              description="Optional {{ expr }} template (text or JSON). Helpers: get(payload, 'a.b'), default(v, fallback), json(v), truncate(s, n)."
              rows={3}
              isOptional
            />
            <HStack gap={3}>
              <Selector
                label="Alert mode"
                value={destAlertMode}
                onChange={(v) => setDestAlertMode(v as AlertMode)}
                options={[
                  { value: "immediate", label: "Immediate" },
                  { value: "threshold", label: "After N failures" },
                  { value: "digest", label: "Daily digest" },
                ]}
              />
              {destAlertMode === "threshold" && (
                <TextInput
                  label="Failure threshold"
                  value={destFailThreshold}
                  onChange={setDestFailThreshold}
                  width={120}
                />
              )}
            </HStack>
            <TextInput
              label="Pending time alert (minutes)"
              value={destTimeMinutes}
              onChange={setDestTimeMinutes}
              placeholder="Optional, e.g. 5"
              description="Alert once if an event stays pending longer than this duration."
              isOptional
            />
            <HStack gap={2} justify="end">
              <Button variant="secondary" label="Cancel" onClick={() => setDestModalOpen(false)} />
              <Button
                type="submit"
                variant="primary"
                label={editingDest ? "Save changes" : "Add destination"}
                isLoading={createDest.isPending || updateDest.isPending}
              />
            </HStack>
          </Stack>
        </form>
      </Dialog>
    </Stack>
  );
}
