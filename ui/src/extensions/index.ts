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
  const workArea = () => {
    if (x.packageFormat === "agent" ? x.ready : x.enabled)
      return {
        label: "打开消息",
        icon: "messages",
        run: () => navigate("messages"),
      };
  };
  if (x.packageFormat === "agent")
    return {
      ...uis[x.id],
      iconImage: x.iconImage ?? uis[x.id]?.iconImage,
      workArea,
    };
  const http = x.packageFormat === "http";
  if (!http && !x.package) return uis[x.id] ?? {};
  const native = x.packageFormat === "aicat";
  const editable = x.configFields ?? [];
  const showSettings =
    native &&
    editable.length &&
    (!x.enabled || editable.some((f) => f.section));
  const channel = state.value?.messageChannels[x.id];
  const messages = !http ? x.statusMessages?.[locale.value] : undefined;
  const plugin = x.pluginId || x.id;
  return {
    iconImage: http
      ? channel?.icon
      : channel?.icon ||
        uis[plugin]?.iconImage ||
        channelIcons[`./${plugin}/assets/${plugin}.png`],
    ReplyAccess: native ? uis[plugin]?.ReplyAccess : undefined,
    recovery: http ? undefined : uis[plugin]?.recovery,
    Settings: http ? HTTPSettings : showSettings ? ChannelSettings : undefined,
    workArea,
    status: () => {
      const id = x.id + "-status";
      if (channel?.error)
        return { id, text: messages?.[channel.error] ?? channel.error };
      if (x.enabled && channel?.phase === "connected" && channel.accountId)
        return { id, text: t("当前账号 {id}", { id: channel.accountId }) };
      if (
        !x.enabled &&
        x.canEnable &&
        (http || (x.installed && native && editable.some((f) => f.required)))
      )
        return { id, text: t("配置完成，可以启用") };
    },
  };
}
