import { computed, shallowReactive, watch, type Ref } from "vue";
import type { ExtensionState } from "../generated/mygo";
import { host } from "../host";
import { isInstalling } from "./packages";

type Check =
  | { status: "checking" | "failed" }
  | { status: "current" | "available"; version: string; expires: number };

// Keep results across detail visits, without polling or caching across app restarts.
const checks = shallowReactive(new Map<string, Check>());
const cacheDuration = 6 * 60 * 60 * 1000;

export function useAgentUpdate(plugin: Ref<ExtensionState | undefined>) {
  const key = computed(() => {
    const x = plugin.value;
    if (
      x?.installed &&
      x.packageFormat === "agent" &&
      x.packageSource === "registry" &&
      !x.version &&
      !isInstalling(x)
    )
      return JSON.stringify([x.id, x.registry, x.installedVersion]);
  });
  const agentUpdate = computed(() =>
    key.value ? checks.get(key.value) : undefined,
  );

  async function checkAgentUpdate(force = true) {
    const k = key.value;
    const x = plugin.value;
    if (!k || !x) return;
    const cached = checks.get(k);
    if (cached?.status === "checking") return;
    if (!force && cached && "expires" in cached && cached.expires > Date.now())
      return;
    checks.set(k, { status: "checking" });
    try {
      const version = await host.latestAgentVersion(x.id);
      checks.set(k, {
        status: version === x.installedVersion ? "current" : "available",
        version,
        expires: Date.now() + cacheDuration,
      });
    } catch {
      checks.set(k, { status: "failed" });
    }
  }

  watch(key, () => checkAgentUpdate(false), { immediate: true });
  return { agentUpdate, checkAgentUpdate };
}
