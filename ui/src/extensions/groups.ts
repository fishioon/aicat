import { computed } from "vue";
import { t } from "../i18n";
import { state, type ExtensionSourceFilter } from "../state/desktop";
import { agentModelLabel } from "../state/room-models";
import type { ExtensionState } from "../generated/mygo";

export function extensionSource(x: ExtensionState): {
  group: Exclude<ExtensionSourceFilter, "all">;
  label: string;
} {
  if (x.builtin) return { group: "builtin", label: t("内置") };
  switch (x.packageSource) {
    case "registry":
      return { group: "recommended", label: "npm" };
    case "github":
      return { group: "recommended", label: "GitHub" };
    case "acp":
      return { group: "custom", label: "ACP Registry" };
    default:
      return { group: "custom", label: t("自定义") };
  }
}

export const pluginId = (x: ExtensionState) => x.pluginId || x.id;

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
export function agentStatus(x: ExtensionState) {
  if (!x.installed) return t("未安装");
  if (x.ready) return agentModelLabel(x);
  switch (x.agentStatus) {
    case "checking":
      return t("正在检查…");
    case "account":
      return t("请检查账号");
    case "missing":
      return t("请选择模型");
    case "models":
      return t("暂无可用模型");
    case "unchecked":
      return t("已安装");
    default:
      return t("待配置");
  }
}

export function active(x: ExtensionState) {
  if (x.packageFormat === "agent") return x.ready;
  const accounts = accountsOf(x);
  return accounts.length
    ? accounts.some(connected)
    : x.packageFormat === "http"
      ? connected(x)
      : x.enabled;
}
