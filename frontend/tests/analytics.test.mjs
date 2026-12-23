import assert from "node:assert/strict";
import test from "node:test";

for (const mode of ["config first", "script first", "withdraw"]) {
  test("analytics queue: " + mode, async () => {
    const analytics = await import("../src/lib/analytics.ts?" + encodeURIComponent(mode));
    const saved = new Map([[analytics.choiceKey, "yes"]]);
    const calls = [],
      batches = [];
    let loaded, hide;
    const config = Promise.withResolvers();
    const storage = { getItem: (k) => saved.get(k), setItem: (k, v) => saved.set(k, v) };
    Object.assign(globalThis, {
      localStorage: storage,
      sessionStorage: storage,
      window: { clearTimeout() {}, setTimeout() {} },
      location: { pathname: "/product/5", search: "?foo=private", reload() {} },
      document: {
        title: "Plant",
        cookie: "",
        querySelector: () => true,
        createElement: () => ({ addEventListener: (_, fn) => (loaded = fn) }),
        head: { appendChild() {} },
        addEventListener() {},
      },
      addEventListener: (name, fn) => {
        if (name === "pagehide") hide = fn;
      },
      fetch: async (url, options) => {
        if (url.endsWith("/config")) return config.promise;
        batches.push(JSON.parse(options.body).events);
      },
    });
    Object.defineProperty(globalThis, "navigator", {
      configurable: true,
      value: { sendBeacon: () => false },
    });
    analytics.syncAnalytics();
    analytics.track("view_item", { productCode: "5" });
    analytics.track("review_open", { productCode: "5" });
    analytics.track("review_submit", { productCode: "5" });
    const load = () => {
      window.ym = (...args) => calls.push(args[2]);
      loaded();
    };
    const resolve = async () => {
      config.resolve({ json: () => ({ yandexMetrikaId: 123 }) });
      await new Promise((r) => setImmediate(r));
    };
    if (mode === "config first") await resolve();
    else load();
    assert.deepEqual(calls, []);
    if (mode === "withdraw") {
      saved.set(analytics.choiceKey, "no");
      analytics.syncAnalytics();
    }
    if (mode === "config first") load();
    else await resolve();
    hide();
    if (mode === "withdraw") {
      assert.deepEqual(calls, []);
      assert.deepEqual(batches, []);
      return;
    }
    assert.deepEqual(calls, ["page_view", "view_item"]);
    assert.deepEqual(
      batches.flat().map((e) => e.name),
      ["page_view", "view_item", "review_open", "review_submit"],
    );
    assert.ok(batches.flat().every((e) => e.pagePath === "/product/5"));
  });
}
