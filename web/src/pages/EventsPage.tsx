import { useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { ExternalLink, RefreshCw, RotateCcw } from "lucide-react";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { Badge } from "@astryxdesign/core/Badge";
import { StatusDot } from "@astryxdesign/core/StatusDot";
import { Table } from "@astryxdesign/core/Table";
import { Selector } from "@astryxdesign/core/Selector";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Drawer, DrawerHeader } from "@astryxdesign/core/Drawer";
import { Layout, LayoutContent } from "@astryxdesign/core/Layout";
import { CodeBlock } from "@astryxdesign/core/CodeBlock";
import { Banner } from "@astryxdesign/core/Banner";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import {
  useEvent,
  useEventFilters,
  useEvents,
  useMe,
  useReplayEvent,
  useReplayFailed,
} from "../api/hooks";
import type { WebhookEvent } from "../api/types";
import {
  formatTimestamp,
  getProviderHint,
  statusBadgeVariant,
  statusDotVariant,
} from "../lib/format";

export default function EventsPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const navigate = useNavigate();
  const showToast = useToast();
  const { data: me } = useMe();
  const tz = me?.organization?.timezone;

  const provider = searchParams.get("provider") || "";
  const direction = searchParams.get("direction") || "";
  const deliveryStatus = searchParams.get("delivery_status") || "";
  const accountSlug = searchParams.get("account_slug") || "";
  const eventType = searchParams.get("event_type") || "";
  const page = Math.max(1, parseInt(searchParams.get("page") || "1", 10));

  const [selectedEventId, setSelectedEventId] = useState<string>("");

  const { data, isLoading, isFetching, refetch } = useEvents({
    provider: provider || undefined,
    direction: direction || undefined,
    delivery_status: deliveryStatus || undefined,
    account_slug: accountSlug || undefined,
    event_type: eventType || undefined,
    page,
    per_page: 50,
  });
  const { data: filterOptions } = useEventFilters(provider || undefined);
  const { data: drawerEvent, isLoading: drawerLoading } = useEvent(selectedEventId);
  const replayEvent = useReplayEvent();
  const replayFailed = useReplayFailed();

  const updateParam = (key: string, value: string) => {
    const next = new URLSearchParams(searchParams);
    if (value) {
      next.set(key, value);
    } else {
      next.delete(key);
    }
    if (key !== "page") {
      next.set("page", "1");
    }
    setSearchParams(next);
  };

  const resetFilters = () => setSearchParams(new URLSearchParams());

  const handleReplay = async (id: string) => {
    try {
      await replayEvent.mutateAsync(id);
      showToast({ body: "Event queued for replay" });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Replay failed" });
    }
  };

  const handleReplayFailed = async () => {
    try {
      const res = await replayFailed.mutateAsync(provider || undefined);
      showToast({ body: `Queued ${res.replayed} failed event(s) for replay` });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Replay failed" });
    }
  };

  const events = data?.events || [];
  const totalPages = Math.max(1, Math.ceil((data?.total || 0) / 50));

  return (
    <Stack gap={5}>
      <HStack justify="between" align="center" wrap="wrap" gap={3}>
        <Stack gap={1}>
          <Heading level={1}>Events</Heading>
          <Text color="secondary">
            Inspect incoming webhooks, delivery responses, and replay failures
          </Text>
        </Stack>
        <HStack gap={2}>
          <Button
            variant="secondary"
            size="sm"
            label="Replay Failed"
            icon={<RotateCcw size={14} />}
            isLoading={replayFailed.isPending}
            onClick={handleReplayFailed}
          />
          <Button
            variant="secondary"
            size="sm"
            label="Refresh"
            icon={<RefreshCw size={14} />}
            isLoading={isFetching}
            onClick={() => refetch()}
          />
        </HStack>
      </HStack>

      <Card padding={4}>
        <HStack gap={3} wrap="wrap" align="end">
          <Selector
            label="Direction"
            isLabelHidden
            size="sm"
            width={150}
            value={direction}
            onChange={(v) => updateParam("direction", v)}
            options={[
              { value: "", label: "All Directions" },
              { value: "inbound", label: "Inbound" },
              { value: "outbound", label: "Outbound" },
            ]}
          />
          <Selector
            label="Provider"
            isLabelHidden
            size="sm"
            width={170}
            value={provider}
            onChange={(v) => updateParam("provider", v)}
            options={[
              { value: "", label: "All Providers" },
              ...(filterOptions?.providers || []).map((p) => ({
                value: p,
                label: getProviderHint(p).label,
              })),
            ]}
          />
          <Selector
            label="Delivery Status"
            isLabelHidden
            size="sm"
            width={160}
            value={deliveryStatus}
            onChange={(v) => updateParam("delivery_status", v)}
            options={[
              { value: "", label: "All Statuses" },
              { value: "delivered", label: "Delivered" },
              { value: "pending", label: "Pending" },
              { value: "failed", label: "Failed" },
              { value: "skipped", label: "Skipped" },
            ]}
          />
          <Selector
            label="Account"
            isLabelHidden
            size="sm"
            width={180}
            value={accountSlug}
            onChange={(v) => updateParam("account_slug", v)}
            options={[
              { value: "", label: "All Accounts" },
              ...(filterOptions?.account_slugs || []).map((a) => ({
                value: a.slug,
                label: a.slug,
              })),
            ]}
          />
          <TextInput
            label="Event type"
            isLabelHidden
            size="sm"
            width={220}
            placeholder="Filter event type…"
            value={eventType}
            onChange={(v) => updateParam("event_type", v)}
            hasClear
          />
          {(provider || direction || deliveryStatus || accountSlug || eventType) && (
            <Button variant="ghost" size="sm" label="Clear" onClick={resetFilters} />
          )}
        </HStack>
      </Card>

      <Card padding={4}>
      {isLoading ? (
        <Stack align="center" justify="center" height={240}>
          <Spinner />
        </Stack>
      ) : events.length > 0 ? (
        <Stack gap={4}>
          <Table<WebhookEvent>
            data={events}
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
                    <Text type="supporting">
                      {ev.ingest_status === "rejected" ? "rejected" : ev.delivery_status}
                    </Text>
                  </HStack>
                ),
              },
              {
                key: "endpoint",
                header: "Source / Endpoint",
                renderCell: (ev) => (
                  <HStack gap={2} align="center">
                    {ev.direction === "outbound" && <Badge variant="info" label="Outbound" />}
                    <Text type="supporting">
                      {getProviderHint(ev.provider).label} / <span className="mono">{ev.account_slug}</span>
                    </Text>
                  </HStack>
                ),
              },
              {
                key: "event_type",
                header: "Event Type",
                renderCell: (ev) => (
                  <Button
                    variant="ghost"
                    size="sm"
                    label={ev.event_type}
                    onClick={() => setSelectedEventId(ev.id)}
                  />
                ),
              },
              {
                key: "attempts",
                header: "Attempts",
                renderCell: (ev) => <Text type="supporting">{ev.delivery_attempts}</Text>,
              },
              {
                key: "received_at",
                header: "Received",
                renderCell: (ev) => (
                  <Text type="supporting" color="secondary">
                    {formatTimestamp(ev.received_at, tz)}
                  </Text>
                ),
              },
              {
                key: "actions",
                header: "",
                renderCell: (ev) => (
                  <HStack gap={1} justify="end">
                    <Button
                      variant="ghost"
                      size="sm"
                      label="Inspect"
                      onClick={() => setSelectedEventId(ev.id)}
                    />
                    <Button
                      variant="ghost"
                      size="sm"
                      isIconOnly
                      label="Replay event"
                      icon={<RotateCcw size={14} />}
                      onClick={() => handleReplay(ev.id)}
                    />
                  </HStack>
                ),
              },
            ]}
          />

          <HStack justify="between" align="center">
            <Text type="supporting" color="secondary">
              {data?.total ?? 0} total events · Page {page} of {totalPages}
            </Text>
            <HStack gap={2}>
              <Button
                variant="secondary"
                size="sm"
                label="Previous"
                isDisabled={page <= 1}
                onClick={() => updateParam("page", String(page - 1))}
              />
              <Button
                variant="secondary"
                size="sm"
                label="Next"
                isDisabled={page >= totalPages}
                onClick={() => updateParam("page", String(page + 1))}
              />
            </HStack>
          </HStack>
        </Stack>
      ) : (
        <EmptyState
          title="No events match your filters"
          description="Incoming webhooks will appear here automatically."
        />
      )}
      </Card>

      {/* Quick Slide-Over Inspector Drawer */}
      <Drawer
        isOpen={Boolean(selectedEventId)}
        onOpenChange={(open) => {
          if (!open) setSelectedEventId("");
        }}
        label="Event inspector"
        width={560}
      >
        <Layout
          header={
            <DrawerHeader
              title={drawerEvent?.event_type || "Event details"}
              subtitle={drawerEvent ? `${getProviderHint(drawerEvent.provider).label} / ${drawerEvent.account_slug}` : ""}
              onOpenChange={(open) => {
                if (!open) setSelectedEventId("");
              }}
            />
          }
          content={
            <LayoutContent padding={4}>
              {drawerLoading || !drawerEvent ? (
                <Stack align="center" justify="center" height={160}>
                  <Spinner />
                </Stack>
              ) : (
                <Stack gap={4}>
                  <HStack justify="between" align="center">
                    <Badge
                      variant={statusBadgeVariant(
                        drawerEvent.ingest_status === "rejected"
                          ? "rejected"
                          : drawerEvent.delivery_status
                      )}
                      label={
                        drawerEvent.ingest_status === "rejected"
                          ? "rejected"
                          : drawerEvent.delivery_status
                      }
                    />
                    <HStack gap={2}>
                      <Button
                        variant="secondary"
                        size="sm"
                        label="Replay"
                        icon={<RotateCcw size={14} />}
                        isLoading={replayEvent.isPending}
                        onClick={() => handleReplay(drawerEvent.id)}
                      />
                      <Button
                        variant="primary"
                        size="sm"
                        label="Full page"
                        icon={<ExternalLink size={14} />}
                        onClick={() => navigate(`/events/${drawerEvent.id}`)}
                      />
                    </HStack>
                  </HStack>

                  {drawerEvent.last_error && (
                    <Banner
                      status={drawerEvent.ingest_status === "rejected" ? "warning" : "error"}
                      title={
                        drawerEvent.ingest_status === "rejected"
                          ? "Rejected at ingestion"
                          : "Last delivery error"
                      }
                      description={drawerEvent.last_error}
                    />
                  )}

                  <Stack gap={1}>
                    <Text type="supporting" color="secondary">
                      Received: {formatTimestamp(drawerEvent.received_at, tz)}
                    </Text>
                    <Text type="supporting" color="secondary">
                      Attempts: {drawerEvent.delivery_attempts}
                      {drawerEvent.delivery_response_code
                        ? ` · HTTP ${drawerEvent.delivery_response_code}`
                        : ""}
                    </Text>
                    {drawerEvent.delivery_url && (
                      <Text type="code" color="secondary">
                        {drawerEvent.delivery_url}
                      </Text>
                    )}
                  </Stack>

                  <CodeBlock
                    title="Payload"
                    language="json"
                    code={JSON.stringify(drawerEvent.payload ?? {}, null, 2)}
                    maxHeight={420}
                    width="100%"
                  />
                </Stack>
              )}
            </LayoutContent>
          }
        />
      </Drawer>
    </Stack>
  );
}
