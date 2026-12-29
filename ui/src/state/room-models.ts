import type { Model } from "../generated/mygo";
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

function defaultModel(models: Model[], selected?: string) {
  return models.find((m) => (selected ? m.model === selected : m.isDefault));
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
function matchingModels(api?: string) {
  const ids = new Set<string>();
  for (const provider of state.value?.providers ?? []) {
    const enabled = new Set(provider.enabled);
    for (const model of provider.models.models) {
      if (
        model.kind === "chat" &&
        enabled.has(model.id) &&
        (!api || !model.apis?.length || model.apis.includes(api))
      )
        ids.add(provider.id + "/" + model.id);
    }
  }
  return ids;
}
export const chatModels = computed(() => matchingModels());
const apiModels = computed(() => {
  const byAPI = new Map<string, Set<string>>();
  for (const { modelApi } of installedAgents.value) {
    if (modelApi && !byAPI.has(modelApi))
      byAPI.set(modelApi, matchingModels(modelApi));
  }
  return byAPI;
});
export function modelsFor(api: string) {
  return apiModels.value.get(api) ?? new Set<string>();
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
    (item.modelApi ? !modelsFor(item.modelApi).has(model) : false)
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
    needsModel(
      state.value.roomDefaultAgent,
      defaultAgent.value?.defaultModel ?? "",
    ),
);
