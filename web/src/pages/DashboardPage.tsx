import { useNavigate } from "react-router-dom";
import { RotateCcw, Plus, ArrowRight } from "lucide-react";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Grid } from "@astryxdesign/core/Grid";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { Badge } from "@astryxdesign/core/Badge";
import { StatusDot } from "@astryxdesign/core/StatusDot";
import { Table } from "@astryxdesign/core/Table";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import { useEvents, useMe, useProviderAccounts, useReplayFailed, useStats } from "../api/hooks";
import type { WebhookEvent } from "../api/types";
import { formatTimestamp, getProviderHint, statusDotVariant } from "../lib/format";

export default function DashboardPage() {
  const navigate = useNavigate();
  const showToast = useToast();
  const { data: me } = useMe();
  const { data: stats, isLoading: statsLoading } = useStats();
  const { data: eventsData, isLoading: eventsLoading } = useEvents({ per_page: 10 });
  const { data: accounts } = useProviderAccounts();
  const replayFailed = useReplayFailed();
  const tz = me?.organization?.timezone;

  const handleReplayFailed = async () => {
    try {
      const res = await replayFailed.mutateAsync(undefined);
      showToast({ body: `Queued ${res.replayed} failed event(s) for replay` });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Replay failed" });
    }
  };

  if (statsLoading || eventsLoading) {
    return (
      <Stack align="center" justify="center" height={240}>
        <Spinner />
      </Stack>
    );
  }

  const recentEvents = eventsData?.events || [];

  return (
    <Stack gap={6}>
      <HStack justify="between" align="center" wrap="wrap" gap={3}>
        <Stack gap={1}>
          <Heading level={1}>Dashboard</Heading>
          <Text color="secondary">Last 24 hours across your webhook gateway</Text>
        </Stack>
        <HStack gap={2}>
          {(stats?.failed_24h ?? 0) > 0 && (
            <Button
              variant="secondary"
              label={`Replay ${stats?.failed_24h} failed`}
              icon={<RotateCcw size={15} />}
              isLoading={replayFailed.isPending}
              onClick={handleReplayFailed}
            />
          )}
          <Button
            variant="primary"
            label="Add Endpoint"
            icon={<Plus size={15} />}
            onClick={() => navigate("/endpoints")}
          />
        </HStack>
      </HStack>

      <Grid columns={{ minWidth: 200, max: 4 }} gap={4}>
        <Card padding={4}>
          <Stack gap={1}>
            <Text type="supporting" color="secondary">Active Endpoints</Text>
            <Heading level={2}>{stats?.active_accounts ?? 0}</Heading>
            <Text type="supporting" color="secondary">
              of {stats?.total_accounts ?? 0} configured ({stats?.total_projects ?? 0} projects)
            </Text>
          </Stack>
        </Card>

        <Card padding={4}>
          <Stack gap={1}>
            <Text type="supporting" color="secondary">Events (24h)</Text>
            <Heading level={2}>{stats?.events_24h ?? 0}</Heading>
            <Text type="supporting" color="secondary">
              {stats?.pending_24h ?? 0} pending · {stats?.rejected_24h ?? 0} rejected
            </Text>
          </Stack>
        </Card>

        <Card padding={4}>
          <Stack gap={1}>
            <Text type="supporting" color="secondary">Delivered (24h)</Text>
            <Heading level={2}>{stats?.delivered_24h ?? 0}</Heading>
            <Text type="supporting" color="secondary">2xx responses</Text>
          </Stack>
        </Card>

        <Card padding={4}>
          <Stack gap={1}>
            <Text type="supporting" color="secondary">Failed (24h)</Text>
            <Heading level={2}>{stats?.failed_24h ?? 0}</Heading>
            <Text type="supporting" color="secondary">exhausted retries</Text>
          </Stack>
        </Card>
      </Grid>

      <Card padding={5}>
        <Stack gap={4}>
          <HStack justify="between" align="center">
            <Stack gap={0.5}>
              <Heading level={3}>Recent Events</Heading>
              <Text type="supporting" color="secondary">Latest webhooks received across your endpoints</Text>
            </Stack>
            <Button
              variant="ghost"
              size="sm"
              label="View all events"
              endContent={<ArrowRight size={14} />}
              onClick={() => navigate("/events")}
            />
          </HStack>

          {recentEvents.length > 0 ? (
            <Table<WebhookEvent>
              data={recentEvents}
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
                  key: "provider",
                  header: "Endpoint",
                  renderCell: (ev) => (
                    <Text>
                      {getProviderHint(ev.provider).label} / <span className="mono">{ev.account_slug}</span>
                    </Text>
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
                      onClick={() => navigate(`/events/${ev.id}`)}
                    />
                  ),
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
              ]}
            />
          ) : (
            <EmptyState
              title="No webhook events yet"
              description="Point a provider at one of your Transyt ingest URLs to start capturing events."
              actions={
                <Button
                  variant="primary"
                  label="Configure an endpoint"
                  onClick={() => navigate("/endpoints")}
                />
              }
            />
          )}
        </Stack>
      </Card>

      {(accounts?.length ?? 0) > 0 && (
        <Stack gap={3}>
          <HStack justify="between" align="center">
            <Heading level={3}>Configured Endpoints</Heading>
            <Button
              variant="ghost"
              size="sm"
              label="Manage endpoints"
              endContent={<ArrowRight size={14} />}
              onClick={() => navigate("/endpoints")}
            />
          </HStack>
          <Grid columns={{ minWidth: 260, max: 3 }} gap={3}>
            {(accounts || []).slice(0, 6).map((a) => (
              <Card key={a.id} padding={4}>
                <Stack gap={2}>
                  <HStack justify="between" align="center">
                    <Text weight="semibold">{getProviderHint(a.provider).label}</Text>
                    <Badge
                      variant={a.enabled ? "success" : "neutral"}
                      label={a.enabled ? "Active" : "Disabled"}
                    />
                  </HStack>
                  <Text type="supporting" color="secondary" className="mono">
                    {a.account_slug}
                  </Text>
                  <Button
                    variant="secondary"
                    size="sm"
                    label="Configure"
                    onClick={() => navigate(`/endpoints/${a.id}`)}
                  />
                </Stack>
              </Card>
            ))}
          </Grid>
        </Stack>
      )}
    </Stack>
  );
}
