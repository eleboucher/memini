/**
 * memini Control UI contribution: the per-session recall toggle.
 *
 *   - "recall-toggle" / "recall-toggle-off" (composer toolbar): flips the
 *     effective state and stores it as an explicit session override.
 *   - "recall-reset" (session menu): removes the override, shown only when one
 *     exists.
 *
 * resolve() is synchronous, so state is cached per session key and refreshed
 * when the selected session changes and after every write. Must stay DOM-free
 * so activate() can run under node --test.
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

// "unknown" = the gateway read failed (offline, missing scope, store error).
type CachedState = ToggleState | "unknown";

const GET_METHOD = "memini.recallToggle.get";
const SESSION_ACTION_METHOD = "plugins.sessionAction";
const SET_ACTION_ID = "recallToggle.set";
const PLUGIN_ID = "memini";

// The composer button is icon-only, so the label carries the state.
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

    // showToast is newer than the 2026.12.10 peer floor; older hosts get no toast.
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

    const agentIdFor = (sessionKey: string): string | undefined => {
      const row = host.sessions.rows.find((r) => r.key === sessionKey);
      const id = row?.agentId;
      return typeof id === "string" && id ? id : undefined;
    };

    const refresh = async (sessionKey: string): Promise<CachedState | undefined> => {
      if (!sessionKey) return undefined;
      let state: CachedState;
      try {
        const agentId = agentIdFor(sessionKey);
        const res: any = await host.request(GET_METHOD, agentId ? { sessionKey, agentId } : { sessionKey });
        const override =
          res && typeof res === "object" && res.override && typeof res.override === "object"
            ? (res.override as RecallToggleRecord)
            : null;
        state = {
          override,
          explicit: res?.explicit === true,
          effective: res?.effective === true,
          configDefault: res?.configDefault === true,
        };
      } catch {
        state = "unknown";
      }
      cache.set(sessionKey, state);
      host.ui.invalidate();
      return state;
    };

    // subscribe() fires on every gateway/session/agent/theme change; only a
    // change of the selected session needs a new read.
    let selectedKey = host.sessions.selectedKey;
    void refresh(selectedKey);
    const unsubscribe = host.subscribe(() => {
      const key = host.sessions.selectedKey;
      if (key === selectedKey) return;
      selectedKey = key;
      void refresh(key);
    });

    const setOverride = async (
      sessionKey: string,
      action: "on" | "off" | "default",
    ): Promise<void> => {
      const agentId = agentIdFor(sessionKey);
      const res: any = await host.request(SESSION_ACTION_METHOD, {
        pluginId: PLUGIN_ID,
        actionId: SET_ACTION_ID,
        sessionKey,
        ...(agentId ? { agentId } : {}),
        payload: { action },
      });
      // The host resolves a refused or failed action as {ok:false, error}.
      if (res?.ok !== true) throw new Error(res?.error || "the gateway did not confirm the change");
    };

    const runToggle = async (ctx: { sessionKey: string }): Promise<void> => {
      const sessionKey = ctx.sessionKey;
      // Read first: another client may have changed the state since the
      // cached label was rendered.
      const state = await refresh(sessionKey);
      if (!state || state === "unknown") {
        toast("memini: recall state is unavailable right now; try again.", "error");
        return;
      }
      const next = !state.effective;
      try {
        await setOverride(sessionKey, next ? "on" : "off");
        await refresh(sessionKey);
        toast(
          next
            ? "memini: automatic recall enabled for this session."
            : "memini: automatic recall disabled for this session.",
          "info",
        );
      } catch (error) {
        toast(`memini: could not change recall (${errorMessage(error)})`, "error");
      }
    };

    const isOff = (state: CachedState | undefined): boolean =>
      state !== undefined && state !== "unknown" && !state.effective;

    // Icons are fixed per registration, so each state gets its own action.
    for (const [id, icon, showWhenOff] of [
      ["recall-toggle", "brain", false],
      ["recall-toggle-off", "circleX", true],
    ] as const) {
      host.ui.registerAction({
        id,
        label: "memini recall",
        icon,
        placement: "composer",
        resolve: (ctx) => {
          const state = cache.get(ctx.sessionKey);
          return {
            label: labelFor(state),
            disabled: !host.connection.canWrite,
            hidden: isOff(state) !== showWhenOff,
          };
        },
        run: runToggle,
      });
    }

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

    return unsubscribe;
  },
});
