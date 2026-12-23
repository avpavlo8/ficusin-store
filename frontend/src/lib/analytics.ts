export type CommerceEventName =
  | "review_open"
  | "review_submit"
  | "page_view"
  | "view_item_list"
  | "select_item"
  | "search"
  | "filter"
  | "view_item"
  | "add_to_cart"
  | "remove_from_cart"
  | "view_cart"
  | "begin_checkout"
  | "checkout_step"
  | "add_shipping_info"
  | "add_payment_info"
  | "checkout_error"
  | "payment_redirect";

type EventInput = {
  productCode?: string;
  sku?: string;
  value?: number;
  quantity?: number;
  properties?: Record<string, unknown>;
};

export type Attribution = {
  visitorId: string;
  sessionId: string;
  source: string;
  medium: string;
  campaign: string;
  content: string;
  term: string;
  referrer: string;
};

type QueuedEvent = EventInput &
  Attribution & {
    eventId: string;
    name: CommerceEventName;
    occurredAt: string;
    pagePath: string;
    pageTitle: string;
  };

const VISITOR_KEY = "ficusin-analytics-visitor";
const SESSION_KEY = "ficusin-analytics-session";
const FIRST_TOUCH_KEY = "ficusin-analytics-first-touch";
const LAST_TOUCH_KEY = "ficusin-analytics-last-touch";
const SESSION_STARTED_KEY = "ficusin-analytics-session-started";
const SESSION_TTL = 30 * 60 * 1000;
const queue: QueuedEvent[] = [];
let flushTimer = 0;
let yandexCounter = 0;
const pendingGoals: [CommerceEventName, EventInput][] = [];
let waitingForCounter = true;

type DataLayerWindow = Window & { dataLayer?: Array<Record<string, unknown>> };

function isInternalPath() {
  return location.pathname === "/admin" || location.pathname.startsWith("/admin/");
}

function id() {
  return crypto.randomUUID();
}

function storageJSON(key: string): Partial<Attribution> {
  try {
    return JSON.parse(localStorage.getItem(key) || "{}") as Partial<Attribution>;
  } catch {
    return {};
  }
}

function visitorID() {
  let value = localStorage.getItem(VISITOR_KEY) || "";
  if (!value) {
    value = id();
    localStorage.setItem(VISITOR_KEY, value);
  }
  return value;
}

function sessionID() {
  const now = Date.now();
  const started = Number(sessionStorage.getItem(SESSION_STARTED_KEY) || 0);
  let value = sessionStorage.getItem(SESSION_KEY) || "";
  if (!value || !started || now - started > SESSION_TTL) {
    value = id();
    sessionStorage.setItem(SESSION_KEY, value);
  }
  sessionStorage.setItem(SESSION_STARTED_KEY, String(now));
  return value;
}

function touchFromLocation(): Omit<Attribution, "visitorId" | "sessionId"> {
  const params = new URLSearchParams(location.search);
  let referrer = document.referrer || "";
  try {
    if (referrer && new URL(referrer).origin === location.origin) referrer = "";
  } catch {
    referrer = "";
  }
  let source = params.get("utm_source") || "";
  let medium = params.get("utm_medium") || "";
  if (!source && referrer) {
    try {
      source = new URL(referrer).hostname.replace(/^www\./, "");
      medium = "referral";
    } catch {
      /* malformed referrers stay empty */
    }
  }
  return {
    source,
    medium,
    campaign: params.get("utm_campaign") || "",
    content: params.get("utm_content") || "",
    term: params.get("utm_term") || "",
    referrer,
  };
}

function captureTouch() {
  const touch = touchFromLocation();
  const hasCampaign = Boolean(touch.source || touch.medium || touch.campaign || touch.referrer);
  if (!localStorage.getItem(FIRST_TOUCH_KEY))
    localStorage.setItem(FIRST_TOUCH_KEY, JSON.stringify(touch));
  if (hasCampaign) localStorage.setItem(LAST_TOUCH_KEY, JSON.stringify(touch));
}

export function getAttribution(): Attribution {
  if (!mayTrack())
    return {
      visitorId: "",
      sessionId: "",
      source: "",
      medium: "",
      campaign: "",
      content: "",
      term: "",
      referrer: "",
    };
  captureTouch();
  const first = storageJSON(FIRST_TOUCH_KEY);
  const last = storageJSON(LAST_TOUCH_KEY);
  const touch = Object.keys(last).length ? last : first;
  return {
    visitorId: visitorID(),
    sessionId: sessionID(),
    source: touch.source || "",
    medium: touch.medium || "",
    campaign: touch.campaign || "",
    content: touch.content || "",
    term: touch.term || "",
    referrer: touch.referrer || "",
  };
}

export function getOrderAttribution(): Attribution & {
  analyticsAllowed: boolean;
  metrikaClientId: string;
} {
  const analyticsAllowed = mayTrack();
  const metrikaClientId = analyticsAllowed
    ? document.cookie.match(/(?:^|;\s*)_ym_uid=(\d{1,20})(?:;|$)/)?.[1] || ""
    : "";
  return { ...getAttribution(), analyticsAllowed, metrikaClientId };
}

