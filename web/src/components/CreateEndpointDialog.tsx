import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Check } from "lucide-react";
import { Text } from "@astryxdesign/core/Text";
import { Stack, HStack } from "@astryxdesign/core/Stack";
import { Button } from "@astryxdesign/core/Button";
import { Badge } from "@astryxdesign/core/Badge";
import { Dialog, DialogHeader } from "@astryxdesign/core/Dialog";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Selector } from "@astryxdesign/core/Selector";
import { Banner } from "@astryxdesign/core/Banner";
import { useToast } from "@astryxdesign/core/Toast";
import {
  useCreateProviderAccount,
  useProjects,
  useProvidersCatalog,
} from "../api/hooks";
import { getProviderHint } from "../lib/format";

interface CreateEndpointDialogProps {
  isOpen: boolean;
  onOpenChange: (open: boolean) => void;
  defaultProjectId?: string;
}

const AUTH_MODE_LABEL: Record<string, string> = {
  hmac: "HMAC signature",
  certificate: "X.509 certificate",
  url_key: "URL key",
  skip: "Verification optional",
};

export default function CreateEndpointDialog({
  isOpen,
  onOpenChange,
  defaultProjectId = "",
}: CreateEndpointDialogProps) {
  const navigate = useNavigate();
  const showToast = useToast();

  const { data: projects } = useProjects();
  const { data: catalog } = useProvidersCatalog();
  const createAccount = useCreateProviderAccount();

  const [provider, setProvider] = useState("stripe");
  const [search, setSearch] = useState("");
  const [category, setCategory] = useState("All");
  const [slug, setSlug] = useState("");
  const [projectId, setProjectId] = useState(defaultProjectId);
  const [deliveryURL, setDeliveryURL] = useState("");

  useEffect(() => {
    if (isOpen) {
      setProjectId(defaultProjectId);
      setSearch("");
      setCategory("All");
    }
  }, [isOpen, defaultProjectId]);

  const providers = useMemo(() => {
    const names = catalog?.providers || [];
    const cats = catalog?.categories || {};
    return names.map((id) => {
      const hint = getProviderHint(id);
      return {
        id,
        label: hint.label,
        category: cats[id] || "Other",
        hint,
      };
    });
  }, [catalog]);

  const categories = useMemo(() => {
    const set = new Set<string>();
    for (const p of providers) {
      set.add(p.category);
    }
    return ["All", ...Array.from(set).sort()];
  }, [providers]);

  const filteredProviders = useMemo(() => {
    const q = search.trim().toLowerCase();
    return providers.filter((p) => {
      if (category !== "All" && p.category !== category) return false;
      if (!q) return true;
      return (
        p.label.toLowerCase().includes(q) ||
        p.id.toLowerCase().includes(q) ||
        p.category.toLowerCase().includes(q)
      );
    });
  }, [providers, category, search]);

  const projectOptions = useMemo(
    () => [
      { value: "", label: "No project" },
      ...(projects || []).map((p) => ({ value: p.id, label: p.name })),
    ],
    [projects]
  );

  const selectedHint = getProviderHint(provider);
  const selectedCategory = catalog?.categories?.[provider] || "Other";

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!slug.trim()) return;
    try {
      const created = await createAccount.mutateAsync({
        provider,
        account_slug: slug.trim(),
        project_id: projectId || null,
        delivery_url: deliveryURL.trim(),
        skip_signature_verification: selectedHint.authMode === "skip",
      });
      showToast({ body: "Endpoint created — configure signing secret & destinations" });
      onOpenChange(false);
      setSlug("");
      setDeliveryURL("");
      navigate(`/endpoints/${created.id}`);
    } catch (err) {
      showToast({
        type: "error",
        body: err instanceof Error ? err.message : "Failed to create endpoint",
      });
    }
  };

  return (
    <Dialog isOpen={isOpen} onOpenChange={onOpenChange} width={880} purpose="form">
      <DialogHeader
        title="Add webhook endpoint"
        subtitle="Choose a provider by category or search, then set your slug and delivery target."
        onOpenChange={onOpenChange}
      />
      <form onSubmit={handleSubmit}>
        <div className="endpoint-modal-grid">
          {/* Left: searchable categorized provider picker */}
          <div className="provider-picker-panel">
            <TextInput
              label="Search providers"
              isLabelHidden
              type="search"
              value={search}
              onChange={setSearch}
              placeholder="Search providers (e.g. Stripe, Email, Banking)..."
            />

            <div className="provider-category-pills" role="tablist" aria-label="Provider categories">
              {categories.map((cat) => (
                <button
                  key={cat}
                  type="button"
                  role="tab"
                  aria-selected={category === cat}
                  className={`provider-category-pill${category === cat ? " is-active" : ""}`}
                  onClick={() => setCategory(cat)}
                >
                  {cat}
                </button>
              ))}
            </div>

            <div className="provider-card-grid">
              {filteredProviders.length > 0 ? (
                filteredProviders.map((p) => {
                  const active = p.id === provider;
                  return (
                    <button
                      key={p.id}
                      type="button"
                      className={`provider-card-option${active ? " is-selected" : ""}`}
                      onClick={() => setProvider(p.id)}
                    >
                      <div className="provider-card-option-top">
                        <span className="provider-card-option-name">{p.label}</span>
                        {active && (
                          <span className="provider-card-check" aria-hidden="true">
                            <Check size={12} />
                          </span>
                        )}
                      </div>
                      <span className="provider-card-option-cat">{p.category}</span>
                    </button>
                  );
                })
              ) : (
                <div className="provider-empty-search">
                  <Text color="secondary" type="supporting">
                    No providers matching &ldquo;{search}&rdquo;
                  </Text>
                </div>
              )}
            </div>
          </div>

          {/* Right: endpoint configuration */}
          <div className="endpoint-config-panel">
            <Stack gap={4}>
              <div className="selected-provider-summary">
                <Stack gap={1}>
                  <HStack gap={2} align="center" wrap="wrap">
                    <Text weight="semibold">{selectedHint.label}</Text>
                    <Badge variant="neutral" label={selectedCategory} />
                    <Badge
                      variant="info"
                      label={AUTH_MODE_LABEL[selectedHint.authMode] || "HMAC signature"}
                    />
                  </HStack>
                  <Text type="code" color="secondary">
                    /webhooks/{provider}/{slug.trim() || "<account_slug>"}
                  </Text>
                </Stack>
              </div>

              {selectedHint.note && (
                <Banner status="info" title={selectedHint.label} description={selectedHint.note} />
              )}

              <TextInput
                label="Account slug"
                value={slug}
                onChange={(v) => setSlug(v.toLowerCase().replace(/[^a-z0-9_-]/g, ""))}
                placeholder="e.g. billing-prod"
                description="Unique slug for this provider (lowercase letters, numbers, hyphens, underscores)."
                isRequired
              />

              <Selector
                label="Project"
                value={projectId}
                onChange={setProjectId}
                options={projectOptions}
                isOptional
              />

              <TextInput
                label="Delivery URL override"
                type="url"
                value={deliveryURL}
                onChange={setDeliveryURL}
                placeholder="https://api.example.com/webhooks/transyt"
                description="Leave blank to inherit the project delivery URL or run in notification-only mode."
                isOptional
              />
            </Stack>

            <HStack gap={2} justify="end" className="endpoint-modal-actions">
              <Button variant="secondary" label="Cancel" onClick={() => onOpenChange(false)} />
              <Button
                type="submit"
                variant="primary"
                label="Create Endpoint"
                isLoading={createAccount.isPending}
              />
            </HStack>
          </div>
        </div>
      </form>
    </Dialog>
  );
}
