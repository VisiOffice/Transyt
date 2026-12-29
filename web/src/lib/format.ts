export function formatTimestamp(iso: string | null | undefined, timeZone?: string): string {
  if (!iso) return "—";
  try {
    return new Intl.DateTimeFormat(undefined, {
      timeZone: timeZone || undefined,
      year: "numeric",
      month: "short",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
    }).format(new Date(iso));
  } catch {
    return new Date(iso).toLocaleString();
  }
}

/** Masks a secret, keeping the last 4 characters of longer ones. Empty when none is saved. */
export function maskSecret(secret: string | null | undefined): string {
  if (!secret) return "";
  return "•".repeat(12) + (secret.length >= 16 ? secret.slice(-4) : "");
}

export function statusBadgeVariant(
  status: string
): "success" | "error" | "warning" | "info" | "neutral" {
  switch (status) {
    case "delivered":
      return "success";
    case "failed":
    case "dead":
      return "error";
    case "pending":
    case "rejected":
      return "warning";
    case "received":
    case "enqueued":
      return "info";
    default:
      return "neutral";
  }
}

export function statusDotVariant(
  status: string
): "success" | "error" | "warning" | "accent" | "neutral" {
  switch (status) {
    case "delivered":
      return "success";
    case "failed":
    case "dead":
      return "error";
    case "pending":
    case "rejected":
      return "warning";
    case "received":
    case "enqueued":
      return "accent";
    default:
      return "neutral";
  }
}

export interface ProviderHint {
  label: string;
  authMode: "hmac" | "url_key" | "certificate" | "skip";
  note?: string;
}

const PROVIDER_HINTS: Record<string, ProviderHint> = {
  stripe: {
    label: "Stripe",
    authMode: "hmac",
    note: "Use Snapshot payload style (not Thin). Copy the whsec_ signing secret from Stripe Developers → Webhooks.",
  },
  signalwire: {
    label: "SignalWire",
    authMode: "hmac",
    note: "Paste the Signing Key from SignalWire → API Credentials, not the API token. Ingest URLs ending in /sms or /voice also work.",
  },
  lob: { label: "Lob", authMode: "hmac" },
  ses: {
    label: "AWS SES",
    authMode: "certificate",
    note: "Verified automatically using AWS SNS X.509 certificates. SubscriptionConfirmation is handled automatically.",
  },
  sns: {
    label: "AWS SNS",
    authMode: "certificate",
    note: "Verified automatically using AWS SNS X.509 certificates.",
  },
  mailgun: { label: "Mailgun", authMode: "hmac" },
  resend: {
    label: "Resend",
    authMode: "hmac",
    note: "Verified using Standard Webhooks / Svix (whsec_...) signing secret.",
  },
  ramp: {
    label: "Ramp",
    authMode: "hmac",
    note: "Verification challenges are echoed automatically on registration.",
  },
  linear: { label: "Linear", authMode: "hmac" },
  github: {
    label: "GitHub",
    authMode: "hmac",
    note: "Set Content type to application/json and copy the Webhook secret. Verified via X-Hub-Signature-256.",
  },
  rustrak: {
    label: "Rustrak",
    authMode: "hmac",
    note: "Sentry-compatible error alerts. Supports Sentry-Hook-Signature, X-Rustrak-Signature, or X-Webhook-Secret / Bearer token.",
  },
  authorize_net: { label: "Authorize.net", authMode: "hmac" },
  teller: { label: "Teller", authMode: "hmac" },
  jobber: {
    label: "Jobber",
    authMode: "hmac",
    note: "Use your Jobber app's OAuth client secret as the signing secret.",
  },
  mercury: { label: "Mercury", authMode: "hmac" },
  beds24: {
    label: "Beds24",
    authMode: "url_key",
    note: "Supports V1 query params and V2 JSON. Pass optional token via X-Beds24-Token or ?token=.",
  },
  crisp: {
    label: "Crisp",
    authMode: "url_key",
    note: "Append ?key=YOUR_SECRET to the ingest URL in Crisp Website Hooks.",
  },
  whatconverts: {
    label: "WhatConverts",
    authMode: "url_key",
    note: "Append ?key=YOUR_SECRET to the ingest URL in WhatConverts.",
  },
  rentvine: {
    label: "Rentvine",
    authMode: "skip",
    note: "Enable 'Skip signature verification' until Rentvine's signature format is finalized.",
  },
  visisign: {
    label: "VisiSign",
    authMode: "hmac",
    note: "Verified using HMAC-SHA256 via the X-VisiSign-Signature header.",
  },
  visibooks: {
    label: "VisiBooks",
    authMode: "hmac",
    note: "Verified using HMAC-SHA256 (sha256=...) via the X-VisiHub-Signature header.",
  },
  generic: {
    label: "Generic",
    authMode: "hmac",
    note: "Authenticates via X-Webhook-Secret, X-Api-Key, Authorization: Bearer, or ?key=.",
  },
};

export function getProviderHint(name: string): ProviderHint {
  return (
    PROVIDER_HINTS[name] || {
      label: name.charAt(0).toUpperCase() + name.slice(1).replace(/_/g, " "),
      authMode: "hmac",
    }
  );
}

export function flattenObject(
  obj: unknown,
  prefix = ""
): Array<{ path: string; value: string }> {
  const out: Array<{ path: string; value: string }> = [];
  if (obj === null || obj === undefined) {
    out.push({ path: prefix || "(root)", value: String(obj) });
    return out;
  }
  if (typeof obj !== "object") {
    out.push({ path: prefix || "(root)", value: String(obj) });
    return out;
  }
  if (Array.isArray(obj)) {
    if (obj.length === 0) {
      out.push({ path: prefix || "(root)", value: "[]" });
    } else {
      obj.forEach((item, idx) => {
        out.push(...flattenObject(item, `${prefix}[${idx}]`));
      });
    }
    return out;
  }
  const entries = Object.entries(obj as Record<string, unknown>);
  if (entries.length === 0) {
    out.push({ path: prefix || "(root)", value: "{}" });
    return out;
  }
  for (const [k, v] of entries) {
    out.push(...flattenObject(v, prefix ? `${prefix}.${k}` : k));
  }
  return out;
}
