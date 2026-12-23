import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { CookieChoice } from "./CookieChoice";
import Root from "./Root";
import { PullToRefresh } from "./PullToRefresh";
import { initializeStoreInstall, registerServiceWorker } from "./lib/pwa";
import { syncAnalytics } from "./lib/analytics";
import { initializeAdminApp } from "./lib/adminApp";
import "./styles.css";
import "./styles/account-mobile-fix.css";

const root = document.getElementById("root");
initializeAdminApp();
initializeStoreInstall();
if (!root) {
  throw new Error("Root element is missing");
}

createRoot(root).render(
  <StrictMode>
    <Root />
    {!/^\/admin(?:\/|$)/.test(location.pathname) && <CookieChoice />}
    <PullToRefresh />
  </StrictMode>,
);

registerServiceWorker();
syncAnalytics();
