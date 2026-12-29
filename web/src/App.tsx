import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Theme } from "@astryxdesign/core/theme";
import { LayerProvider } from "@astryxdesign/core/Layer";
import { neutralTheme } from "@astryxdesign/theme-neutral";
import { AuthGate } from "./components/AuthGate";
import { AppLayout } from "./components/AppLayout";
import { setUnauthorizedHandler } from "./api/client";
import DashboardPage from "./pages/DashboardPage";
import EndpointsPage from "./pages/EndpointsPage";
import EndpointDetailPage from "./pages/EndpointDetailPage";
import OutboundPage from "./pages/OutboundPage";
import ProjectDetailPage from "./pages/ProjectDetailPage";
import EventsPage from "./pages/EventsPage";
import EventDetailPage from "./pages/EventDetailPage";
import AlertsPage from "./pages/AlertsPage";
import APIKeysPage from "./pages/APIKeysPage";
import SettingsPage from "./pages/SettingsPage";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      refetchOnWindowFocus: false,
      retry: (failureCount, error) => {
        if (error && typeof error === "object" && "status" in error) {
          const status = (error as { status?: number }).status;
          if (status === 401 || status === 403 || status === 404) return false;
        }
        return failureCount < 1;
      },
    },
  },
});

setUnauthorizedHandler(() => {
  queryClient.invalidateQueries({ queryKey: ["me"] });
  queryClient.removeQueries({
    predicate: (q) => q.queryKey[0] !== "me" && q.queryKey[0] !== "health",
  });
});

export default function App() {
  return (
    <Theme theme={neutralTheme} mode="system">
      <LayerProvider>
        <QueryClientProvider client={queryClient}>
          <BrowserRouter>
            <AuthGate>
              <Routes>
                <Route element={<AppLayout />}>
                  <Route index element={<DashboardPage />} />
                  <Route path="/endpoints" element={<EndpointsPage />} />
                  <Route path="/endpoints/:id" element={<EndpointDetailPage />} />
                  <Route path="/outbound" element={<OutboundPage />} />
                  <Route path="/projects/:id" element={<ProjectDetailPage />} />
                  <Route path="/events" element={<EventsPage />} />
                  <Route path="/events/:id" element={<EventDetailPage />} />
                  <Route path="/alerts" element={<AlertsPage />} />
                  <Route path="/api-keys" element={<APIKeysPage />} />
                  <Route path="/settings" element={<SettingsPage />} />
                </Route>
                <Route path="*" element={<Navigate to="/" replace />} />
              </Routes>
            </AuthGate>
          </BrowserRouter>
        </QueryClientProvider>
      </LayerProvider>
    </Theme>
  );
}
