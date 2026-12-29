import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiRequest } from "./client";
import type {
  APIKey,
  AlertSettings,
  DashboardStats,
  Destination,
  EventFiltersResponse,
  EventsResponse,
  MeResponse,
  OrgMember,
  OutboundSubscription,
  Project,
  ProviderAccount,
  ProvidersCatalog,
  PublishEventResult,
  TestDeliveryResult,
  WebhookEvent,
} from "./types";

export function useMe() {
  return useQuery({
    queryKey: ["me"],
    queryFn: () => apiRequest<MeResponse>("/me"),
    retry: false,
    staleTime: 30_000,
    refetchOnWindowFocus: true,
  });
}

export function useSwitchOrg() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (orgId: string) =>
      apiRequest("/me/active_organization", {
        method: "POST",
        body: JSON.stringify({ organisation_id: orgId }),
      }),
    onSuccess: () => {
      qc.invalidateQueries();
    },
  });
}

export function useStats() {
  return useQuery({
    queryKey: ["stats"],
    queryFn: () => apiRequest<DashboardStats>("/stats"),
    refetchInterval: 30_000,
  });
}

export function useProvidersCatalog() {
  return useQuery({
    queryKey: ["providers-catalog"],
    queryFn: () => apiRequest<ProvidersCatalog>("/providers"),
    staleTime: 60 * 60_000,
  });
}

export function useProjects() {
  return useQuery({
    queryKey: ["projects"],
    queryFn: () => apiRequest<Project[]>("/projects"),
  });
}

export function useProject(id: string) {
  return useQuery({
    queryKey: ["projects", id],
    queryFn: () => apiRequest<Project>(`/projects/${id}`),
    enabled: Boolean(id),
  });
}

export function useCreateProject() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { name: string; slug?: string; description?: string; delivery_url?: string }) =>
      apiRequest<Project>("/projects", { method: "POST", body: JSON.stringify(body) }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["projects"] });
      qc.invalidateQueries({ queryKey: ["stats"] });
    },
  });
}

export function useUpdateProject(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { name?: string; description?: string; delivery_url?: string }) =>
      apiRequest<Project>(`/projects/${id}`, { method: "PATCH", body: JSON.stringify(body) }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["projects"] });
      qc.invalidateQueries({ queryKey: ["projects", id] });
    },
  });
}

export function useDeleteProject() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => apiRequest<void>(`/projects/${id}`, { method: "DELETE" }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["projects"] });
      qc.invalidateQueries({ queryKey: ["stats"] });
    },
  });
}

export function useRotateProjectSecret(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiRequest<Project>(`/projects/${id}/rotate_delivery_secret`, { method: "POST" }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["projects", id] });
    },
  });
}

export function useProviderAccounts() {
  return useQuery({
    queryKey: ["provider-accounts"],
    queryFn: () => apiRequest<ProviderAccount[]>("/provider_accounts"),
  });
}

export function useProviderAccount(id: string) {
  return useQuery({
    queryKey: ["provider-accounts", id],
    queryFn: () => apiRequest<ProviderAccount>(`/provider_accounts/${id}`),
    enabled: Boolean(id),
  });
}

export function useCreateProviderAccount() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      provider: string;
      account_slug: string;
      project_id?: string | null;
      delivery_url?: string;
      signing_secret_current?: string;
      skip_signature_verification?: boolean;
    }) =>
      apiRequest<ProviderAccount>("/provider_accounts", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["provider-accounts"] });
      qc.invalidateQueries({ queryKey: ["projects"] });
      qc.invalidateQueries({ queryKey: ["stats"] });
    },
  });
}

export function useUpdateProviderAccount(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      enabled?: boolean;
      delivery_url?: string;
      signing_secret_current?: string;
      skip_signature_verification?: boolean;
    }) =>
      apiRequest<ProviderAccount>(`/provider_accounts/${id}`, {
        method: "PATCH",
        body: JSON.stringify(body),
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["provider-accounts"] });
      qc.invalidateQueries({ queryKey: ["provider-accounts", id] });
      qc.invalidateQueries({ queryKey: ["stats"] });
    },
  });
}

export function useDeleteProviderAccount() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiRequest<void>(`/provider_accounts/${id}`, { method: "DELETE" }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["provider-accounts"] });
      qc.invalidateQueries({ queryKey: ["stats"] });
    },
  });
}

