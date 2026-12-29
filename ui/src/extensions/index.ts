import { state, navigate } from "../state/desktop";
import type { ExtensionState } from "../generated/mygo";
import ChannelSettings from "../channels/Settings.vue";
import HTTPSettings from "../channels/HTTPSettings.vue";
import { t, locale } from "../i18n";
import type { ExtensionUI } from "./types";

const modules = import.meta.glob<{ default: ExtensionUI }>("./*/index.ts", {
  eager: true,
});
const uis: Record<string, ExtensionUI> = Object.fromEntries(
  Object.entries(modules).map(([path, m]) => [path.split("/")[1], m.default]),
);

const channelIcons = import.meta.glob<string>("./*/assets/*.png", {
  eager: true,
  query: "?url",
  import: "default",
});
export function extensionName(x: ExtensionState) {
  return x.packageFormat === "http" ? x.name : t(x.name);
}

export function extensionSummary(x: ExtensionState) {
  return x.summaries?.[locale.value] ?? t(x.summary);
}

export function uiOf(x?: ExtensionState): ExtensionUI {
  if (!x) return {};
  if (x.packageFormat === "http") {
    const channel = state.value?.messageChannels[x.id];
    return {
      iconImage: channel?.icon,
      Settings: HTTPSettings,
      workArea: () => {
        if (!x.enabled) return;
        return {
          label: "打开消息",
          icon: "messages",
          run: () => navigate("messages"),
        };
      },
      status: () => {
        const id = x.id + "-status";
        if (channel?.error) return { id, text: channel.error };
        if (x.enabled && channel?.phase === "connected" && channel.accountId)
          return { id, text: t("当前账号 {id}", { id: channel.accountId }) };
        if (!x.enabled && x.canEnable)
          return { id, text: t("配置完成，可以启用") };
      },
    };
  }

  if (x.packageFormat === "agent")
    return {
      ...uis[x.id],
      iconImage: x.iconImage ?? uis[x.id]?.iconImage,
      workArea: () =>
        x.ready
          ? {
              label: "打开消息",
              icon: "messages",
              run: () => navigate("messages"),
            }
          : undefined,
    };
  if (!x.package) return uis[x.id] ?? {};
  const native = x.packageFormat === "aicat";
  const editable = x.configFields ?? [];
  const channel = state.value?.messageChannels[x.id];
  const messages = x.statusMessages?.[locale.value];
  return {
    iconImage:
      channel?.icon ||
      uis[x.pluginId || x.id]?.iconImage ||
      channelIcons[`./${x.pluginId || x.id}/assets/${x.pluginId || x.id}.png`],
    recovery: uis[x.pluginId || x.id]?.recovery,
    Settings:
      native &&
      editable.length &&
      (!x.enabled || editable.some((field) => field.section))
        ? ChannelSettings
        : undefined,
    workArea: () => {
      if (!x.enabled) return;
      return {
        label: "打开消息",
        icon: "messages",
        run: () => navigate("messages"),
      };
    },
    status: () => {
      const id = x.id + "-status";
      if (channel?.error)
        return { id, text: messages?.[channel.error] ?? channel.error };
      if (x.enabled && channel?.phase === "connected" && channel.accountId)
        return { id, text: t("当前账号 {id}", { id: channel.accountId }) };
      if (
        !x.enabled &&
        x.installed &&
        native &&
        x.canEnable &&
        editable.some((f) => f.required)
      )
        return { id, text: t("配置完成，可以启用") };
    },
  };
}
