import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { ArrowLeft, RotateCcw } from "lucide-react";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Grid } from "@astryxdesign/core/Grid";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { Badge } from "@astryxdesign/core/Badge";
import { Banner } from "@astryxdesign/core/Banner";
import { CodeBlock } from "@astryxdesign/core/CodeBlock";
import { TabList, Tab } from "@astryxdesign/core/TabList";
import { Divider } from "@astryxdesign/core/Divider";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import { useEvent, useMe, useReplayEvent } from "../api/hooks";
import {
  flattenObject,
  formatTimestamp,
  getProviderHint,
  statusBadgeVariant,
} from "../lib/format";

export default function EventDetailPage() {
  const { id = "" } = useParams();
  const navigate = useNavigate();
  const showToast = useToast();
  const { data: me } = useMe();
  const { data: event, isLoading } = useEvent(id);
  const replay = useReplayEvent();
  const [payloadView, setPayloadView] = useState("raw");
  const tz = me?.organization?.timezone;

  if (isLoading) {
    return (
      <Stack align="center" justify="center" height={240}>
        <Spinner />
      </Stack>
    );
  }

  if (!event) {
    return (
      <EmptyState
        title="Event not found"
        actions={<Button label="Back to Events" onClick={() => navigate("/events")} />}
      />
    );
  }

  const isRejected = event.ingest_status === "rejected";
  const displayStatus = isRejected ? "rejected" : event.delivery_status;
  const flattened = flattenObject(event.payload ?? {});

  const handleReplay = async () => {
    try {
      await replay.mutateAsync(event.id);
      showToast({ body: "Event queued for replay" });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Replay failed" });
    }
  };

  return (
    <Stack gap={5}>
      <HStack justify="between" align="center" wrap="wrap" gap={3}>
        <HStack gap={3} align="center">
          <Button
            variant="ghost"
            size="sm"
            label="Events"
            icon={<ArrowLeft size={15} />}
            onClick={() => navigate("/events")}
          />
          <Stack gap={0.5}>
            <HStack gap={2} align="center">
              <Heading level={1}>{event.event_type}</Heading>
              <Badge variant={statusBadgeVariant(displayStatus)} label={displayStatus} />
            </HStack>
            <Text type="code" color="secondary">{event.id}</Text>
          </Stack>
        </HStack>
        <Button
          variant="primary"
          label="Replay Event"
          icon={<RotateCcw size={15} />}
          isLoading={replay.isPending}
          onClick={handleReplay}
        />
      </HStack>

      {isRejected && (
        <Banner
          status="warning"
          title="Webhook rejected at ingestion"
          description={
            event.last_error ||
            "Signature verification failed. Check that the signing secret in Transyt matches your provider dashboard."
          }
        />
      )}

      {!isRejected && event.last_error && (
        <Banner status="error" title="Last delivery error" description={event.last_error} />
      )}

      <Grid columns={{ minWidth: 200, max: 4 }} gap={3}>
        <Card padding={3}>
          <Stack gap={0.5}>
            <Text type="supporting" color="secondary">Endpoint</Text>
            <Text weight="semibold">
              {getProviderHint(event.provider).label} / {event.account_slug}
            </Text>
          </Stack>
        </Card>
        <Card padding={3}>
          <Stack gap={0.5}>
            <Text type="supporting" color="secondary">External ID</Text>
            <Text type="code" maxLines={1}>{event.external_id}</Text>
          </Stack>
        </Card>
        <Card padding={3}>
          <Stack gap={0.5}>
            <Text type="supporting" color="secondary">Received</Text>
            <Text>{formatTimestamp(event.received_at, tz)}</Text>
          </Stack>
        </Card>
        <Card padding={3}>
          <Stack gap={0.5}>
            <Text type="supporting" color="secondary">Delivered</Text>
            <Text>{formatTimestamp(event.delivered_at, tz)}</Text>
          </Stack>
        </Card>
      </Grid>

      <Grid columns={{ minWidth: 380, max: 2 }} gap={5}>
        {/* Incoming Webhook */}
        <Card padding={5}>
          <Stack gap={4}>
            <HStack justify="between" align="center">
              <Heading level={3}>Incoming Webhook</Heading>
              <TabList value={payloadView} onChange={setPayloadView} size="sm">
                <Tab value="raw" label="Raw JSON" />
                <Tab value="table" label="Fields" />
              </TabList>
            </HStack>

            {payloadView === "raw" ? (
              <CodeBlock
                title="Payload"
                language="json"
                code={JSON.stringify(event.payload ?? {}, null, 2)}
                maxHeight={440}
                width="100%"
              />
            ) : (
              <div style={{ maxHeight: 440, overflow: "auto" }}>
                <div className="kv-grid">
                  {flattened.map((entry) => (
                    <div key={entry.path} className="kv-row">
                      <span className="kv-key">{entry.path}</span>
                      <span className="kv-val">{entry.value}</span>
                    </div>
                  ))}
                </div>
              </div>
            )}

            <Divider />

            <CodeBlock
              title="Headers"
              language="json"
              code={JSON.stringify(event.headers ?? {}, null, 2)}
              maxHeight={240}
              width="100%"
              isCollapsible
            />
          </Stack>
        </Card>

        {/* Outgoing Delivery */}
        <Card padding={5}>
          <Stack gap={4}>
            <Heading level={3}>Outgoing Delivery</Heading>

            <Stack gap={1}>
              <Text type="supporting" color="secondary">Destination URL</Text>
              <Text type="code">
                {event.delivery_url || "None (notification-only mode)"}
              </Text>
            </Stack>

            <HStack gap={4} wrap="wrap">
              <Stack gap={0.5}>
                <Text type="supporting" color="secondary">Attempts</Text>
                <Text weight="semibold">{event.delivery_attempts}</Text>
              </Stack>
              {event.delivery_response_code !== undefined && event.delivery_response_code !== null && (
                <Stack gap={0.5}>
                  <Text type="supporting" color="secondary">Last HTTP Status</Text>
                  <Badge
                    variant={
                      event.delivery_response_code >= 200 && event.delivery_response_code < 300
                        ? "success"
                        : "error"
                    }
                    label={`HTTP ${event.delivery_response_code}`}
                  />
                </Stack>
              )}
              {event.next_delivery_at && event.delivery_status === "pending" && (
                <Stack gap={0.5}>
                  <Text type="supporting" color="secondary">Next Retry</Text>
                  <Text>{formatTimestamp(event.next_delivery_at, tz)}</Text>
                </Stack>
              )}
            </HStack>

            {event.delivery_response_body && (
              <CodeBlock
                title="Last Response Body"
                code={event.delivery_response_body}
                maxHeight={180}
                width="100%"
              />
            )}

            <Divider />

            <Stack gap={3}>
              <Heading level={4}>Attempt History</Heading>
              {(event.delivery_history?.length ?? 0) > 0 ? (
                <Stack gap={2}>
                  {(event.delivery_history || []).map((att) => (
                    <Card key={att.attempt} padding={3} variant="muted">
                      <Stack gap={1}>
                        <HStack justify="between" align="center">
                          <HStack gap={2} align="center">
                            <Text weight="semibold">Attempt #{att.attempt}</Text>
                            <Badge
                              variant={att.success ? "success" : "error"}
                              label={att.success ? "Success" : "Failed"}
                            />
                            {att.status_code && <Text type="code">HTTP {att.status_code}</Text>}
                          </HStack>
                          <Text type="supporting" color="secondary">
                            {formatTimestamp(att.timestamp, tz)}
                          </Text>
                        </HStack>
                        {att.error && (
                          <Text type="code" color="secondary">{att.error}</Text>
                        )}
                      </Stack>
                    </Card>
                  ))}
                </Stack>
              ) : (
                <Text type="supporting" color="secondary">No delivery attempts recorded yet.</Text>
              )}
            </Stack>
          </Stack>
        </Card>
      </Grid>
    </Stack>
  );
}