function sendPendingGoals() {
  const ym = (window as unknown as { ym?: (...args: unknown[]) => void }).ym;
  if (!mayTrack()) {
    pendingGoals.length = 0;
    return;
  }
  if (!yandexCounter || !ym) return;
  for (const [name, input] of pendingGoals.splice(0)) {
    try {
      ym(yandexCounter, "reachGoal", name, input);
    } catch {
      // A third-party counter must never interrupt checkout.
    }
  }
}

function yandexGoal(name: CommerceEventName, input: EventInput) {
  // Review interactions stay in the store's own event journal.
  if (name === "review_open" || name === "review_submit") return;
  if (!waitingForCounter && !yandexCounter) return;
  if (pendingGoals.length < 50) pendingGoals.push([name, input]);
  sendPendingGoals();
}

function yandexEcommerce(name: CommerceEventName, input: EventInput) {
  const action =
    name === "view_item"
      ? "detail"
      : name === "add_to_cart"
        ? "add"
        : name === "remove_from_cart"
          ? "remove"
          : name === "select_item"
            ? "click"
            : "";
  if (!action || (!input.productCode && !input.sku)) return;
  const properties = input.properties || {};
  const product: Record<string, unknown> = {
    id: input.sku || input.productCode,
    name: typeof properties.name === "string" ? properties.name : input.productCode || input.sku,
    quantity: input.quantity || 1,
  };
  if (typeof input.value === "number" && Number.isFinite(input.value)) product.price = input.value;
  if (typeof properties.category === "string") product.category = properties.category;
  if (typeof properties.list === "string") product.list = properties.list;
  const layerWindow = window as DataLayerWindow;
  layerWindow.dataLayer = layerWindow.dataLayer || [];
  layerWindow.dataLayer.push({
    ecommerce: { currencyCode: "RUB", [action]: { products: [product] } },
  });
}

function flush(useBeacon = false) {
  if (!mayTrack() || !queue.length) return;
  const events = queue.splice(0, 25);
  const body = JSON.stringify({ events });
  if (useBeacon && navigator.sendBeacon) {
    if (
      navigator.sendBeacon(
        "/api/v1/analytics/events",
        new Blob([body], { type: "application/json" }),
      )
    )
      return;
  }
  void fetch("/api/v1/analytics/events", {
    method: "POST",
    credentials: "same-origin",
    keepalive: true,
    headers: { "Content-Type": "application/json" },
    body,
  }).catch(() => undefined);
}

export function track(name: CommerceEventName, input: EventInput = {}) {
  if (isInternalPath()) return;
  if (!mayTrack()) return;
  const attribution = getAttribution();
  queue.push({
    eventId: id(),
    name,
    occurredAt: new Date().toISOString(),
    pagePath: location.pathname.replace(/^\/account\/orders\/[^/]+/, "/account/orders"),
    pageTitle: document.title,
    ...attribution,
    ...input,
  });
  yandexGoal(name, input);
  yandexEcommerce(name, input);
  if (queue.length >= 10) flush();
  else {
    window.clearTimeout(flushTimer);
    flushTimer = window.setTimeout(() => flush(), 900);
  }
}

export const choiceKey = "ficusin-analytics-choice-v1";
export function choice() {
  try {
    const value = localStorage.getItem(choiceKey);
    return value === "yes" || value === "no" ? value : null;
  } catch {
    return null;
  }
}
export function mayTrack() {
  return (
    choice() === "yes" &&
    !(navigator as Navigator & { globalPrivacyControl?: boolean }).globalPrivacyControl &&
    navigator.doNotTrack !== "1"
  );
}

let active = false;
export function syncAnalytics() {
  if (isInternalPath()) return;
  if (!mayTrack()) {
    queue.length = 0;
    pendingGoals.length = 0;
    try {
      for (const storage of [localStorage, sessionStorage]) {
        for (const key of Object.keys(storage)) {
          if (
            [
              VISITOR_KEY,
              SESSION_KEY,
              SESSION_STARTED_KEY,
              FIRST_TOUCH_KEY,
              LAST_TOUCH_KEY,
            ].includes(key) ||
            key.startsWith("_ym") ||
            key.startsWith("ficusin-metrika-paid:")
          )
            storage.removeItem(key);
        }
      }
      for (const token of document.cookie.split(";")) {
        const name = token.trim().split("=")[0];
        // Metrika also sets a one-day domain cookie outside its usual prefix.
        if (name.startsWith("_ym") || name === "mdd") {
          for (const suffix of ["", "; Domain=" + location.hostname])
            document.cookie = name + "=; Max-Age=0; Path=/" + suffix;
        }
      }
    } catch {
      /* Storage may be disabled. */
    }
    if (active) location.reload();
    return;
  }
  if (active) return;
  active = true;
  if (document.querySelector('meta[name="ficusin-analytics"]')) {
    const script = document.createElement("script");
    script.src = "/analytics.js";
    // The async loader and the config request can finish in either order.
    script.addEventListener("load", sendPendingGoals, { once: true });
    document.head.appendChild(script);
  }
  captureTouch();
  void fetch("/api/v1/analytics/config", { cache: "no-store" })
    .then((response) => response.json())
    .then((config: { yandexMetrikaId?: number }) => {
      yandexCounter = Number(config.yandexMetrikaId) || 0;
    })
    .catch(() => undefined)
    .finally(() => {
      waitingForCounter = false;
      if (yandexCounter) sendPendingGoals();
      else pendingGoals.length = 0;
    });
  track("page_view");
  addEventListener("pagehide", () => flush(true));
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden") flush(true);
  });
}
