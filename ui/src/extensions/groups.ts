import { computed } from "vue";
import { state } from "../state/desktop";
import type { ExtensionState } from "../generated/mygo";

export const pluginId = (x: ExtensionState) =>
  x.packageSource === "managed" || x.managedAvailable ? x.channelId! : x.id;

const accountsByPlugin = computed(() => {
  const groups = new Map<string, ExtensionState[]>();
  for (const x of state.value?.extensions ?? []) {
    const id = pluginId(x);
    if (id === x.id) continue;
    if (!groups.has(id)) groups.set(id, []);
    groups.get(id)!.push(x);
  }
  return groups;
});

export const extensionList = computed(() =>
  (state.value?.extensions ?? []).filter((x) => pluginId(x) === x.id),
);
export function accountsOf(x: ExtensionState) {
  return accountsByPlugin.value.get(pluginId(x)) ?? [];
}
export const connected = (x: ExtensionState) =>
  state.value?.messageChannels[x.id]?.phase === "connected";
export function active(x: ExtensionState) {
  const accounts = accountsOf(x);
  return accounts.length
    ? accounts.some(connected)
    : x.packageFormat === "http"
      ? connected(x)
      : x.enabled;
}
