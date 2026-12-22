import { computed } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import { activity, roomExtensionId, navigate, shell, state } from "./desktop";
import { useList } from "./list";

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

export const roomsNeedingModel = computed(() =>
  roomList.items.value.filter(
    (room) =>
      enabledChannels.value.has(roomExtensionId(room)) &&
      room.settings.automatic &&
      room.settings.agent === "codex" &&
      !chatModels.value.has(room.settings.model),
  ),
);

export const suggestDefaultModel = computed(
  () =>
    enabledChannels.value.size > 0 &&
    state.value?.roomDefaultAutomatic &&
    state.value.roomDefaultAgent === "codex" &&
    !chatModels.value.has(state.value.roomDefaultModel),
);
