import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Copy, Plus, Trash2, ExternalLink } from "lucide-react";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { Badge } from "@astryxdesign/core/Badge";
import { Table } from "@astryxdesign/core/Table";
import { TabList, Tab } from "@astryxdesign/core/TabList";
import { Dialog, DialogHeader } from "@astryxdesign/core/Dialog";
import { TextInput } from "@astryxdesign/core/TextInput";
import { TextArea } from "@astryxdesign/core/TextArea";
import { Selector } from "@astryxdesign/core/Selector";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Banner } from "@astryxdesign/core/Banner";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import {
  useCreateProject,
  useCreateProviderAccount,
  useDeleteProject,
  useDeleteProviderAccount,
  useProjects,
  useProviderAccounts,
  useProvidersCatalog,
} from "../api/hooks";
import type { Project, ProviderAccount } from "../api/types";
import { getProviderHint } from "../lib/format";

export default function EndpointsPage() {
  const navigate = useNavigate();
  const showToast = useToast();

  const [tab, setTab] = useState("endpoints");
  const [filterProvider, setFilterProvider] = useState("all");
  const [filterProject, setFilterProject] = useState("all");

  // Create Endpoint modal
  const [addEndpointOpen, setAddEndpointOpen] = useState(false);
  const [newProvider, setNewProvider] = useState("stripe");
  const [newSlug, setNewSlug] = useState("");
  const [newProjectId, setNewProjectId] = useState("");
  const [newDeliveryURL, setNewDeliveryURL] = useState("");

  // Create Project modal
  const [addProjectOpen, setAddProjectOpen] = useState(false);
  const [projName, setProjName] = useState("");
  const [projDesc, setProjDesc] = useState("");
  const [projDeliveryURL, setProjDeliveryURL] = useState("");

  const { data: accounts, isLoading: accountsLoading } = useProviderAccounts();
  const { data: projects, isLoading: projectsLoading } = useProjects();
  const { data: catalog } = useProvidersCatalog();

  const createAccount = useCreateProviderAccount();
  const deleteAccount = useDeleteProviderAccount();
  const createProject = useCreateProject();
  const deleteProject = useDeleteProject();

  const providerOptions = (catalog?.providers || []).map((p) => ({
    value: p,
    label: `${getProviderHint(p).label} (${catalog?.categories[p] || "Other"})`,
  }));

  const projectOptions = [
    { value: "", label: "No project" },
    ...(projects || []).map((p) => ({ value: p.id, label: p.name })),
  ];

  const filteredAccounts = (accounts || []).filter((a) => {
    if (filterProvider !== "all" && a.provider !== filterProvider) return false;
    if (filterProject !== "all" && (a.project_id || "none") !== filterProject) return false;
    return true;
  });

  const handleCreateEndpoint = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newSlug.trim()) return;
    try {
      const created = await createAccount.mutateAsync({
        provider: newProvider,
        account_slug: newSlug.trim(),
        project_id: newProjectId || null,
        delivery_url: newDeliveryURL.trim(),
        skip_signature_verification: getProviderHint(newProvider).authMode === "skip",
      });
      showToast({ body: "Endpoint created — configure signing secret & destinations" });
      setAddEndpointOpen(false);
      setNewSlug("");
      setNewDeliveryURL("");
      navigate(`/endpoints/${created.id}`);
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Failed to create endpoint" });
    }
  };

  const handleCreateProject = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!projName.trim()) return;
    try {
      const created = await createProject.mutateAsync({
        name: projName.trim(),
        description: projDesc.trim(),
        delivery_url: projDeliveryURL.trim(),
      });
      showToast({ body: `Created project ${created.name}` });
      setAddProjectOpen(false);
      setProjName("");
      setProjDesc("");
      setProjDeliveryURL("");
      navigate(`/projects/${created.id}`);
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Failed to create project" });
    }
  };

  if (accountsLoading || projectsLoading) {
    return (
      <Stack align="center" justify="center" height={240}>
        <Spinner />
      </Stack>
    );
  }

  const hint = getProviderHint(newProvider);

  return (
    <Stack gap={5}>
      <HStack justify="between" align="center" wrap="wrap" gap={3}>
        <Stack gap={1}>
          <Heading level={1}>Endpoints</Heading>
          <Text color="secondary">
            Manage inbound webhook providers and project delivery defaults
          </Text>
        </Stack>
        <HStack gap={2}>
          <Button
            variant="secondary"
            label="New Project"
            icon={<Plus size={15} />}
            onClick={() => setAddProjectOpen(true)}
          />
          <Button
            variant="primary"
            label="Add Endpoint"
            icon={<Plus size={15} />}
            onClick={() => setAddEndpointOpen(true)}
          />
        </HStack>
      </HStack>

      <TabList value={tab} onChange={setTab} hasDivider>
        <Tab value="endpoints" label={`Endpoints (${accounts?.length ?? 0})`} />
        <Tab value="projects" label={`Projects (${projects?.length ?? 0})`} />
      </TabList>

      <Card padding={4}>
      {tab === "endpoints" ? (
        <Stack gap={4}>
          <HStack gap={3} wrap="wrap">
            <Selector
              label="Provider"
              isLabelHidden
              size="sm"
              width={200}
              value={filterProvider}
              onChange={setFilterProvider}
              options={[
                { value: "all", label: "All Providers" },
                ...Array.from(new Set((accounts || []).map((a) => a.provider)))
                  .sort()
                  .map((p) => ({ value: p, label: getProviderHint(p).label })),
              ]}
            />
            <Selector
              label="Project"
              isLabelHidden
              size="sm"
              width={200}
              value={filterProject}
              onChange={setFilterProject}
              options={[
                { value: "all", label: "All Projects" },
                { value: "none", label: "No Project" },
                ...(projects || []).map((p) => ({ value: p.id, label: p.name })),
              ]}
            />
          </HStack>

          {filteredAccounts.length > 0 ? (
            <Table<ProviderAccount>
              data={filteredAccounts}
              idKey="id"
              hasHover
              columns={[
                {
                  key: "provider",
                  header: "Provider",
                  renderCell: (a) => (
                    <Button
                      variant="ghost"
                      size="sm"
                      label={`${getProviderHint(a.provider).label} / ${a.account_slug}`}
                      onClick={() => navigate(`/endpoints/${a.id}`)}
                    />
                  ),
                },
                {
                  key: "project",
                  header: "Project",
                  renderCell: (a) =>
                    a.project_id ? (
                      <Button
                        variant="ghost"
                        size="sm"
                        label={a.project_name || a.project_slug}
                        onClick={() => navigate(`/projects/${a.project_id}`)}
                      />
                    ) : (
                      <Text color="secondary">—</Text>
                    ),
                },
                {
                  key: "webhook_url",
                  header: "Ingest URL",
                  renderCell: (a) => (
                    <HStack gap={2} align="center">
                      <Text type="code" maxLines={1}>
                        {a.webhook_url}
                      </Text>
                      <Button
                        variant="ghost"
                        size="sm"
                        isIconOnly
                        label="Copy webhook URL"
                        icon={<Copy size={14} />}
                        onClick={() => {
                          navigator.clipboard.writeText(a.webhook_url);
                          showToast({ body: "Ingest URL copied" });
                        }}
                      />
                    </HStack>
                  ),
                },
                {
                  key: "status",
                  header: "Status",
                  renderCell: (a) => (
                    <Badge
                      variant={a.enabled ? "success" : "neutral"}
                      label={a.enabled ? "Active" : "Disabled"}
                    />
                  ),
                },
                {
                  key: "actions",
                  header: "",
                  renderCell: (a) => (
                    <HStack gap={1} justify="end">
                      <Button
                        variant="secondary"
                        size="sm"
                        label="Open"
                        icon={<ExternalLink size={14} />}
                        onClick={() => navigate(`/endpoints/${a.id}`)}
                      />
                      <Button
                        variant="ghost"
                        size="sm"
                        isIconOnly
                        label="Delete endpoint"
                        icon={<Trash2 size={14} />}
                        onClick={async () => {
                          if (!window.confirm(`Delete ${a.provider}/${a.account_slug}?`)) return;
                          await deleteAccount.mutateAsync(a.id);
                          showToast({ body: "Endpoint deleted" });
                        }}
                      />
                    </HStack>
                  ),
                },
              ]}
            />
          ) : (
            <EmptyState
              title="No webhook endpoints yet"
              description="Add a provider account to generate a verified ingest URL."
              actions={
                <Button
                  variant="primary"
                  label="Add Endpoint"
                  onClick={() => setAddEndpointOpen(true)}
                />
              }
            />
          )}
        </Stack>
      ) : (projects?.length ?? 0) > 0 ? (
        <Table<Project>
          data={projects || []}
          idKey="id"
          hasHover
          columns={[
            {
              key: "name",
              header: "Project",
              renderCell: (p) => (
                <Button
                  variant="ghost"
                  size="sm"
                  label={p.name}
                  onClick={() => navigate(`/projects/${p.id}`)}
                />
              ),
            },
            {
              key: "slug",
              header: "Slug",
              renderCell: (p) => <Text type="code">{p.slug}</Text>,
            },
            {
              key: "delivery_url",
              header: "Default Delivery URL",
              renderCell: (p) => (
                <Text type="supporting" color="secondary" maxLines={1}>
                  {p.delivery_url || "Notification-only (none)"}
                </Text>
              ),
            },
            {
              key: "count",
              header: "Endpoints",
              renderCell: (p) => <Text>{p.provider_account_count ?? 0}</Text>,
            },
            {
              key: "actions",
              header: "",
              renderCell: (p) => (
                <HStack gap={1} justify="end">
                  <Button
                    variant="secondary"
                    size="sm"
                    label="Settings"
                    onClick={() => navigate(`/projects/${p.id}`)}
                  />
                  <Button
                    variant="ghost"
                    size="sm"
                    isIconOnly
                    label="Delete project"
                    icon={<Trash2 size={14} />}
                    onClick={async () => {
                      if (!window.confirm(`Delete project "${p.name}"?`)) return;
                      await deleteProject.mutateAsync(p.id);
                      showToast({ body: "Project deleted" });
                    }}
                  />
                </HStack>
              ),
            },
          ]}
        />
      ) : (
        <EmptyState
          title="No projects yet"
          description="Group related provider accounts under a project to share a default delivery URL and signing secret."
          actions={
            <Button
              variant="primary"
              label="Create Project"
              onClick={() => setAddProjectOpen(true)}
            />
          }
        />
      )}
      </Card>

      {/* Add Endpoint Dialog */}
      <Dialog isOpen={addEndpointOpen} onOpenChange={setAddEndpointOpen} width={520} purpose="form">
        <DialogHeader
          title="Add webhook endpoint"
          subtitle="Choose a provider and unique slug to generate your ingest URL."
          onOpenChange={setAddEndpointOpen}
        />
        <form onSubmit={handleCreateEndpoint}>
          <Stack gap={4} padding={4}>
            <Selector
              label="Provider"
              value={newProvider}
              onChange={setNewProvider}
              options={providerOptions}
              isRequired
            />
            {hint.note && <Banner status="info" title={hint.label} description={hint.note} />}
            <TextInput
              label="Account slug"
              value={newSlug}
              onChange={(v) => setNewSlug(v.toLowerCase().replace(/[^a-z0-9_-]/g, ""))}
              placeholder="e.g. billing-prod"
              description="Appears in /webhooks/{provider}/{account_slug}"
              isRequired
            />
            <Selector
              label="Project"
              value={newProjectId}
              onChange={setNewProjectId}
              options={projectOptions}
              isOptional
            />
            <TextInput
              label="Delivery URL override"
              type="url"
              value={newDeliveryURL}
              onChange={setNewDeliveryURL}
              placeholder="https://api.example.com/webhooks/transyt"
              description="Leave blank to inherit the project delivery URL or run in notification-only mode."
              isOptional
            />
            <HStack gap={2} justify="end">
              <Button variant="secondary" label="Cancel" onClick={() => setAddEndpointOpen(false)} />
              <Button
                type="submit"
                variant="primary"
                label="Create Endpoint"
                isLoading={createAccount.isPending}
              />
            </HStack>
          </Stack>
        </form>
      </Dialog>

      {/* Create Project Dialog */}
      <Dialog isOpen={addProjectOpen} onOpenChange={setAddProjectOpen} width={480} purpose="form">
        <DialogHeader
          title="Create project"
          subtitle="Share a default delivery URL and HMAC verification secret across endpoints."
          onOpenChange={setAddProjectOpen}
        />
        <form onSubmit={handleCreateProject}>
          <Stack gap={4} padding={4}>
            <TextInput
              label="Project name"
              value={projName}
              onChange={setProjName}
              placeholder="e.g. Core Billing"
              isRequired
            />
            <TextArea
              label="Description"
              value={projDesc}
              onChange={setProjDesc}
              placeholder="Optional summary of this application"
              isOptional
            />
            <TextInput
              label="Default delivery URL"
              type="url"
              value={projDeliveryURL}
              onChange={setProjDeliveryURL}
              placeholder="https://api.example.com/webhooks/transyt"
              isOptional
            />
            <HStack gap={2} justify="end">
              <Button variant="secondary" label="Cancel" onClick={() => setAddProjectOpen(false)} />
              <Button
                type="submit"
                variant="primary"
                label="Create Project"
                isLoading={createProject.isPending}
              />
            </HStack>
          </Stack>
        </form>
      </Dialog>
    </Stack>
  );
}
