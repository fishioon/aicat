import { state, navigate } from "../state/desktop";
import type { ExtensionState } from "../generated/mygo";
import NativeSettings from "../channels/NativeSettings.vue";
import ChannelSettings from "../channels/Settings.vue";
import ChannelDiagnostics from "../channels/Diagnostics.vue";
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
function channelStatus(x: ExtensionState) {
  const channel = state.value?.messageChannels[x.id];
  if (channel?.error) {
    const message =
      x.statusMessages?.[locale.value]?.[channel.error] ?? channel.error;
    if (message) return message;
  }
  if (!x.installed) return t("请先安装插件");
  if (x.enabled)
    return t(channel?.phase === "connected" ? "已连接" : "正在连接");
  if (!channel?.validated)
    return t(x.automaticSetup ? "启用时自动准备账号" : "请配置并验证账号");
  return t(
    x.packageFormat === "aicat"
      ? "配置完成，可以启用"
      : "配置验证通过，可以启用",
  );
}

export function uiOf(x?: ExtensionState): ExtensionUI {
  if (!x) return {};
  if (x.packageFormat !== "aicat" && uis[x.id]) return uis[x.id];
  if (!x.package) return {};
  const iconID = x.id === "wecom-local" ? "wecom" : x.id;
  const automaticOnly =
    x.automaticSetup && x.configFields.every((field) => field.prepared);
  const settings =
    x.packageFormat === "aicat" ? NativeSettings : ChannelSettings;
  return {
    iconImage: channelIcons[`./${iconID}/assets/${iconID}.png`],
    Settings: automaticOnly ? undefined : settings,
    Diagnostics: ChannelDiagnostics,
    workArea: () => {
      if (!x.enabled && !automaticOnly) return;
      return {
        label: automaticOnly ? "打开消息" : "消息",
        icon: "messages",
        run: () => navigate("messages"),
      };
    },
    status: () => {
      if (automaticOnly && !state.value?.messageChannels[x.id]?.error) return;
      return { id: x.id + "-status", text: channelStatus(x) };
    },
  };
}
