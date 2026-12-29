import { useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { ArrowLeft, Copy, Eye, EyeOff, Plus, RefreshCw } from "lucide-react";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { TextInput } from "@astryxdesign/core/TextInput";
import { TextArea } from "@astryxdesign/core/TextArea";
import { Badge } from "@astryxdesign/core/Badge";
import { EmptyState } from "@astryxdesign/core/EmptyState";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useToast } from "@astryxdesign/core/Toast";
import {
  useProject,
  useProviderAccounts,
  useRotateProjectSecret,
  useUpdateProject,
} from "../api/hooks";
import { getProviderHint } from "../lib/format";
import CreateEndpointDialog from "../components/CreateEndpointDialog";

export default function ProjectDetailPage() {
  const { id = "" } = useParams();
  const navigate = useNavigate();
  const showToast = useToast();

  const { data: project, isLoading, error } = useProject(id);
  const { data: accounts } = useProviderAccounts();
  const updateProject = useUpdateProject(id);
  const rotateSecret = useRotateProjectSecret(id);

  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [deliveryURL, setDeliveryURL] = useState("");
  const [showSecret, setShowSecret] = useState(false);
  const [addEndpointOpen, setAddEndpointOpen] = useState(false);

  useEffect(() => {
    if (project) {
      setName(project.name);
      setDescription(project.description || "");
      setDeliveryURL(project.delivery_url || "");
    }
  }, [project]);

  if (isLoading) {
    return (
      <Stack align="center" justify="center" height={240}>
        <Spinner />
      </Stack>
    );
  }

  if (!project) {
    const isAuthErr =
      error && typeof error === "object" && "status" in error && (error as { status?: number }).status === 401;
    return (
      <EmptyState
        title={isAuthErr ? "Session expired" : "Project not found"}
        description={isAuthErr ? "Please sign in again to continue." : undefined}
        actions={
          isAuthErr ? (
            <Button label="Sign in" onClick={() => window.location.reload()} />
          ) : (
            <Button label="Back to Endpoints" onClick={() => navigate("/endpoints")} />
          )
        }
      />
    );
  }

  const projectAccounts = (accounts || []).filter((a) => a.project_id === id);

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await updateProject.mutateAsync({
        name: name.trim(),
        description: description.trim(),
        delivery_url: deliveryURL.trim(),
      });
      showToast({ body: "Project updated" });
    } catch (err) {
      showToast({ type: "error", body: err instanceof Error ? err.message : "Update failed" });
    }
  };

  return (
    <Stack gap={5}>
      <HStack gap={3} align="center">
        <Button
          variant="ghost"
          size="sm"
          label="Endpoints"
          icon={<ArrowLeft size={15} />}
          onClick={() => navigate("/endpoints")}
        />
        <Stack gap={0.5}>
          <Heading level={1}>{project.name}</Heading>
          <Text type="code" color="secondary">{project.slug}</Text>
        </Stack>
      </HStack>

      <Card padding={5}>
        <Stack gap={4}>
          <Heading level={3}>Project Delivery Secret</Heading>
          <HStack gap={2} align="end">
            <TextInput
              label="HMAC-SHA256 signing secret (X-Transyt-Signature)"
              value={showSecret ? project.delivery_secret || "" : "••••••••••••••••••••••••••••••••"}
              isReadOnly
              width="100%"
            />
            <Button
              variant="secondary"
              isIconOnly
              label="Toggle secret visibility"
              icon={showSecret ? <EyeOff size={15} /> : <Eye size={15} />}
              onClick={() => setShowSecret((s) => !s)}
            />
            <Button
              variant="secondary"
              isIconOnly
              label="Copy secret"
              icon={<Copy size={15} />}
              onClick={() => {
                navigator.clipboard.writeText(project.delivery_secret || "");
                showToast({ body: "Delivery secret copied" });
              }}
            />
            <Button
              variant="secondary"
              label="Rotate"
              icon={<RefreshCw size={15} />}
              isLoading={rotateSecret.isPending}
              onClick={async () => {
                if (!window.confirm("Rotate project delivery secret? Consumers must update immediately.")) return;
                await rotateSecret.mutateAsync();
                showToast({ body: "Project delivery secret rotated" });
              }}
            />
          </HStack>
        </Stack>
      </Card>

      <Card padding={5}>
        <form onSubmit={handleSave}>
          <Stack gap={4}>
            <Heading level={3}>Settings</Heading>
            <TextInput label="Name" value={name} onChange={setName} isRequired />
            <TextArea label="Description" value={description} onChange={setDescription} isOptional />
            <TextInput
              label="Default Delivery URL"
              type="url"
              value={deliveryURL}
              onChange={setDeliveryURL}
              placeholder="https://api.example.com/webhooks/transyt"
              description="Inherited by all endpoints in this project unless overridden."
              isOptional
            />
            <HStack justify="end">
              <Button
                type="submit"
                variant="primary"
                label="Save changes"
                isLoading={updateProject.isPending}
              />
            </HStack>
          </Stack>
        </form>
      </Card>

      <Stack gap={3}>
        <HStack justify="between" align="center">
          <Heading level={3}>Endpoints in {project.name} ({projectAccounts.length})</Heading>
          <Button
            variant="primary"
            size="sm"
            label="Add Endpoint"
            icon={<Plus size={14} />}
            onClick={() => setAddEndpointOpen(true)}
          />
        </HStack>
        {projectAccounts.length > 0 ? (
          <Stack gap={2}>
            {projectAccounts.map((a) => (
              <Card key={a.id} padding={3}>
                <HStack justify="between" align="center">
                  <Stack gap={0.5}>
                    <Text weight="semibold">
                      {getProviderHint(a.provider).label} / <span className="mono">{a.account_slug}</span>
                    </Text>
                    <Text type="code" color="secondary">{a.webhook_url}</Text>
                  </Stack>
                  <HStack gap={2} align="center">
                    <Badge variant={a.enabled ? "success" : "neutral"} label={a.enabled ? "Active" : "Disabled"} />
                    <Button
                      variant="secondary"
                      size="sm"
                      label="Configure"
                      onClick={() => navigate(`/endpoints/${a.id}`)}
                    />
                  </HStack>
                </HStack>
              </Card>
            ))}
          </Stack>
        ) : (
          <EmptyState
            title="No endpoints in this project"
            description="Create a new endpoint and assign it to this project."
            isCompact
          />
        )}
      </Stack>

      <CreateEndpointDialog
        isOpen={addEndpointOpen}
        onOpenChange={setAddEndpointOpen}
        defaultProjectId={project.id}
      />
    </Stack>
  );
}
