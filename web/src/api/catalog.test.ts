import { describe, it, expect, vi } from "vitest";
import { fetchCatalog, modelKey, normalizeCatalog, providerLabel } from "./models";

const { get, post } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }));
vi.mock("./client", () => ({ apiClient: () => ({ get, post }), pluginPath: (p: string) => p }));

describe("catalog identity", () => {
  it("keeps tuple boundaries and provider identity", () => {
    expect(normalizeCatalog([{ provider: "ab", models: ["c"] }, { provider: "a", models: ["bc"] }])).toHaveLength(2);
    expect(modelKey("a", "b|c", "d")).not.toBe(modelKey("a|b", "c", "d"));
    for (const name of ["meta", "copilot", "devin", "google-ultra", "codex", "router"]) {
      const providers = [name, "openai-compatible-" + name];
      expect(providerLabel(providers[0], providers)).not.toBe(providerLabel(providers[1], providers));
    }
  });
  it("waits for slow files and keeps usable providers after partial failures", async () => {
    get.mockImplementation(async (path: string, opts?: { params: { name: string } }) => {
      if (path.endsWith("/openai-compatibility")) return { data: {
        "openai-compatibility": [{ name: "meta", models: ["test"] }],
      } };
      if (path.endsWith("/auth-files")) return { data: { files: [
        { name: "good", provider: "codex" }, { name: "bad", provider: "codex" },
      ] } };
      if (opts?.params.name === "good") {
        await new Promise(resolve => setTimeout(resolve, 10));
        return { data: { models: [{ id: "slow" }] } };
      }
      throw new Error("unavailable");
    });
    post.mockRejectedValue(new Error("classification unavailable"));
    const result = await fetchCatalog();
    expect(result).toContainEqual({ provider: "codex", group: "supported", model: "slow" });
    expect(result).toContainEqual({ provider: "openai-compatible-meta", model: "test" });
  });
});

