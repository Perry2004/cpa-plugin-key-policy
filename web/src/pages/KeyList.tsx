import { useCallback, useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { listKeys, deleteKey, rotateKey, resetRPM } from "../api/keys";
import { formatCredentialLabel, providerLabel } from "../api/models";
import type { KeyPublic } from "../types";
import PlainKeyModal from "../components/PlainKeyModal";
import { useT } from "../i18n";

// Renders a key's daily/weekly dollar usage against its limits. Empty limits
// (0) show as "不限"; usage at/over a limit is flagged in the danger color so an
// admin can spot a throttled key at a glance.
//
// When the backend reports cache stats (cache-read tokens + non-cache input
// tokens), a third line shows cache spend and hit-rate per window. Hit-rate =
// cacheRead / (cacheRead + input); cache-creation tokens are excluded by the
// backend so this stays a clean "of the input we read, how much was cached".
export default function KeyList() {
  const t = useT();
  const [keys, setKeys] = useState<KeyPublic[]>([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [plain, setPlain] = useState<string | null>(null);
  const [plainTitle, setPlainTitle] = useState<string>("");

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      setKeys(await listKeys());
    } catch (e) {
      const err = e as { response?: { data?: { error?: { message?: string } } }; message?: string };
      setError(err.response?.data?.error?.message ?? err.message ?? t("keys.loadFailed"));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    void load();
  }, [load]);

  const onRotate = async (id: string) => {
    if (!confirm(t("keys.rotateConfirm", { id }))) return;
    try {
      const r = await rotateKey(id);
      setPlain(r.plain_key);
      setPlainTitle(t("keys.rotated"));
      void load();
    } catch (e) {
      alert((e as Error).message ?? t("keys.rotateFailed"));
    }
  };

  const onReset = async (id: string) => {
    try {
      await resetRPM(id);
      void load();
    } catch (e) {
      alert((e as Error).message ?? t("keys.resetFailed"));
    }
  };

  const onDelete = async (id: string) => {
    if (!confirm(t("keys.deleteConfirm", { id }))) return;
    try {
      await deleteKey(id);
      void load();
    } catch (e) {
      alert((e as Error).message ?? t("keys.deleteFailed"));
    }
  };

  return (
    <div>
      {/* Desktop: page toolbar (h1 + refresh). Nav/new-key live in the topnav. */}
      <div className="fp-head mobile-hidden" style={{ margin: "0 0 16px" }}>
        <h1>{t("header.keyList")}</h1>
        <div className="fp-actions">
          <button className="btn sm" onClick={load}>{t("keys.refresh")}</button>
        </div>
      </div>
      {error && <div className="error">{error}</div>}
      {loading ? (
        <div className="muted">{t("keys.loading")}</div>
      ) : keys.length === 0 ? (
        <div className="card muted">{t("keys.empty")}</div>
      ) : (
        /* Unified card grid: mobile stack + desktop grid (CSS switches). */
        <div className="card-stack">
          {keys.map((k) => (
            <KeyCard
              key={k.id}
              k={k}
              onDelete={onDelete}
              onRotate={onRotate}
              onReset={onReset}
            />
          ))}
        </div>
      )}

      {/* Mobile: FAB + bottom tab bar */}
      <Link to="/keys/new" className="fab" aria-label={t("keys.newKey")}>+</Link>
      <MobileTabBar active="keys" />

      {plain && (
        <PlainKeyModal
          plainKey={plain}
          title={plainTitle}
          onClose={() => setPlain(null)}
        />
      )}
    </div>
  );
}

// Mobile key card with swipe-to-revoke. Renders daily/weekly dollar usage
// and the first few model aliases as chips. Tapping
// the card navigates to the detail/usage page; swiping left reveals a
// destructive Revoke action that calls onDelete.
function KeyCard({
  k,
  onDelete,
  onRotate,
  onReset,
}: {
  k: KeyPublic;
  onDelete: (id: string) => void;
  onRotate?: (id: string) => void;
  onReset?: (id: string) => void;
}) {
  const t = useT();
  const nav = useNavigate();
  const ref = useRef<HTMLDivElement>(null);
  const [dx, setDx] = useState(0);          // current swipe translate
  const [revoking, setRevoking] = useState(false);
  const startX = useRef(0); const startY = useRef(0); const dragging = useRef(false); const horizontal = useRef(false); const moved = useRef(false);

  const providers = (k.scopes ?? []).map(s => s.provider);
  const accountLabels = (k.scopes ?? []).map(s => s.auth_id ? formatCredentialLabel(s.provider, s.auth_id) : "");
  const dollarWindows = (["daily", "weekly"] as const).map((window) => ({
    window,
    used: k.usage[`${window}_usd`],
    limit: k.usage[`${window}_limit_usd`],
    unpriced: k.usage[`${window}_unpriced_requests`] ?? 0,
  }));
  const over = dollarWindows.some(({ used, limit }) => limit > 0 && used >= limit) ||
    ((k.daily_limit_tokens ?? 0) > 0 && (k.usage.daily_tokens ?? 0) >= k.daily_limit_tokens!) ||
    ((k.weekly_limit_tokens ?? 0) > 0 && (k.usage.weekly_tokens ?? 0) >= k.weekly_limit_tokens!);
  const models = k.models ?? [];
  // Deduplicate by alias name for display: a multi-target alias resolves
  // to multiple ModelRules sharing one alias, but the key list should show
  // each alias once (not 'test' twice for a 2-target alias).
  const uniqueAliases: string[] = [];
  const seenAlias = new Set<string>();
  for (const m of models) {
    const key = (m.alias ?? "").toLowerCase();
    if (key && !seenAlias.has(key)) {
      seenAlias.add(key);
      uniqueAliases.push(m.alias);
    }
  }
  const shownChips = uniqueAliases.slice(0, 2);
  const moreCount = Math.max(0, uniqueAliases.length - 2);

  const onPointerDown = (e: React.PointerEvent) => {
    dragging.current = true; horizontal.current = false; moved.current = false;
    startX.current = e.clientX; startY.current = e.clientY;
    (e.target as HTMLElement).setPointerCapture?.(e.pointerId);
  };
  const onPointerMove = (e: React.PointerEvent) => {
    if (!dragging.current) return;
    const ddx = e.clientX - startX.current;
    const ddy = e.clientY - startY.current;
    if (!horizontal.current && Math.abs(ddx) > 8 && Math.abs(ddx) > Math.abs(ddy)) {
      horizontal.current = true; // lock to horizontal swipe
    }
    if (horizontal.current) {
      e.preventDefault();
      moved.current = true;
      setDx(Math.max(-96, Math.min(0, ddx))); // only allow left swipe
    }
  };
  const onPointerUp = () => {
    if (!dragging.current) return;
    dragging.current = false;
    if (horizontal.current) {
      if (dx <= -64) { setRevoking(true); setDx(-88); }
      else { setDx(0); }
    }
  };

  // Click handles tap-to-open. Skipped when the pointer turned into a swipe
  // (moved.current) or the revoke panel is revealed, so a swipe doesn't also
  // navigate. Using onClick (instead of navigating from pointerup) is more
  // reliable on mobile browsers where pointerup can be swallowed by touch
  // handling.
  const onClick = () => {
    if (moved.current || revoking) return;
    nav(`/keys/${encodeURIComponent(k.id)}/usage`);
  };

  const doRevoke = () => { setDx(0); setRevoking(false); onDelete(k.id); };

  return (
    <div
      ref={ref}
      className={"keycard" + (k.enabled ? "" : " disabled") + (over ? " over" : "")}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      onClick={onClick}
      style={{ transform: `translateX(${dx}px)`, touchAction: "pan-y" }}
    >
      <div className="kc-revoke" style={{ opacity: revoking || dx < -8 ? 1 : 0, transition: "opacity 150ms" }}
           onClick={(e) => { e.stopPropagation(); if (revoking) doRevoke(); }}>
        <span className="revoke-icon">⊘</span>
        <span>{t("keys.mobile.revoke")}</span>
      </div>
      <div className="kc-head">
        <span className="kc-dot" />
        <span className="kc-name">{k.name || k.id}</span>
        <span className="kc-chevron">›</span>
      </div>
      <div className="kc-preview">{k.key_preview}</div>
      {(uniqueAliases.length > 0 || !k.scopes?.length) && (
        <div className="kc-meta">
          <span>{t("scopes.explicit", { count: uniqueAliases.length })}</span>
        </div>
      )}
      {dollarWindows.map(({ window, used, limit, unpriced }) => (
        <div key={window}>
          <div className="kc-meta">
            <span>{t(`usage.${window}Cost`)}</span>
            <span>{"$" + used.toFixed(2) + (unpriced ? "+" : "")} / {limit > 0 ? "$" + limit.toFixed(2) : t("keys.mobile.noLimit")}</span>
          </div>
          {limit > 0 && (
            <div className="kc-bar"><span style={{ width: Math.min(100, (used / limit) * 100) + "%" }} /></div>
          )}
        </div>
      ))}
      {(["daily", "weekly"] as const).map((window) => {
        const used = k.usage[`${window}_tokens`] ?? 0;
        const quota = k[`${window}_limit_tokens`] ?? 0;
        return <div key={window}>
          <div className="kc-meta">
            <span>{t(`usage.${window}Tokens`)}</span>
            <span>{used.toLocaleString()} / {quota > 0 ? quota.toLocaleString() : t("keys.mobile.noLimit")}</span>
          </div>
          {quota > 0 && (
            <div className="kc-bar"><span style={{ width: Math.min(100, (used / quota) * 100) + "%" }} /></div>
          )}
        </div>;
      })}
      {!!k.scopes?.length && (
        <div className="scope-chips">
          {k.scopes.map((s, i) => (
            <span
              className="scope-chip"
              key={JSON.stringify(s)}
              title={s.auth_id || s.provider}
            >
              {s.auth_id
                ? `${providerLabel(s.provider, providers)} · ${accountLabels.indexOf(accountLabels[i]) === accountLabels.lastIndexOf(accountLabels[i]) ? accountLabels[i] : s.auth_id}`
                : t("scopes.allOfProvider", { provider: providerLabel(s.provider, providers) })}
            </span>
          ))}
        </div>
      )}
      {shownChips.length > 0 && (
        <div className="kc-chips">
          {shownChips.map((a) => <span key={a} className="chip">{a}</span>)}
          {moreCount > 0 && <span className="chip more">+{moreCount}</span>}
        </div>
      )}

      {/* Desktop: hover/focus action row. Not an overlay — sits at the card
       * footer and expands on hover/focus-within so card info stays visible.
       * Hidden on mobile (CSS .kc-actions display:none under 641px). The
       * swipe-to-revoke layer above handles mobile delete. */}
      <div className="kc-actions">
        <Link to={`/keys/${encodeURIComponent(k.id)}/usage`}>
          <button className="btn sm" onClick={(e) => e.stopPropagation()}>{t("keys.detail")}</button>
        </Link>
        <Link to={`/keys/${encodeURIComponent(k.id)}/edit`}>
          <button className="btn sm" onClick={(e) => e.stopPropagation()}>{t("keys.edit")}</button>
        </Link>
        {onReset && <button className="btn sm" onClick={(e) => { e.stopPropagation(); onReset(k.id); }}>{t("keys.resetRpm")}</button>}
        {onRotate && <button className="btn sm" onClick={(e) => { e.stopPropagation(); onRotate(k.id); }}>{t("keys.rotate")}</button>}
        <button className="btn sm danger" onClick={(e) => { e.stopPropagation(); onDelete(k.id); }}>{t("keys.delete")}</button>
      </div>
    </div>
  );
}

// Mobile bottom tab bar. Active tab is highlighted with a 2px primary
// underline. Shown only on narrow screens via .tabbar CSS. The "usage" tab
// is hidden on the key list / new / edit screens (usage is per-key); it only
// appears once the user has opened a specific key's usage page.
// Compact top bar for mobile create/edit screens (desktop keeps the h2).
export function MobileFormHeader({ title, backTo }: { title: string; backTo: string }) {
  const t = useT();
  return (
    <div className="mobile-form-header mobile-only">
      <Link to={backTo} className="mfb-back">
        {t("keyUsage.back")}
      </Link>
      <h2 className="mfb-title">{title}</h2>
    </div>
  );
}

export function MobileTabBar({
  active,
  showUsage = false,
  usagePath = "/keys",
}: {
  active: "keys" | "usage" | "new";
  showUsage?: boolean;
  usagePath?: string;
}) {
  const t = useT();
  const nav = useNavigate();
  const tab = (id: "keys" | "usage" | "new", label: string, icon: string, target: string) => (
    <button
      className={"tab" + (active === id ? " active" : "")}
      onClick={() => nav(target)}
    >
      <span className="tab-icon">{icon}</span>
      <span>{label}</span>
    </button>
  );
  return (
    <nav className={"tabbar" + (showUsage ? "" : " tabbar--no-usage")}>
      {tab("keys", t("keys.mobile.tabKeys"), "#", "/keys")}
      {showUsage && tab("usage", t("keys.mobile.tabUsage"), "#", usagePath)}
      {tab("new", t("keys.mobile.tabNew"), "+", "/keys/new")}
    </nav>
  );
}
