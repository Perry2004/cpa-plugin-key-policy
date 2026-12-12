import { act, useState } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";
import { modelKey, fetchScopePreview, formatCredentialLabel, formatProviderName } from "../api/models";
import { staticSelection } from "../api/keys";
import { selectedRules } from "./ModelPicker";
import type { KeyPublic, KeyScope } from "../types";
import ScopePicker from "./ScopePicker";

vi.mock("../api/models", async (original) => ({
  ...await original<typeof import("../api/models")>(),
  fetchScopePreview: vi.fn(),
}));

describe("dynamic scopes", () => {
  it("groups provider and account toggles without group level and flags missing pins", async () => {
    Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
    vi.mocked(fetchScopePreview).mockResolvedValue({
      credentials: [
        { id: "codex-f645bd38-user@example.com-pro.json", provider: "codex", model_count: 2, models: ["a", "b"] },
        { id: "codex-11223344-other@example.com-plus.json", provider: "codex", model_count: 1, models: ["b"] },
      ],
    });
    const el = document.createElement("div");
    const root = createRoot(el);
    const orphan = { provider: "codex", auth_id: "stale-account" };
    let current: KeyScope[] = [];
    function Form() {
      const [draft, setDraft] = useState<KeyScope[]>([orphan]);
      current = draft;
      return <ScopePicker scopes={draft} onChange={setDraft} />;
    }
    await act(async () => root.render(<Form />));

    // Orphan credential shows missing alert; provider card aggregates unique models (2)
    expect(el.querySelectorAll("[role=alert]")).toHaveLength(1);
    expect(el.querySelector(".scope-provider-name")?.textContent).toBe("Codex");
    expect(el.querySelector(".scope-provider-row .scope-meta-dot")?.textContent).toContain("2");
    expect(el.textContent).toContain("user@example.com (pro)");

    const click = (selector: string) => act(() => {
      el.querySelector<HTMLInputElement>(selector)!.click();
    });

    // Toggle provider on -> marks live accounts as included, keeps toggle independent
    click(".scope-provider-row input[role=switch]");
    expect(current).toEqual([orphan, { provider: "codex" }]);
    expect(el.querySelectorAll(".scope-pill-ok")).toHaveLength(2);

    // Toggle an individual account on independently
    click(".scope-account-row input[role=switch]");
    expect(current).toHaveLength(3);

    // Toggle provider back off -> leaves account pins untouched
    click(".scope-provider-row input[role=switch]");
    expect(current).toHaveLength(2);

    act(() => root.unmount());
  });

  it("formats provider and credential labels cleanly", () => {
    expect(formatProviderName("antigravity")).toBe("Antigravity");
    expect(formatProviderName("codex")).toBe("Codex");
    expect(formatProviderName("openai-compatible-openrouter")).toBe("OpenRouter");
    expect(formatProviderName("openai-compatible-opencode")).toBe("Opencode");

    expect(formatCredentialLabel("antigravity", "antigravity-perryzhu2004@gmail.com.json")).toBe("perryzhu2004@gmail.com");
    expect(formatCredentialLabel("codex", "codex-f645bd38-perryzhu2004@gmail.com-pro.json")).toBe("perryzhu2004@gmail.com (pro)");
    expect(formatCredentialLabel("openai-compatible-openrouter", "openai-compatibility:openrouter:232bfb69cafc")).toBe("232bfb69cafc");
  });

  it("leaves explicit mappings intact through a scope-only edit", () => {
    const models = [{ provider: "codex", alias: "fast", target_model: "Actual(high)" }];
    const next = selectedRules(models, [], new Set([modelKey("codex", "", "actual(high)")]));
    expect(next).toEqual(models);
    expect(staticSelection({ models } as KeyPublic, next)).toEqual({});
    expect(staticSelection({ models } as KeyPublic, [])).toEqual({ models: [], aliases: [] });
  });
});

it("keeps existing pins removable while unavailable and recovers on refresh", async () => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  const el = document.createElement("div");
  const root = createRoot(el);
  const change = vi.fn();
  vi.mocked(fetchScopePreview).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({
    credentials: ["11223344", "55667788"].map(hash => ({
      id: "codex-" + hash + "-user@example.test-pro.json", provider: "codex", model_count: 1, models: ["m"],
    })),
  });
  const pin = { provider: "absent", auth_id: "missing" };
  await act(async () => root.render(<ScopePicker scopes={[pin]} onChange={change} />));
  expect(el.querySelector("[role=status]")).toBeTruthy();
  expect(el.querySelector<HTMLInputElement>(".scope-provider-row input")!.disabled).toBe(true);
  expect(el.querySelector<HTMLInputElement>(".scope-account-row input")!.disabled).toBe(false);
  await act(async () => el.querySelector("button")!.click());
  const absent = el.querySelector(".scope-card.is-active")!;
  expect(absent.querySelector<HTMLInputElement>(".scope-provider-row input")!.disabled).toBe(true);
  act(() => absent.querySelector<HTMLInputElement>(".scope-account-row input")!.click());
  expect(change).toHaveBeenCalledWith([]);
  const names = Array.from(el.querySelectorAll(".scope-account-name")).map(x => x.textContent);
  expect(new Set(names).size).toBe(3);
  for (const input of el.querySelectorAll("input")) {
    expect(input.getAttribute("aria-label")).toBeTruthy();
    expect(el.querySelector('[id="' + input.getAttribute("aria-describedby") + '"]')).toBeTruthy();
  }
  act(() => root.unmount());
});
