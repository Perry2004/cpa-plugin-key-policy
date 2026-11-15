import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  obfuscateData,
  deobfuscateData,
  readPanelAuth,
  type PanelAuth,
} from "./panelAuth";

import { bootstrapFromPanel, clearSession, getSession } from "./session";

const STORAGE_KEY = "cli-proxy-auth";

// Fixed v2 dashboard storage fixture, independent of this reader.
const PANEL_FIXTURE = "enc::v2::GE4aWREGClpDVkMRGUQ1BBEQSwAYGxEXBQFfAlwEDhwEC0sZCAADFQBLSwwEHgROSQwZBB0VBAkESB4GJB0AD1tSD0QPERcHDBdRFhxBWVAXSB4RAhAEFTUdAxIZCh5KR0IVHwUJGAJWExYGEAUGQ1JIXwU=";

// Build a panel-style persisted auth blob: zustand persist envelope
// {state, version} serialized to JSON, then obfuscated with the shared algo.
function storePanelAuth(auth: PanelAuth): void {
  const envelope = JSON.stringify({
    state: {
      apiBase: auth.apiBase,
      managementKey: auth.managementKey,
      rememberPassword: true,
    },
    version: 0,
  });
  localStorage.setItem(STORAGE_KEY, obfuscateData(envelope));
}

describe("panelAuth obfuscation", () => {
  it("round-trips through obfuscate/deobfuscate", () => {
    const original = JSON.stringify({ state: { apiBase: "http://h:1", managementKey: "k" } });
    expect(deobfuscateData(obfuscateData(original))).toBe(original);
  });
});

describe("readPanelAuth", () => {
  const realSelf = window.self;
  const realTop = window.top;

  beforeEach(() => {
    localStorage.clear();
    vi.spyOn(window, "location", "get").mockReturnValue({ host: "panel.example.test" } as Location);
  });

  afterEach(() => {
    localStorage.clear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    clearSession();
    // Restore embedded state.
    Object.defineProperty(window, "self", { value: realSelf, configurable: true });
    Object.defineProperty(window, "top", { value: realTop, configurable: true });
  });

  function setEmbedded(embedded: boolean) {
    // window.self !== window.top → embedded
    Object.defineProperty(window, "self", { value: window, configurable: true });
    Object.defineProperty(window, "top", {
      value: embedded ? ({} as Window) : window,
      configurable: true,
    });
  }

  it("returns null when not embedded (direct page open)", () => {
    setEmbedded(false);
    storePanelAuth({ apiBase: "http://127.0.0.1:8317", managementKey: "secret-xyz" });
    expect(readPanelAuth()).toBeNull();
  });

  it("reads apiBase + managementKey when embedded and remember-password was set", () => {
    setEmbedded(true);
    storePanelAuth({ apiBase: "http://127.0.0.1:8317", managementKey: "secret-xyz" });
    expect(readPanelAuth()).toEqual({
      apiBase: "http://127.0.0.1:8317",
      managementKey: "secret-xyz",
    });
  });

  it("reads the saved dashboard v2 fixture without changing storage", () => {
    setEmbedded(true);
    localStorage.setItem(STORAGE_KEY, PANEL_FIXTURE);
    expect(readPanelAuth()).toEqual({
      apiBase: "https://panel.example.test",
      managementKey: "fixture-key",
    });
    expect(localStorage.getItem(STORAGE_KEY)).toBe(PANEL_FIXTURE);
  });

  it("reads v2 after a browser update changes the user agent", () => {
    setEmbedded(true);
    localStorage.setItem(STORAGE_KEY, PANEL_FIXTURE);
    vi.spyOn(navigator, "userAgent", "get").mockReturnValue("updated-browser");
    expect(readPanelAuth()?.managementKey).toBe("fixture-key");
  });

  it.each(["enc::v1::unsupported", "enc::v2::!invalid!", "enc::v3::unsupported"])(
    "falls back to login for an unreadable blob: %s",
    (blob) => {
      setEmbedded(true);
      localStorage.setItem(STORAGE_KEY, blob);
      expect(readPanelAuth()).toBeNull();
    },
  );

  it("bootstraps a verified session from the dashboard v2 fixture", async () => {
    setEmbedded(true);
    localStorage.setItem(STORAGE_KEY, PANEL_FIXTURE);
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({}) });
    vi.stubGlobal("fetch", fetchMock);

    expect(await bootstrapFromPanel()).toBe(true);
    expect(fetchMock).toHaveBeenCalledWith(
      "https://panel.example.test/v0/management/plugins/cpa-key-policy/status",
      { headers: { Authorization: "Bearer fixture-key" } },
    );
    expect(getSession()).toEqual({ baseUrl: "https://panel.example.test", secretKey: "fixture-key" });
    expect(localStorage.getItem(STORAGE_KEY)).toBe(PANEL_FIXTURE);
  });

  it("clears the session when the saved dashboard key is rejected", async () => {
    setEmbedded(true);
    localStorage.setItem(STORAGE_KEY, PANEL_FIXTURE);
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 401 }));
    expect(await bootstrapFromPanel()).toBe(false);
    expect(getSession()).toBeNull();
  });

  it("returns null when managementKey is empty (remember password unchecked)", () => {
    setEmbedded(true);
    const envelope = JSON.stringify({
      state: { apiBase: "http://h:1", managementKey: "", rememberPassword: false },
      version: 0,
    });
    localStorage.setItem(STORAGE_KEY, obfuscateData(envelope));
    expect(readPanelAuth()).toBeNull();
  });

  it("returns null when nothing is stored", () => {
    setEmbedded(true);
    expect(readPanelAuth()).toBeNull();
  });

  it("returns null when the stored value is garbage", () => {
    setEmbedded(true);
    localStorage.setItem(STORAGE_KEY, "not-valid-json-or-obfuscated");
    expect(readPanelAuth()).toBeNull();
  });
});