export function useRotateAccountSecret(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiRequest<ProviderAccount>(`/provider_accounts/${id}/rotate_secret`, { method: "POST" }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["provider-accounts", id] }),
  });
}

export function useRotateAccountDeliverySecret(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiRequest<ProviderAccount>(`/provider_accounts/${id}/rotate_delivery_secret`, {
        method: "POST",
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["provider-accounts", id] }),
  });
}

export function useTestDelivery(id: string) {
  return useMutation({
    mutationFn: () =>
      apiRequest<TestDeliveryResult>(`/provider_accounts/${id}/test_delivery`, {
        method: "POST",
      }),
  });
}

export function useDestinations(accountId: string) {
  return useQuery({
    queryKey: ["destinations", accountId],
    queryFn: () => apiRequest<Destination[]>(`/provider_accounts/${accountId}/destinations`),
    enabled: Boolean(accountId),
  });
}

export function useCreateDestination(accountId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      destination_type: string;
      name: string;
      enabled?: boolean;
      config: Record<string, unknown>;
      condition?: string;
      alert_mode?: string;
      failure_threshold?: number;
      time_threshold_minutes?: number | null;
      payload_template?: string;
      signing_scheme?: string;
    }) =>
      apiRequest<Destination>(`/provider_accounts/${accountId}/destinations`, {
        method: "POST",
        body: JSON.stringify(body),
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["destinations", accountId] }),
  });
}

export function useUpdateDestination(accountId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      destId,
      ...body
    }: {
      destId: string;
      name?: string;
      enabled?: boolean;
      config?: Record<string, unknown>;
      condition?: string;
      alert_mode?: string;
      failure_threshold?: number;
      time_threshold_minutes?: number | null;
      payload_template?: string;
      signing_scheme?: string;
    }) =>
      apiRequest<Destination>(`/provider_accounts/${accountId}/destinations/${destId}`, {
        method: "PATCH",
        body: JSON.stringify(body),
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["destinations", accountId] }),
  });
}

export function useDeleteDestination(accountId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (destId: string) =>
      apiRequest<void>(`/provider_accounts/${accountId}/destinations/${destId}`, {
        method: "DELETE",
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["destinations", accountId] }),
  });
}

export function useTestDestination(accountId: string) {
  return useMutation({
    mutationFn: (destId: string) =>
      apiRequest<TestDeliveryResult>(
        `/provider_accounts/${accountId}/destinations/${destId}/test`,
        { method: "POST" }
      ),
  });
}

export interface EventQueryParams {
  provider?: string;
  direction?: string;
  delivery_status?: string;
  status?: string;
  account_slug?: string;
  event_type?: string;
  external_id?: string;
  page?: number;
  per_page?: number;
}

export function useEvents(params: EventQueryParams = {}) {
  const sp = new URLSearchParams();
  Object.entries(params).forEach(([k, v]) => {
    if (v !== undefined && v !== null && v !== "") {
      sp.set(k, String(v));
    }
  });
  const qs = sp.toString();
  return useQuery({
    queryKey: ["events", params],
    queryFn: () => apiRequest<EventsResponse>(`/events${qs ? `?${qs}` : ""}`),
    refetchInterval: 20_000,
  });
}

export function useEventFilters(provider?: string) {
  const qs = provider ? `?provider=${encodeURIComponent(provider)}` : "";
  return useQuery({
    queryKey: ["event-filters", provider || ""],
    queryFn: () => apiRequest<EventFiltersResponse>(`/events/filters${qs}`),
    staleTime: 60_000,
  });
}

export function useEvent(id: string) {
  return useQuery({
    queryKey: ["events", id],
    queryFn: () => apiRequest<WebhookEvent>(`/events/${id}`),
    enabled: Boolean(id),
  });
}

export function useReplayEvent() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiRequest<{ status: string }>(`/events/${id}/replay`, { method: "POST" }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["events"] });
      qc.invalidateQueries({ queryKey: ["stats"] });
    },
  });
}

export function useReplayDestinationDelivery(eventId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (deliveryId: string) =>
      apiRequest<{ status: string }>(`/events/${eventId}/deliveries/${deliveryId}/replay`, {
        method: "POST",
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["events", eventId] });
    },
  });
}

