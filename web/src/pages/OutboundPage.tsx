import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Copy, KeyRound, Pencil, Plus, Send, Trash2, Zap } from "lucide-react";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { Badge } from "@astryxdesign/core/Badge";
import { Switch } from "@astryxdesign/core/Switch";
import { Table } from "@astryxdesign/core/Table";
import { Dialog, DialogHeader } from "@astryxdesign/core/Dialog";
import { TextInput } from "@astryxdesign/core/TextInput";
import { TextArea } from "@astryxdesign/core/TextArea";
import { Selector } from "@astryxdesign/core/Selector";
import { Banner } from "@astryxdesign/core/Banner";
import { CodeBlock } from "@astryxdesign/core/CodeBlock";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import {
  useCreateSubscription,
  useDeleteSubscription,
  usePublishEvent,
  useRotateSubscriptionSecret,
  useSubscriptions,
  useTestSubscription,
  useUpdateSubscription,
} from "../api/hooks";
import type { DestinationType, OutboundSubscription, SigningScheme } from "../api/types";

export default function OutboundPage() {
  const navigate = useNavigate();
  const showToast = useToast();

  const { data: subscriptions, isLoading } = useSubscriptions();
  const createSub = useCreateSubscription();
  const updateSub = useUpdateSubscription();
  const deleteSub = useDeleteSubscription();
  const rotateSecret = useRotateSubscriptionSecret();
  const testSub = useTestSubscription();
  const publishEvent = usePublishEvent();

  // One-time revealed signing secret after create or rotate
  const [revealedSecret, setRevealedSecret] = useState<{ name: string; secret: string } | null>(null);

  // Add / Edit subscription modal
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<OutboundSubscription | null>(null);
  const [subType, setSubType] = useState<DestinationType>("webhook");
  const [name, setName] = useState("");
  const [target, setTarget] = useState("");
  const [sourceFilter, setSourceFilter] = useState("");
  const [eventTypesText, setEventTypesText] = useState("");
  const [condition, setCondition] = useState("");
  const [payloadTemplate, setPayloadTemplate] = useState("");
  const [signingScheme, setSigningScheme] = useState<SigningScheme>("standard_webhooks");

  // Publish test event modal
  const [publishOpen, setPublishOpen] = useState(false);
  const [pubSource, setPubSource] = useState("visisign");
  const [pubEventType, setPubEventType] = useState("contract.signed");
  const [pubIdempotency, setPubIdempotency] = useState("");
  const [pubPayload, setPubPayload] = useState('{\n  "id": "demo_123",\n  "status": "signed"\n}');

  const openCreate = () => {
    setEditing(null);
    setSubType("webhook");
    setName("");
    setTarget("");
    setSourceFilter("");
    setEventTypesText("");
    setCondition("");
    setPayloadTemplate("");
    setSigningScheme("standard_webhooks");
    setModalOpen(true);
  };

  const openEdit = (s: OutboundSubscription) => {
    setEditing(s);
    setSubType(s.destination_type);
    setName(s.name);
    if (s.destination_type === "webhook") {
      setTarget(String(s.config.url || ""));
    } else if (s.destination_type === "email") {
      const addrs = Array.isArray(s.config.addresses) ? s.config.addresses : [];
      setTarget(addrs.join(", "));
    } else {
      setTarget(String(s.config.webhook_url || ""));
    }
    setSourceFilter(s.source_filter || "");
    setEventTypesText((s.event_types || []).join(", "));
    setCondition(s.condition || "");
    setPayloadTemplate(s.payload_template || "");
    setSigningScheme(s.signing_scheme || "standard_webhooks");
    setModalOpen(true);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    let config: Record<string, unknown> = {};
    if (subType === "webhook") {
      config = { url: target.trim() };
    } else if (subType === "email") {
      config = {
        addresses: target
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
        include_payload: true,
      };
    } else {
      config = { webhook_url: target.trim() };
    }

    const eventTypes = eventTypesText
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);

    try {
      if (editing) {
        await updateSub.mutateAsync({
          id: editing.id,
          name: name.trim(),
          config,
          source_filter: sourceFilter.trim(),
          event_types: eventTypes,
          condition: condition.trim(),
          payload_template: payloadTemplate,
          signing_scheme: signingScheme,
        });
        showToast({ body: "Subscription updated" });
      } else {
        const created = await createSub.mutateAsync({
          destination_type: subType,
          name: name.trim(),
          config,
          source_filter: sourceFilter.trim(),
          event_types: eventTypes,
          condition: condition.trim(),
          payload_template: payloadTemplate,
          signing_scheme: signingScheme,
        });
        if (created.signing_secret) {
          setRevealedSecret({ name: created.name, secret: created.signing_secret });
        }
        showToast({ body: `Created subscription "${created.name}"` });
      }
      setModalOpen(false);
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Save failed" });
    }
  };

  const handlePublish = async (e: React.FormEvent) => {
    e.preventDefault();
    let parsed: Record<string, unknown>;
    try {
      parsed = JSON.parse(pubPayload);
    } catch {
      showToast({ type: "error", body: "Payload must be valid JSON" });
      return;
    }
    try {
      const res = await publishEvent.mutateAsync({
        source: pubSource.trim(),
        event_type: pubEventType.trim(),
        payload: parsed,
        idempotency_key: pubIdempotency.trim() || undefined,
      });
      showToast({
        body: res.duplicate
          ? "Duplicate event (idempotency key already published)"
          : `Published event — matched ${res.matched_subscriptions} subscription(s)`,
      });
      setPublishOpen(false);
      setPubIdempotency("");
      navigate(`/events/${res.event_id}`);
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Publish failed" });
    }
  };

  if (isLoading) {
    return (
      <Stack align="center" justify="center" height={240}>
        <Spinner />
      </Stack>
    );
  }

  const origin = typeof window !== "undefined" ? window.location.origin : "https://app.transyt.com";

  return (
    <Stack gap={5}>
      <HStack justify="between" align="center" wrap="wrap" gap={3}>
        <Stack gap={1}>
          <Heading level={1}>Outbound &amp; Event Bus</Heading>
          <Text color="secondary">
            Publish events via API and fan out reliably to customer webhooks, Awen, Slack, Discord, or Email
          </Text>
        </Stack>
        <HStack gap={2}>
          <Button
            variant="secondary"
            label="Publish Event"
            icon={<Zap size={15} />}
            onClick={() => setPublishOpen(true)}
          />
          <Button
            variant="primary"
            label="Add Subscription"
            icon={<Plus size={15} />}
            onClick={openCreate}
          />
        </HStack>
      </HStack>

      {revealedSecret && (
        <Card padding={4}>
          <Stack gap={3}>
            <Banner
              status="success"
              title={`Signing secret for "${revealedSecret.name}" (shown once)`}
              description="Copy and store this signing secret now — it will not be shown again unless you rotate it."
            />
            <HStack gap={2} align="center" wrap="wrap">
              <Text type="code">{revealedSecret.secret}</Text>
              <Button
                variant="secondary"
                size="sm"
                label="Copy secret"
                icon={<Copy size={14} />}
                onClick={() => {
                  navigator.clipboard.writeText(revealedSecret.secret);
                  showToast({ body: "Signing secret copied" });
                }}
              />
              <Button
                variant="ghost"
                size="sm"
                label="Dismiss"
                onClick={() => setRevealedSecret(null)}
              />
            </HStack>
          </Stack>
        </Card>
      )}

      <Card padding={4}>
        {(subscriptions?.length ?? 0) > 0 ? (
          <Table<OutboundSubscription>
            data={subscriptions || []}
            idKey="id"
            hasHover
            columns={[
              {
                key: "name",
                header: "Subscription",
                renderCell: (s) => (
                  <Stack gap={0.5}>
                    <HStack gap={2} align="center">
                      <Text weight="semibold">{s.name}</Text>
                      <Badge variant="neutral" label={s.destination_type} />
                    </HStack>
                    <Text type="code" color="secondary" maxLines={1}>
                      {String(
                        s.config.url ||
                          s.config.webhook_url ||
                          (Array.isArray(s.config.addresses) ? s.config.addresses.join(", ") : "")
                      )}
                    </Text>
                  </Stack>
                ),
              },
              {
                key: "source",
                header: "Source",
                renderCell: (s) => (
                  <Badge
                    variant={s.source_filter ? "info" : "neutral"}
                    label={s.source_filter || "All sources"}
                  />
                ),
              },
              {
                key: "event_types",
                header: "Event Types",
                renderCell: (s) =>
                  (s.event_types?.length ?? 0) > 0 ? (
                    <HStack gap={1} wrap="wrap">
                      {s.event_types.slice(0, 3).map((t) => (
                        <Badge key={t} variant="neutral" label={t} />
                      ))}
                      {s.event_types.length > 3 && (
                        <Text type="supporting" color="secondary">
                          +{s.event_types.length - 3}
                        </Text>
                      )}
                    </HStack>
                  ) : (
                    <Text type="supporting" color="secondary">All events</Text>
                  ),
              },
              {
                key: "signing",
                header: "Signing",
                renderCell: (s) => (
                  <Text type="supporting" color="secondary">
                    {s.destination_type === "webhook" || s.destination_type === "awen"
                      ? s.signing_scheme === "standard_webhooks"
                        ? "Standard Webhooks"
                        : "Transyt HMAC"
                      : "—"}
                  </Text>
                ),
              },
              {
                key: "enabled",
                header: "Active",
                renderCell: (s) => (
                  <Switch
                    label="Enabled"
                    isLabelHidden
                    value={s.enabled}
                    onChange={async (checked) => {
                      await updateSub.mutateAsync({ id: s.id, enabled: checked });
                      showToast({ body: checked ? "Subscription enabled" : "Subscription paused" });
                    }}
                  />
                ),
              },
              {
                key: "actions",
                header: "",
                renderCell: (s) => (
                  <HStack gap={1} justify="end">
                    <Button
                      variant="ghost"
                      size="sm"
                      isIconOnly
                      label="Send test event"
                      icon={<Send size={14} />}
                      onClick={async () => {
                        const res = await testSub.mutateAsync(s.id);
                        showToast({
                          type: res.success ? undefined : "error",
                          body: res.message,
                        });
                      }}
                    />
                    {(s.destination_type === "webhook" || s.destination_type === "awen") && (
                      <Button
                        variant="ghost"
                        size="sm"
                        isIconOnly
                        label="Rotate signing secret"
                        icon={<KeyRound size={14} />}
                        onClick={async () => {
                          if (!window.confirm(`Rotate signing secret for "${s.name}"?`)) return;
                          const updated = await rotateSecret.mutateAsync(s.id);
                          if (updated.signing_secret) {
                            setRevealedSecret({ name: updated.name, secret: updated.signing_secret });
                          }
                          showToast({ body: "Signing secret rotated" });
                        }}
                      />
                    )}
                    <Button
                      variant="ghost"
                      size="sm"
                      isIconOnly
                      label="Edit subscription"
                      icon={<Pencil size={14} />}
                      onClick={() => openEdit(s)}
                    />
                    <Button
                      variant="ghost"
                      size="sm"
                      isIconOnly
                      label="Delete subscription"
                      icon={<Trash2 size={14} />}
                      onClick={async () => {
                        if (!window.confirm(`Delete subscription "${s.name}"?`)) return;
                        await deleteSub.mutateAsync(s.id);
                        showToast({ body: "Subscription deleted" });
                      }}
                    />
                  </HStack>
                ),
              },
            ]}
          />
        ) : (
          <EmptyState
            title="No outbound subscriptions yet"
            description="Add a subscriber to route events published via POST /api/v1/events to customer webhooks, VisiOffice apps, Awen, Slack, Discord, or Email."
            actions={
              <Button variant="primary" label="Add Subscription" onClick={openCreate} />
            }
          />
        )}
      </Card>

      <Card padding={5}>
        <Stack gap={3}>
          <Heading level={3}>Publish Events from Any App</Heading>
          <Text color="secondary">
            Send events with an org-scoped API key (from API Keys). Transyt persists the event, deduplicates on{" "}
            <span className="mono">idempotency_key</span>, and delivers to every matching subscription with retries and replay.
          </Text>
          <CodeBlock
            title="POST /api/v1/events"
            language="bash"
            code={`curl -X POST ${origin}/api/v1/events \\
  -H "Authorization: Bearer tr_live_YOUR_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "source": "visisign",
    "event_type": "contract.signed",
    "idempotency_key": "ctr_123:signed",
    "payload": { "contract_id": "ctr_123", "customer": "Acme Corp" }
  }'`}
            width="100%"
          />
        </Stack>
      </Card>

      {/* Add / Edit Subscription Dialog */}
      <Dialog isOpen={modalOpen} onOpenChange={setModalOpen} width={600} purpose="form">
        <DialogHeader
          title={editing ? "Edit outbound subscription" : "Add outbound subscription"}
          subtitle="Subscribe a webhook, Awen channel/agent, Slack, Discord, or Email to published events."
          onOpenChange={setModalOpen}
        />
        <form onSubmit={handleSave}>
          <Stack gap={4} padding={4}>
            {!editing && (
              <Selector
                label="Destination type"
                value={subType}
                onChange={(v) => setSubType(v as DestinationType)}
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
              value={name}
              onChange={setName}
              placeholder="e.g. VisiBooks Invoice Sync or Awen #sales"
              isRequired
            />
            <TextInput
              label={
                subType === "email"
                  ? "Email addresses (comma-separated)"
                  : subType === "webhook"
                  ? "Endpoint URL"
                  : `${subType.charAt(0).toUpperCase() + subType.slice(1)} Webhook URL`
              }
              value={target}
              onChange={setTarget}
              placeholder={subType === "email" ? "billing@company.com" : "https://..."}
              isRequired
            />
            <HStack gap={3}>
              <TextInput
                label="Source filter"
                value={sourceFilter}
                onChange={setSourceFilter}
                placeholder="All sources (or e.g. visisign)"
                description="Leave blank to match all published sources."
                width="50%"
                isOptional
              />
              {(subType === "webhook" || subType === "awen") && (
                <Selector
                  label="Signing format"
                  value={signingScheme}
                  onChange={(v) => setSigningScheme(v as SigningScheme)}
                  width="50%"
                  options={[
                    { value: "standard_webhooks", label: "Standard Webhooks (whsec_)" },
                    { value: "transyt", label: "Transyt (X-Transyt-Signature)" },
                  ]}
                />
              )}
            </HStack>
            <TextInput
              label="Event types"
              value={eventTypesText}
              onChange={setEventTypesText}
              placeholder="e.g. contract.signed, invoice.*"
              description="Comma-separated exact types or prefix wildcards (blank = all event types)."
              isOptional
            />
            <TextArea
              label="Condition expression"
              value={condition}
              onChange={setCondition}
              placeholder='payload["amount"] > 10000'
              description="Optional expr-lang boolean filter."
              rows={2}
              isOptional
            />
            <TextArea
              label="Payload template"
              value={payloadTemplate}
              onChange={setPayloadTemplate}
              placeholder='[{{ provider }}] {{ event_type }} — {{ event_url }}'
              description="Optional {{ expr }} template (text or JSON)."
              rows={3}
              isOptional
            />
            <HStack gap={2} justify="end">
              <Button variant="secondary" label="Cancel" onClick={() => setModalOpen(false)} />
              <Button
                type="submit"
                variant="primary"
                label={editing ? "Save changes" : "Create Subscription"}
                isLoading={createSub.isPending || updateSub.isPending}
              />
            </HStack>
          </Stack>
        </form>
      </Dialog>

      {/* Publish Test Event Dialog */}
      <Dialog isOpen={publishOpen} onOpenChange={setPublishOpen} width={560} purpose="form">
        <DialogHeader
          title="Publish outbound event"
          subtitle="Publishes directly to POST /api/v1/events and fans out to matching subscriptions."
          onOpenChange={setPublishOpen}
        />
        <form onSubmit={handlePublish}>
          <Stack gap={4} padding={4}>
            <HStack gap={3}>
              <TextInput
                label="Source"
                value={pubSource}
                onChange={setPubSource}
                placeholder="e.g. visisign"
                width="50%"
                isRequired
              />
              <TextInput
                label="Event type"
                value={pubEventType}
                onChange={setPubEventType}
                placeholder="e.g. contract.signed"
                width="50%"
                isRequired
              />
            </HStack>
            <TextInput
              label="Idempotency key"
              value={pubIdempotency}
              onChange={setPubIdempotency}
              placeholder="Optional unique key for dedupe"
              isOptional
            />
            <TextArea
              label="JSON Payload"
              value={pubPayload}
              onChange={setPubPayload}
              rows={6}
              isRequired
            />
            <HStack gap={2} justify="end">
              <Button variant="secondary" label="Cancel" onClick={() => setPublishOpen(false)} />
              <Button
                type="submit"
                variant="primary"
                label="Publish Event"
                icon={<Zap size={14} />}
                isLoading={publishEvent.isPending}
              />
            </HStack>
          </Stack>
        </form>
      </Dialog>
    </Stack>
  );
}
