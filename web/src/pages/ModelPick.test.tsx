import { act } from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { expect, it, vi } from "vitest";
import ModelPick from "./ModelPick";
import KeyEdit from "./KeyEdit";
import { fetchCatalog, fetchScopePreview } from "../api/models";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const { get, patch } = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn() }));
vi.mock("../api/client", () => ({ apiClient: () => ({ get, patch }), pluginPath: (p: string) => p }));
vi.mock("../api/models", async original => ({
  ...await original<typeof import("../api/models")>(),
  fetchCatalog: vi.fn(), fetchScopePreview: vi.fn(),
}));

function Result() {
  return <output>{JSON.stringify(useLocation().state)}</output>;
}
const future = { v7_startTransition: true, v7_relativeSplatPath: true };
it.each(["partial", "offline"])("preserves ordered alias targets on %s picker return", async mode => {
  const el = document.createElement("div");
  const root = createRoot(el);
  const currentTargets = [
    { provider: "codex", target_model: "Stale(high)", group: "Pro" },
    { provider: "codex", target_model: "Live" },
  ];
  if (mode === "partial") vi.mocked(fetchCatalog).mockResolvedValue([{ provider: "codex", model: "live" }]);
  else vi.mocked(fetchCatalog).mockRejectedValue(new Error("offline"));
  const state = { currentTargets, returnTo: "/alias", draftAlias: { dispatch: "priority" } };
  await act(async () => root.render(
    <MemoryRouter future={future} initialEntries={[{ pathname: "/pick", state }]}>
      <Routes>
        <Route path="/pick" element={<ModelPick />} />
        <Route path="/alias" element={<Result />} />
      </Routes>
    </MemoryRouter>
  ));
  await act(async () => el.querySelector<HTMLButtonElement>(".mp-head .primary")!.click());
  expect(JSON.parse(el.querySelector("output")!.textContent!)).toEqual({
    pickedTargets: currentTargets, draftAlias: state.draftAlias,
  });
  act(() => root.unmount());
});

it("submits a scope-only edit with the original revision after a picker round trip", async () => {
  const el = document.createElement("div");
  const root = createRoot(el);
  let revision = "2026-01-01T01:02:03.123456789Z";
  const original = revision;
  const models = ["A", "B"].map(target_model => ({ alias: "fast", group: "supported", provider: "codex", target_model }));
  get.mockImplementation(async (path: string) => ({ data: path === "/keys" ? {
    keys: [{ id: "k", revision, enabled: true, models, scopes: [] }],
  } : { aliases: [], models: {} } }));
  vi.mocked(fetchCatalog).mockResolvedValue([]);
  vi.mocked(fetchScopePreview).mockResolvedValue({ credentials: [
    { provider: "codex", id: "one", models: ["test"], model_count: 1 },
  ] });
  patch.mockResolvedValue({ data: { key: {} } });
  await act(async () => root.render(
    <MemoryRouter future={future} initialEntries={["/keys/k/edit"]}>
      <Routes>
        <Route path="/keys/:id/edit" element={<KeyEdit />} />
        <Route path="/keys/:id/edit/models" element={<ModelPick />} />
        <Route path="/keys" element={<Result />} />
      </Routes>
    </MemoryRouter>
  ));
  expect(el.querySelectorAll(".model-chips-box")[0].querySelectorAll(".mc-chip")).toHaveLength(1);
  expect(el.querySelector(".mc-chip")?.textContent).not.toContain("supported");
  await act(async () => el.querySelector<HTMLButtonElement>(".mc-add")!.click());
  revision = "2026-01-01T01:02:03.123456790Z";
  await act(async () => el.querySelector<HTMLInputElement>(".scope-provider-row input")!.click());
  await act(async () => el.querySelector<HTMLButtonElement>(".mp-head .primary")!.click());
  await act(async () => { el.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })); });
  expect(patch).toHaveBeenCalledTimes(1);
  const body = JSON.parse(JSON.stringify(patch.mock.calls[0][1]));
  expect(body).toMatchObject({ id: "k", expected_revision: original, scopes: [{ provider: "codex" }] });
  expect(body).not.toHaveProperty("models");
  expect(body).not.toHaveProperty("aliases");
  act(() => root.unmount());
});

