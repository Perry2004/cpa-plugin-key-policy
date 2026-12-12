import { useEffect, useMemo, useState } from "react";
import { modelKey, fetchCatalog, formatTierLabel, groupByCatalog } from "../api/models";
import type { CatalogGroup } from "../api/models";
import type { ModelRule } from "../types";
import { useT } from "../i18n";

// Keep original aliases, casing, prices and stale entries when returning
// from either picker. Generate identity aliases only for new checkboxes.
export function selectedRules(initial: ModelRule[], groups: CatalogGroup[], selected: Set<string>): ModelRule[] {
  const added = new Set<string>();
  const rules = initial.filter(r => {
    const k = modelKey(r.provider, r.group, r.target_model);
    added.add(k);
    return selected.has(k);
  });
  for (const g of groups) {
    for (const model of g.models) {
      const k = modelKey(g.provider, g.group, model);
      if (selected.has(k) && !added.has(k)) {
        rules.push({ alias: model, provider: g.provider, target_model: model, ...(g.group && { group: g.group }) });
        added.add(k);
      }
    }
  }
  return rules;
}

interface Props {
  // currently bound rules (for edit mode preselection)
  initial?: ModelRule[];
  // called whenever the selection changes
  onChange: (rules: ModelRule[]) => void;
}

// Multi-select picker over CPA's available models, grouped by provider and —
// for providers whose auth files carry a tier/plan identity (codex, antigravity)
// or a custom classify group — further split into subgroups (codex · free /
// 自定义 · vip …). Selecting a model under a group pins that group into the
// ModelRule, which the plugin Scheduler honors at runtime.

export default function ModelPicker({ initial, onChange }: Props) {
  const t = useT();
  const [groups, setGroups] = useState<CatalogGroup[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string>("");
  const [query, setQuery] = useState("");

  // Each lowercased provider, group and model tuple is a distinct selection.
  // group is "" for non-tiered providers. A model selected under two tiers is
  // two independent keys — authorizing it under "team" does not also authorize
  // it under "free".
  const [selected, setSelected] = useState<Set<string>>(() => {
    const s = new Set<string>();
    for (const r of initial ?? []) {
      const g = (r.group ?? "").toLowerCase();
      s.add(modelKey(r.provider, g, r.target_model));
    }
    return s;
  });

  useEffect(() => {
    let alive = true;
    (async () => {
      setLoading(true);
      setError("");
      try {
        // Pass the providers already bound to this key (edit-mode prefill) so
        // fetchCatalog keeps those channels visible even when their credential
        // has since been removed — the user can still see and uncheck their
        // rows. New-key mode has no initial rules, so only configured channels
        // appear.
        const selectedProviders = new Set(
          (initial ?? []).map((r) => r.provider.toLowerCase()),
        );
        const cat = await fetchCatalog(selectedProviders);
        if (!alive) return;
        setGroups(groupByCatalog(cat));
      } catch (e) {
        if (!alive) return;
        setError((e as Error).message || t("picker.loadFailed"));
      } finally {
        if (alive) setLoading(false);
      }
    })();
    return () => {
      alive = false;
    };
  }, []);

  // emit ModelRule[] whenever selection (or available groups) change.
  // Guard: do NOT emit before the catalog has loaded (groups is empty). On
  // mount, groups=[] would otherwise emit rules=[] and wipe any pre-filled
  // state the parent derived from `initial` (e.g. per-alias pricing on the
  // edit page). Selection can only map to real rules once groups exist, and
  // the user can't toggle anything before the catalog renders, so skipping
  // the empty-groups emit is safe and preserves edit-mode prefill.
  useEffect(() => {
    if (groups.length === 0) return;
    onChange(selectedRules(initial ?? [], groups, selected));
  }, [selected, groups, onChange]);

  const filtered = useMemo(() => {
    if (!query.trim()) return groups;
    const q = query.trim().toLowerCase();
    return groups
      .map((g) => ({
        provider: g.provider,
        group: g.group,
        models: g.models.filter(
          (m) => m.toLowerCase().includes(q) || g.provider.includes(q) || (g.group ?? "").includes(q),
        ),
      }))
      .filter((g) => g.models.length > 0);
  }, [groups, query]);

  const keyOf = (g: CatalogGroup, model: string) =>
    modelKey(g.provider, g.group, model);

  const toggle = (g: CatalogGroup, model: string) => {
    const key = keyOf(g, model);
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const selectAll = (g: CatalogGroup) => {
    setSelected((prev) => {
      const next = new Set(prev);
      for (const m of g.models) next.add(keyOf(g, m));
      return next;
    });
  };

  const clearAll = (g: CatalogGroup) => {
    setSelected((prev) => {
      const next = new Set(prev);
      for (const m of g.models) next.delete(keyOf(g, m));
      return next;
    });
  };

  if (loading) return <div className="muted">{t("picker.loading")}</div>;
  if (error) return <div className="error">{error}</div>;
  if (groups.length === 0)
    return <div className="muted">{t("picker.empty")}</div>;

  return (
    <div>
      <input
        className="input"
        placeholder={t("picker.searchPlaceholder")}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        style={{ marginBottom: 12 }}
      />
      <div className="muted" style={{ marginBottom: 8 }}>
        {t("picker.selected", { count: selected.size })}
      </div>
      {filtered.map((g) => {
        const groupLabel = g.group ? formatTierLabel(t, g.group) : "";
        const head = g.provider + (groupLabel ? " · " + groupLabel : "");
        const allSelected = g.models.every((m) => selected.has(keyOf(g, m)));
        return (
          <div className="picker-group" key={JSON.stringify([g.provider, g.group])}>
            <div className="pg-head">
              <span>{head}</span>
              <span className="pg-actions">
                <button type="button" className="btn sm" onClick={() => (allSelected ? clearAll(g) : selectAll(g))}>
                  {allSelected ? t("picker.clearAll") : t("picker.selectAll")}
                </button>
              </span>
            </div>
            <div className="pg-models">
              {g.models.map((m) => {
                const key = keyOf(g, m);
                const active = selected.has(key);
                return (
                  <label key={key} className={active ? "active" : ""}>
                    <input
                      type="checkbox"
                      checked={active}
                      onChange={() => toggle(g, m)}
                    />
                    {m}
                  </label>
                );
              })}
            </div>
          </div>
        );
      })}
    </div>
  );
}
