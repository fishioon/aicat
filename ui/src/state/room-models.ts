import { computed } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import {
  extensionOf,
  activity,
  roomExtensionId,
  navigate,
  shell,
  state,
} from "./desktop";
import { useList } from "./list";
import type { Model, ExtensionState } from "../generated/mygo";

function defaultModel(models: Model[], selected?: string) {
  return models.find((m) => (selected ? m.model === selected : m.isDefault));
}

export function agentModelLabel(agent: ExtensionState) {
  const model = defaultModel(agent.models ?? [], agent.defaultModel);
  if (!model) return agent.defaultModel || t("跟随 Agent 默认模型");
  if (!agent.modelApi) return model.displayName;

  const source = model.model.split("/", 1)[0];
  const id = model.model.slice(source.length + 1);
  if (agent.nativeAccount?.id === source) return model.displayName;
  const provider = state.value?.providers.find((p) => p.id === source);
  if (!provider) return model.displayName;
  const name = provider.models.models.find((m) => m.id === id)?.name;
  return `${provider.name || source} · ${name || id}`;
}

export function defaultModelLabel(
  models: Model[],
  selected?: string,
  fromAccount = false,
) {
  const model = defaultModel(models, selected);
  const name = model?.displayName || selected;
  return name
    ? t(fromAccount ? "跟随账号 · {model}" : "跟随 Agent · {model}", {
        model: name,
      })
    : t("跟随 Agent 默认模型");
}

export const installedAgents = computed(() =>
  (state.value?.extensions ?? []).filter(
    (x) => x.packageFormat === "agent" && x.installed,
  ),
);
export const defaultAgent = computed(() =>
  extensionOf(state.value?.roomDefaultAgent ?? ""),
);
export function openAgent(id: string) {
  shell.customInstallOpen = shell.httpChannelAddOpen = false;
  navigate("extensions", {
    extension: extensionOf(id)?.packageFormat === "agent" ? id : "",
    extensionCategory: "agent",
    extensionQuery: "",
    extensionSource: "all",
  });
}
export const chatModels = computed(() => {
  const ids = new Set<string>();
  for (const provider of state.value?.providers ?? []) {
    const enabled = new Set(provider.enabled);
    for (const model of provider.models.models) {
      if (model.kind === "chat" && enabled.has(model.id))
        ids.add(provider.id + "/" + model.id);
    }
  }
  return ids;
});

export function agentProviderAction(agent: ExtensionState) {
  const id = agent.defaultModel?.split("/")[0];
  if (agent.nativeAccount && agent.nativeAccount.id === id)
    return { label: t("查看扩展"), run: () => openAgent(agent.id) };
  if (id && state.value?.providers.some((p) => p.id === id))
    return {
      label: t("启用模型"),
      run: () => navigate("provider", { provider: id }),
    };
  return providerAction.value;
}

export const providerAction = computed(() => {
  const providers = state.value?.providers ?? [];
  const target =
    providers.find((p) => p.models.models.some((m) => m.kind === "chat")) ??
    providers.find((p) => !p.models.models.length);
  return {
    label: target ? t("启用模型") : t("接入供应商"),
    run: () => navigate("provider", { provider: target?.id ?? "" }),
  };
});

const enabledChannels = computed(() => {
  const current = state.value;
  return new Set(
    current?.extensions
      .filter((x) => x.enabled && current.messageChannels[x.id])
      .map((x) => x.id),
  );
});

export const roomList = useList(
  host.listRooms,
  () => activity.rooms,
  () =>
    state.value && (enabledChannels.value.size || shell.route === "messages")
      ? ""
      : undefined,
);

function needsModel(id: string, model: string) {
  const item = extensionOf(id);
  return (
    !item?.installed ||
    (!!item.modelApi &&
      item.agentStatus !== "checking" &&
      !item.models?.some((m) => m.model === model))
  );
}
export const roomsNeedingModel = computed(() =>
  roomList.items.value.filter(
    (room) =>
      enabledChannels.value.has(roomExtensionId(room)) &&
      room.settings.automatic &&
      needsModel(room.settings.agent, room.settings.model),
  ),
);

export const suggestDefaultModel = computed(
  () =>
    enabledChannels.value.size > 0 &&
    state.value?.roomDefaultAutomatic &&
    !defaultAgent.value?.ready &&
    defaultAgent.value?.agentStatus !== "checking",
);
