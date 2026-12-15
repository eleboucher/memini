/**
 * memini Control UI contribution: the per-session recall toggle.
 *
 * Two registered actions, one backend:
 *   - "recall-toggle" (composer toolbar, next to the permission picker): a
 *     two-state fast-path toggle. It flips the EFFECTIVE state and persists
 *     it as an explicit session override, so a click always leaves a durable
 *     record (the command grammar's on/off).
 *   - "recall-reset" (session menu): removes the override entirely
 *     ("default"), restoring the config default. Hidden unless the current
 *     session is known to carry an explicit override.
 *
 * State is read through the gateway method memini.recallToggle.get and
 * written through the recallToggle.set plugin session action (host-audited,
 * operator.write by default). The host renders icon-only composer actions,
 * so the action LABEL carries the state ("memini recall: on (session)" etc.)
 * as its accessible name/tooltip.
 *
 * resolve() is SYNCHRONOUS in the host contract — it cannot do RPC — so the
 * current state is cached locally (per session key) and refreshed on
 * activation, on subscribe events (debounced), and after every successful
 * write. Worst case a label is briefly stale until the next snapshot event;
 * that is accepted (plan risk #2).
 *
 * This module must stay DOM-free at module scope AND inside activate():
 * registration only, no document/window access. That keeps the bundle
 * dependency-free and the activate() path unit-testable under node --test.
 */

import { defineControlUiPlugin } from "openclaw/plugin-sdk/control-ui";
import type { ControlUiDisposer, ControlUiHost } from "openclaw/plugin-sdk/control-ui";

type RecallToggleRecord = { enabled: boolean; updatedAt: number };

type ToggleState = {
  override: RecallToggleRecord | null;
  explicit: boolean;
  effective: boolean;
  configDefault: boolean;
};

// "unknown" = the gateway could not be reached (offline, missing scope, or
// store failure). Rendered as such and never guessed from stale state.
type CachedState = ToggleState | "unknown";

const GET_METHOD = "memini.recallToggle.get";
const SESSION_ACTION_METHOD = "plugins.sessionAction";
const SET_ACTION_ID = "recallToggle.set";
const PLUGIN_ID = "memini";
// Small debounce: a session-switch burst costs one request, and the label is
// never waiting on more than this to update.
const REFRESH_DEBOUNCE_MS = 50;

// The composer button is icon-only, so the label IS the state report.
function labelFor(state: CachedState | undefined): string {
  if (!state || state === "unknown") return "memini recall: unknown";
  const mode = state.explicit ? "session" : "default";
  return `memini recall: ${state.effective ? "on" : "off"} (${mode})`;
}

function errorMessage(error: unknown): string {
  const message = (error as any)?.message;
  return typeof message === "string" && message ? message : String(error);
}

