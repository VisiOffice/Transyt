export interface OrgMembership {
  id: string;
  name: string;
  slug: string;
  role: string;
  app_enabled: boolean;
}

export interface OrgMember {
  sub: string;
  name: string;
  email: string;
  role: string;
  joined_at?: string;
}

export interface MeResponse {
  sub: string;
  email: string;
  name: string;
  role: string;
  auth_method: "session" | "api_key" | "admin_token" | "none";
  signin_mode: "oidc" | "token" | "none";
  supports_invites: boolean;
  organization: {
    id: string;
    name: string;
    timezone: string;
  };
  organizations: OrgMembership[];
}

export interface DashboardStats {
  active_accounts: number;
  total_accounts: number;
  total_projects: number;
  events_24h: number;
  delivered_24h: number;
  failed_24h: number;
  pending_24h: number;
  rejected_24h: number;
}

export interface ProvidersCatalog {
  providers: string[];
  categories: Record<string, string>;
}

export type Project = {
  id: string;
  name: string;
  slug: string;
  description: string;
  delivery_url: string;
  delivery_secret?: string;
  provider_account_count?: number;
  created_at: string;
  updated_at: string;
};

export type ProviderAccount = {
  id: string;
  provider: string;
  account_slug: string;
  webhook_url: string;
  enabled: boolean;
  skip_signature_verification: boolean;
  project_id: string | null;
  project_name: string;
  project_slug: string;
  project_delivery_url: string;
  delivery_url: string;
  webhook_secret?: string;
  delivery_secret?: string;
  created_at: string;
};

export type DestinationType = "webhook" | "email" | "slack" | "discord" | "awen";
export type AlertMode = "immediate" | "threshold" | "digest";
export type SigningScheme = "transyt" | "standard_webhooks";

export type Destination = {
  id: string;
  provider_account_id: string;
  destination_type: DestinationType;
  name: string;
  enabled: boolean;
  config: Record<string, unknown>;
  condition: string;
  position: number;
  alert_mode: AlertMode;
  failure_threshold: number;
  time_threshold_minutes: number | null;
  payload_template?: string;
  signing_scheme?: SigningScheme;
  created_at: string;
  updated_at: string;
};

export type DestinationDelivery = {
  id: string;
  destination_id: string;
  destination_name: string;
  destination_type: DestinationType;
  status: "pending" | "delivered" | "failed";
  attempts: number;
  last_error: string;
  response_code?: number | null;
  response_body?: string;
  history?: DeliveryAttempt[];
  next_attempt_at?: string | null;
  delivered_at?: string | null;
  created_at: string;
};

export interface TestDeliveryResult {
  success: boolean;
  status_code?: number | null;
  message: string;
  delivery_url?: string;
  response_body?: string;
}

export interface DeliveryAttempt {
  attempt: number;
  timestamp: string;
  success: boolean;
  status_code?: number;
  response_body?: string;
  error?: string;
}

export type WebhookEvent = {
  id: string;
  direction?: "inbound" | "outbound";
  source?: string;
  external_id: string;
  provider: string;
  account_slug: string;
  event_type: string;
  event_type_raw: string;
  status: string;
  ingest_status?: string;
  delivery_status: string;
  delivery_attempts: number;
  last_error: string;
  received_at: string;
  delivered_at: string | null;
  next_delivery_at?: string | null;
  delivery_url?: string;
  delivery_response_code?: number | null;
  delivery_response_body?: string;
  delivery_history?: DeliveryAttempt[];
  destination_deliveries?: DestinationDelivery[];
  headers?: Record<string, unknown>;
  payload?: Record<string, unknown>;
};

export interface EventsResponse {
  events: WebhookEvent[];
  total: number;
  page: number;
  per_page: number;
}

export interface EventFiltersResponse {
  providers: string[];
  event_types: string[];
  account_slugs: Array<{ slug: string; provider: string }>;
  statuses: string[];
  delivery_statuses: string[];
}

export interface AlertSettings {
  alert_email_enabled: boolean;
  alert_email_addresses: string[];
  alert_slack_enabled: boolean;
  alert_slack_webhook_url: string;
  alert_after_attempts: number;
  alert_on_exhausted: boolean;
  daily_digest_enabled: boolean;
  daily_digest_hour: number;
}

export type OutboundSubscription = {
  id: string;
  destination_type: DestinationType;
  name: string;
  enabled: boolean;
  config: Record<string, unknown>;
  condition: string;
  position: number;
  payload_template?: string;
  signing_scheme?: SigningScheme;
  source_filter: string;
  event_types: string[];
  project_id: string | null;
  metadata?: Record<string, unknown>;
  has_secret?: boolean;
  signing_secret?: string;
  created_at: string;
  updated_at: string;
};

export interface PublishEventResult {
  status: string;
  duplicate: boolean;
  event_id: string;
  source: string;
  event_type: string;
  idempotency_key: string;
  matched_subscriptions: number;
}

export type APIKey = {
  id: string;
  name: string;
  key_prefix: string;
  key?: string;
  scopes: string;
  last_used_at: string | null;
  expires_at: string | null;
  created_at: string;
};
