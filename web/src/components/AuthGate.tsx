import { useEffect, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Card } from "@astryxdesign/core/Card";
import { Button } from "@astryxdesign/core/Button";
import { Heading } from "@astryxdesign/core/Heading";
import { Text } from "@astryxdesign/core/Text";
import { TextInput } from "@astryxdesign/core/TextInput";
import { Stack } from "@astryxdesign/core/Stack";
import { Banner } from "@astryxdesign/core/Banner";
import { Spinner } from "@astryxdesign/core/Spinner";
import { useMe } from "../api/hooks";
import { APIError, fetchHealth, setStoredAdminToken } from "../api/client";

export function AuthGate({ children }: { children: ReactNode }) {
  const { data: me, isLoading, error } = useMe();
  const qc = useQueryClient();
  const [signinMode, setSigninMode] = useState<"oidc" | "token" | "none" | null>(null);
  const [tokenInput, setTokenInput] = useState("");
  const [tokenErr, setTokenErr] = useState("");

  useEffect(() => {
    if (error) {
      fetchHealth()
        .then((h) => setSigninMode(h.signin_mode || "oidc"))
        .catch(() => setSigninMode("oidc"));
    }
  }, [error]);

  if (isLoading) {
    return (
      <Stack align="center" justify="center" height="100vh" gap={3}>
        <Spinner />
        <Text color="secondary">Loading Transyt…</Text>
      </Stack>
    );
  }

  if (me) {
    return <>{children}</>;
  }

  const isForbidden = error instanceof APIError && error.status === 403;

  const submitToken = (e: React.FormEvent) => {
    e.preventDefault();
    if (!tokenInput.trim()) {
      setTokenErr("Enter your admin token or API key");
      return;
    }
    setTokenErr("");
    setStoredAdminToken(tokenInput.trim());
    qc.invalidateQueries({ queryKey: ["me"] });
  };

  return (
    <Stack align="center" justify="center" height="100vh" padding={4}>
      <Card maxWidth={440} width="100%" padding={6} elevation="low">
        <Stack gap={4}>
          <Stack gap={1}>
            <Heading level={2}>Transyt</Heading>
            <Text color="secondary">Durable webhook ingestion, routing, and replay.</Text>
          </Stack>

          {isForbidden && (
            <Banner
              status="warning"
              title="Transyt isn't switched on for your organisation"
              description={error.message}
            />
          )}

          {signinMode === "token" ? (
            <form onSubmit={submitToken}>
              <Stack gap={3}>
                <TextInput
                  label="Admin Token or API Key"
                  type="password"
                  value={tokenInput}
                  onChange={setTokenInput}
                  placeholder="Enter ADMIN_TOKEN or tr_... key"
                  status={tokenErr ? { type: "error", message: tokenErr } : undefined}
                />
                <Button type="submit" variant="primary" label="Continue" />
              </Stack>
            </form>
          ) : (
            <Stack gap={3}>
              <Button
                variant="primary"
                label="Sign in"
                onClick={() => {
                  window.location.href = `/auth/suite/login?return_to=${encodeURIComponent(
                    window.location.pathname + window.location.search
                  )}`;
                }}
              />
              {isForbidden && (
                <Button
                  variant="secondary"
                  label="Manage apps in Visi Accounts"
                  href="https://accounts.visioffice.app/admin/apps"
                />
              )}
            </Stack>
          )}
        </Stack>
      </Card>
    </Stack>
  );
}
