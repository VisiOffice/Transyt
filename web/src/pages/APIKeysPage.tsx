import { useState } from "react";
import { Copy, Plus, Trash2 } from "lucide-react";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { Badge } from "@astryxdesign/core/Badge";
import { Banner } from "@astryxdesign/core/Banner";
import { Table } from "@astryxdesign/core/Table";
import { Dialog, DialogHeader } from "@astryxdesign/core/Dialog";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Selector } from "@astryxdesign/core/Selector";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import { useAPIKeys, useCreateAPIKey, useDeleteAPIKey, useMe } from "../api/hooks";
import type { APIKey } from "../api/types";
import { formatTimestamp } from "../lib/format";

export default function APIKeysPage() {
  const showToast = useToast();
  const { data: me } = useMe();
  const { data: keys, isLoading } = useAPIKeys();
  const createKey = useCreateAPIKey();
  const deleteKey = useDeleteAPIKey();

  const [modalOpen, setModalOpen] = useState(false);
  const [name, setName] = useState("");
  const [scopes, setScopes] = useState("read,write");
  const [createdSecret, setCreatedSecret] = useState("");

  const tz = me?.organization?.timezone;

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim()) return;
    try {
      const created = await createKey.mutateAsync({ name: name.trim(), scopes });
      setCreatedSecret(created.key || "");
      setName("");
      setModalOpen(false);
      showToast({ body: "API key created — copy it now, it won't be shown again" });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Failed to create key" });
    }
  };

  if (isLoading) {
    return (
      <Stack align="center" justify="center" height={240}>
        <Spinner />
      </Stack>
    );
  }

  return (
    <Stack gap={5}>
      <HStack justify="between" align="center" wrap="wrap" gap={3}>
        <Stack gap={1}>
          <Heading level={1}>API Keys</Heading>
          <Text color="secondary">
            Organisation-scoped Bearer tokens for scripts, CI, and webhook automation
          </Text>
        </Stack>
        <Button
          variant="primary"
          label="Create API Key"
          icon={<Plus size={15} />}
          onClick={() => setModalOpen(true)}
        />
      </HStack>

      {createdSecret && (
        <Banner
          status="success"
          title="Save your new API key now"
          description="For security, this secret will not be displayed again."
          isDismissable
          onDismiss={() => setCreatedSecret("")}
          endContent={
            <Button
              variant="secondary"
              size="sm"
              label="Copy key"
              icon={<Copy size={14} />}
              onClick={() => {
                navigator.clipboard.writeText(createdSecret);
                showToast({ body: "API key copied" });
              }}
            />
          }
        >
          <Text type="code">{createdSecret}</Text>
        </Banner>
      )}

      <Card padding={4}>
      {(keys?.length ?? 0) > 0 ? (
        <Table<APIKey>
          data={keys || []}
          idKey="id"
          hasHover
          columns={[
            { key: "name", header: "Name" },
            {
              key: "prefix",
              header: "Prefix",
              renderCell: (k) => <Text type="code">{k.key_prefix}…</Text>,
            },
            {
              key: "scopes",
              header: "Scopes",
              renderCell: (k) => <Badge variant="info" label={k.scopes} />,
            },
            {
              key: "last_used",
              header: "Last Used",
              renderCell: (k) => (
                <Text type="supporting" color="secondary">
                  {formatTimestamp(k.last_used_at, tz)}
                </Text>
              ),
            },
            {
              key: "created",
              header: "Created",
              renderCell: (k) => (
                <Text type="supporting" color="secondary">
                  {formatTimestamp(k.created_at, tz)}
                </Text>
              ),
            },
            {
              key: "actions",
              header: "",
              renderCell: (k) => (
                <HStack justify="end">
                  <Button
                    variant="ghost"
                    size="sm"
                    isIconOnly
                    label="Revoke API key"
                    icon={<Trash2 size={14} />}
                    onClick={async () => {
                      if (!window.confirm(`Revoke API key "${k.name}"?`)) return;
                      await deleteKey.mutateAsync(k.id);
                      showToast({ body: "API key revoked" });
                    }}
                  />
                </HStack>
              ),
            },
          ]}
        />
      ) : (
        <EmptyState
          title="No API keys yet"
          description="Create an API key to query events or manage endpoints programmatically."
          actions={
            <Button
              variant="primary"
              label="Create API Key"
              onClick={() => setModalOpen(true)}
            />
          }
        />
      )}
      </Card>

      <Dialog isOpen={modalOpen} onOpenChange={setModalOpen} width={440} purpose="form">
        <DialogHeader
          title="Create API key"
          subtitle="Keys are scoped strictly to this organisation."
          onOpenChange={setModalOpen}
        />
        <form onSubmit={handleCreate}>
          <Stack gap={4} padding={4}>
            <TextInput
              label="Key name"
              value={name}
              onChange={setName}
              placeholder="e.g. Production Replay Script"
              isRequired
            />
            <Selector
              label="Scopes"
              value={scopes}
              onChange={setScopes}
              options={[
                { value: "read", label: "Read only (events & endpoints)" },
                { value: "read,write", label: "Read & Write (replay, manage endpoints)" },
                { value: "read,write,admin", label: "Admin (full org access)" },
              ]}
            />
            <HStack gap={2} justify="end">
              <Button variant="secondary" label="Cancel" onClick={() => setModalOpen(false)} />
              <Button
                type="submit"
                variant="primary"
                label="Generate key"
                isLoading={createKey.isPending}
              />
            </HStack>
          </Stack>
        </form>
      </Dialog>
    </Stack>
  );
}