export function usePublishEvent() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      source: string;
      event_type: string;
      payload: Record<string, unknown>;
      idempotency_key?: string;
      project_id?: string | null;
    }) =>
      apiRequest<PublishEventResult>("/events", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["events"] });
      qc.invalidateQueries({ queryKey: ["stats"] });
    },
  });
}

export function useSubscriptions() {
  return useQuery({
    queryKey: ["subscriptions"],
    queryFn: () => apiRequest<OutboundSubscription[]>("/subscriptions"),
  });
}

export function useCreateSubscription() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      destination_type: string;
      name: string;
      enabled?: boolean;
      config: Record<string, unknown>;
      source_filter?: string;
      event_types?: string[];
      condition?: string;
      payload_template?: string;
      signing_scheme?: string;
      project_id?: string | null;
    }) =>
      apiRequest<OutboundSubscription>("/subscriptions", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["subscriptions"] }),
  });
}

export function useUpdateSubscription() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      id,
      ...body
    }: {
      id: string;
      name?: string;
      enabled?: boolean;
      config?: Record<string, unknown>;
      source_filter?: string;
      event_types?: string[];
      condition?: string;
      payload_template?: string;
      signing_scheme?: string;
    }) =>
      apiRequest<OutboundSubscription>(`/subscriptions/${id}`, {
        method: "PATCH",
        body: JSON.stringify(body),
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["subscriptions"] }),
  });
}

export function useDeleteSubscription() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiRequest<void>(`/subscriptions/${id}`, { method: "DELETE" }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["subscriptions"] }),
  });
}

export function useRotateSubscriptionSecret() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiRequest<OutboundSubscription>(`/subscriptions/${id}/rotate_secret`, {
        method: "POST",
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["subscriptions"] }),
  });
}

export function useTestSubscription() {
  return useMutation({
    mutationFn: (id: string) =>
      apiRequest<TestDeliveryResult>(`/subscriptions/${id}/test`, {
        method: "POST",
      }),
  });
}

export function useReplayFailed() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (provider?: string) =>
      apiRequest<{ replayed: number }>("/events/replay_failed", {
        method: "POST",
        body: JSON.stringify(provider ? { provider } : {}),
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["events"] });
      qc.invalidateQueries({ queryKey: ["stats"] });
    },
  });
}

export function useAlertSettings() {
  return useQuery({
    queryKey: ["alert-settings"],
    queryFn: () => apiRequest<AlertSettings>("/alert_settings"),
  });
}

export function useUpdateAlertSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: Partial<AlertSettings>) =>
      apiRequest<AlertSettings>("/alert_settings", {
        method: "PATCH",
        body: JSON.stringify(body),
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["alert-settings"] }),
  });
}

export function useTestSlack() {
  return useMutation({
    mutationFn: () =>
      apiRequest<{ success: boolean; message?: string; error?: string }>(
        "/alert_settings/test_slack",
        { method: "POST" }
      ),
  });
}

export function useAPIKeys() {
  return useQuery({
    queryKey: ["api-keys"],
    queryFn: () => apiRequest<APIKey[]>("/api_keys"),
  });
}

export function useCreateAPIKey() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { name: string; scopes: string }) =>
      apiRequest<APIKey>("/api_keys", { method: "POST", body: JSON.stringify(body) }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["api-keys"] }),
  });
}

export function useDeleteAPIKey() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => apiRequest<void>(`/api_keys/${id}`, { method: "DELETE" }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["api-keys"] }),
  });
}

export function useUpdateOrganization() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { name?: string; timezone?: string }) =>
      apiRequest("/organization", { method: "PATCH", body: JSON.stringify(body) }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["me"] }),
  });
}

export function useOrgMembers(enabled = true) {
  return useQuery({
    queryKey: ["org-members"],
    queryFn: async () => {
      const res = await apiRequest<{ members: OrgMember[] }>("/organization/members");
      return res.members || [];
    },
    enabled,
    staleTime: 60_000,
  });
}

export function useInviteMember() {
  return useMutation({
    mutationFn: (sub: string) =>
      apiRequest<{ status: string; sub: string; name: string; email: string }>("/invitations", {
        method: "POST",
        body: JSON.stringify({ sub }),
      }),
  });
}
