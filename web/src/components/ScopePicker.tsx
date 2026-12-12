import { useEffect, useId, useState } from "react";
import {
  fetchScopePreview,
  formatCredentialLabel,
  providerLabel,
  scopeGroups,
  scopeKey,
  type ScopePreview,
} from "../api/models";
import type { KeyScope } from "../types";
import { useT } from "../i18n";

type Props = { scopes: KeyScope[]; onChange: (next: KeyScope[]) => void };

export default function ScopePicker({ scopes, onChange }: Props) {
  const t = useT();
  const id = useId();
  const [preview, setPreview] = useState<ScopePreview | null>();
  const [revision, refresh] = useState(0);

  useEffect(() => {
    let active = true;
    setPreview(undefined);
    void fetchScopePreview().catch(() => null).then((data) => {
      if (active) setPreview(data);
    });
    return () => { active = false; };
  }, [revision]);

  const groups = scopeGroups(preview ?? null, scopes);
  const checked = new Set(scopes.map(scopeKey));

  function toggle(scope: KeyScope) {
    const id = scopeKey(scope);
    onChange(checked.has(id) ? scopes.filter((s) => scopeKey(s) !== id) : [...scopes, scope]);
  }

  return (
    <section className="scope-picker" aria-labelledby={id}>
      <div className="scope-head">
        <div className="scope-head-text">
          <strong id={id} className="scope-title">{t("scopes.title")}</strong>
          <p className="scope-hint">{t("scopes.hint")}</p>
        </div>
        <button
          type="button"
          className="btn sm"
          disabled={preview === undefined}
          onClick={() => refresh((n) => n + 1)}
        >
          {t("keys.refresh")}
        </button>
      </div>

      {preview === undefined && <p className="scope-status" role="status">{t("picker.loading")}</p>}
      {preview === null && <p className="scope-status scope-status-warn" role="status">{t("scopes.unavailable")}</p>}
      {preview && groups.length === 0 && <p className="scope-status">{t("picker.empty")}</p>}

      {groups.length > 0 && (
        <div className="scope-cards">
          {groups.map((group, index) => {
            const rowId = id + "-" + index;
            const provId = scopeKey(group.scope);
            const provActive = checked.has(provId);
            const anyChildActive = group.accounts.some((a) => checked.has(scopeKey(a.scope)));
            const cardActive = provActive || anyChildActive;
            const provName = providerLabel(group.provider, groups.map(g => g.provider));

            // Detect colliding short labels within the same provider so accounts stay unambiguous.
            const labelCounts = new Map<string, number>();
            for (const a of group.accounts) {
              const lbl = formatCredentialLabel(group.provider, a.authId);
              labelCounts.set(lbl, (labelCounts.get(lbl) ?? 0) + 1);
            }

            return (
              <div key={group.provider} className={"scope-card" + (cardActive ? " is-active" : "")}>
                <label className={"scope-provider-row" + (provActive ? " is-selected" : "")}>
                  <div className="scope-row-info">
                    <div className="scope-row-title-line">
                      <span className="scope-provider-name">{provName}</span>
                      {preview && !group.missing && (
                        <span className="scope-meta-dot">{t("scopes.count", { count: group.models.size })}</span>
                      )}
                      {group.missing && (
                        <span className="scope-pill scope-pill-danger" role="alert">{t("scopes.missing")}</span>
                      )}
                    </div>
                    <span id={rowId} className="scope-row-sub">
                      {group.missing ? t(provActive ? "scopes.absent" : "scopes.missing") : t("scopes.allAccounts")}
                    </span>
                  </div>
                  <span className="switch sm">
                    <input
                      type="checkbox"
                      role="switch"
                      aria-label={provName}
                      aria-describedby={rowId}
                      checked={provActive}
                      disabled={(!preview || group.missing) && !provActive}
                      onChange={() => toggle(group.scope)}
                    />
                    <span className="track"><span className="thumb" /></span>
                  </span>
                </label>

                {group.accounts.length > 0 && (
                  <div className="scope-accounts">
                    {group.accounts.map((acct, accountIndex) => {
                      const statusId = rowId + "-" + accountIndex;
                      const acctId = scopeKey(acct.scope);
                      const acctActive = checked.has(acctId);
                      const covered = provActive;
                      const formatted = formatCredentialLabel(group.provider, acct.authId);
                      const displayLabel = acct.missing || (labelCounts.get(formatted) ?? 0) > 1
                        ? acct.authId
                        : formatted;
                      const showCount = preview && !acct.missing && (
                        group.accounts.length > 1 || acct.models.size !== group.models.size
                      );

                      return (
                        <label
                          key={acct.authId}
                          title={acct.authId}
                          className={
                            "scope-account-row"
                            + (acctActive ? " is-selected" : "")
                            + (covered && !acctActive ? " is-covered" : "")
                          }
                        >
                          <div className="scope-row-info" id={statusId}>
                            <div className="scope-row-title-line">
                              <span className={"scope-account-name" + (acct.missing ? " mono" : "")}>
                                {displayLabel}
                              </span>
                              {showCount && (
                                <span className="scope-meta-dot">
                                  {t("scopes.count", { count: acct.models.size })}
                                </span>
                              )}
                              {acct.missing && (
                                <span className="scope-pill scope-pill-danger" role="alert">
                                  {t("scopes.missing")}
                                </span>
                              )}
                              {!acct.missing && (covered || acctActive) && (
                                <span className="scope-pill scope-pill-ok">
                                  {t(acctActive ? "scopes.pinned" : "scopes.included")}
                                </span>
                              )}
                            </div>
                            {acct.missing && (
                              <span className="scope-row-sub scope-warning">{t("scopes.drift")}</span>
                            )}
                          </div>
                          <span className="switch sm">
                            <input
                              type="checkbox"
                              role="switch"
                              aria-label={displayLabel + " · " + provName}
                              aria-describedby={statusId}
                              checked={acctActive}
                              disabled={(!preview || acct.missing) && !acctActive}
                              onChange={() => toggle(acct.scope)}
                            />
                            <span className="track"><span className="thumb" /></span>
                          </span>
                        </label>
                      );
                    })}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}