export default defineControlUiPlugin({
  id: PLUGIN_ID,
  activate(host: ControlUiHost): ControlUiDisposer | void {
    const cache = new Map<string, CachedState>();
    let debounceTimer: ReturnType<typeof setTimeout> | null = null;
    let pendingKey: string | null = null;

    // host.ui's toast surface, defensively: ControlUiHost.ui.showToast was
    // added AFTER this plugin's peer floor (2026.12.10), so the optional call
    // degrades silently on older hosts — the toggle still flips state there,
    // it just shows no visible confirmation.
    const toast = (message: string, severity: "info" | "error"): void => {
      const ui = host.ui as Partial<{
        showToast: (toast: {
          message: string;
          severity: "info" | "error";
          placement: "action" | "background";
        }) => void;
      }>;
      ui.showToast?.({ message, severity, placement: "action" });
    };

    // The session-action payload carries agentId for the host's audit
    // metadata; the gateway resolves the config-default leg itself. Pull it
    // from the session row when we have one — never from the toggle state.
    const agentIdFor = (sessionKey: string): string | undefined => {
      const row = host.sessions.rows.find((r) => r.key === sessionKey);
      const id = row?.agentId;
      return typeof id === "string" && id ? id : undefined;
    };

    const refresh = async (sessionKey: string): Promise<void> => {
      if (!sessionKey) return;
      try {
        const agentId = agentIdFor(sessionKey);
        const res: any = await host.request(GET_METHOD, agentId ? { sessionKey, agentId } : { sessionKey });
        const override =
          res && typeof res === "object" && res.override && typeof res.override === "object"
            ? (res.override as RecallToggleRecord)
            : null;
        cache.set(sessionKey, {
          override,
          explicit: res?.explicit === true,
          effective: res?.effective === true,
          configDefault: res?.configDefault === true,
        });
      } catch {
        // Offline / missing scope / store unavailable: show "unknown" rather
        // than a stale or wrong state. The next subscribe event re-fetches.
        cache.set(sessionKey, "unknown");
      }
      host.ui.invalidate();
    };

    const scheduleRefresh = (sessionKey: string): void => {
      pendingKey = sessionKey;
      if (debounceTimer) return;
      debounceTimer = setTimeout(() => {
        debounceTimer = null;
        const key = pendingKey;
        pendingKey = null;
        if (key) void refresh(key);
      }, REFRESH_DEBOUNCE_MS);
    };

    // Initial state for whatever session is selected, then follow selection
    // changes. subscribe() fires on session snapshots; the debounce dedupes a
    // burst so a switch costs one request.
    void refresh(host.sessions.selectedKey);
    const unsubscribe = host.subscribe(() => scheduleRefresh(host.sessions.selectedKey));

    const setOverride = async (
      sessionKey: string,
      action: "on" | "off" | "default",
    ): Promise<void> => {
      const agentId = agentIdFor(sessionKey);
      await host.request(SESSION_ACTION_METHOD, {
        pluginId: PLUGIN_ID,
        actionId: SET_ACTION_ID,
        sessionKey,
        ...(agentId ? { agentId } : {}),
        payload: { action },
      });
    };

    // Composer toolbar toggle (renders immediately before the permission
    // picker; the host shows icon actions there, label as accessible name).
    host.ui.registerAction({
      id: "recall-toggle",
      label: "memini recall",
      icon: "brain",
      placement: "composer",
      resolve: (ctx) => ({
        label: labelFor(cache.get(ctx.sessionKey)),
        disabled: !host.connection.canWrite,
      }),
      run: async (ctx) => {
        const sessionKey = ctx.sessionKey;
        let state = cache.get(sessionKey);
        if (!state || state === "unknown") {
          // Fetch before flipping so the write is based on what the gateway
          // actually holds — another client may have changed it meanwhile.
          await refresh(sessionKey);
          state = cache.get(sessionKey);
          if (!state || state === "unknown") {
            toast("memini: recall state is unavailable right now; try again.", "error");
            return;
          }
        }
        // Two-state semantics: flip the EFFECTIVE state and persist it as an
        // explicit override (the command grammar's on/off).
        const next = !state.effective;
        try {
          await setOverride(sessionKey, next ? "on" : "off");
          await refresh(sessionKey); // authoritative re-read
          toast(
            next
              ? "memini: automatic recall enabled for this session."
              : "memini: automatic recall disabled for this session.",
            "info",
          );
        } catch (error) {
          toast(`memini: could not change recall (${errorMessage(error)})`, "error");
        }
      },
    });

    // Session-menu reset: tri-state parity with the command grammar. Only
    // visible once the session is KNOWN to carry an explicit override.
    host.ui.registerAction({
      id: "recall-reset",
      label: "Reset memini recall to default",
      placement: "session",
      resolve: (ctx) => {
        const state = cache.get(ctx.sessionKey);
        return { hidden: !(state && state !== "unknown" && state.explicit === true) };
      },
      run: async (ctx) => {
        try {
          await setOverride(ctx.sessionKey, "default");
          await refresh(ctx.sessionKey);
          toast("memini: recall reset to the config default for this session.", "info");
        } catch (error) {
          toast(`memini: could not reset recall (${errorMessage(error)})`, "error");
        }
      },
    });

    return () => {
      unsubscribe();
      if (debounceTimer) clearTimeout(debounceTimer);
    };
  },
});
