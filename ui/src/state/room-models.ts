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

export function defaultModelLabel(models: Model[], selected?: string) {
  const model = models.find((m) =>
    selected ? m.model === selected : m.isDefault,
  );
  const name = model?.displayName || selected;
  return name
    ? t("跟随默认 · {model}", { model: name })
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

export const accountProviders = computed(() =>
  (state.value?.extensions ?? []).flatMap((agent) =>
    agent.accountProvider ? [{ agent, account: agent.accountProvider }] : [],
  ),
);
export const visibleAccounts = computed(() =>
  accountProviders.value.filter(
    ({ agent, account }) => agent.installed && account.listed && account.linked,
  ),
);
export const allModels = computed(() => {
  const ids = matchingModels();
  for (const { agent, account } of visibleAccounts.value)
    if (agent.installed)
      for (const id of account.enabled) ids.add(account.id + "/" + id);
  return ids;
});

export function providerChoices(agent: ExtensionState) {
  const ids = matchingModels(agent.modelApi);
  const choices = (state.value?.providers ?? [])
    .filter((p) => p.enabled.some((id) => ids.has(p.id + "/" + id)))
    .map(({ id, name }) => ({ id, name }));
  for (const { account } of visibleAccounts.value) {
    if (
      account.id !== agent.accountProvider?.id &&
      account.enabled.length &&
      agent.modelApi &&
      account.apis.includes(agent.modelApi)
    )
      choices.push({ id: account.id, name: account.name });
  }
  const account = agent.accountProvider;
  if (account?.enabled.length)
    choices.unshift({
      id: account.id,
      name: account.listed
        ? account.name
        : t("{name} 账号", { name: account.name }),
    });
  return choices;
}

export function providerName(id: string) {
  return (
    accountProviders.value.find((x) => x.account.id === id)?.account.name ??
    state.value?.providers.find((x) => x.id === id)?.name ??
    id
  );
}

export function openProvider(id = "") {
  navigate("provider", { provider: id });
}

export function agentProviderAction(agent: ExtensionState) {
  const account = agent.accountProvider;
  const id =
    agent.provider || agent.autoProvider || agent.defaultModel?.split("/")[0];
  if (
    account &&
    (id === account.id || (!id && account.linked && !account.enabled.length))
  )
    return {
      label: !account.linked
        ? t("查看扩展")
        : t("查看 {name}", { name: account.name }),
      run: () =>
        !account.linked ? openAgent(agent.id) : openProvider(account.id),
    };
  const owner = accountProviders.value.find((x) => x.account.id === id);
  if (owner)
    return {
      label: t("查看 {name}", { name: owner.account.name }),
      run: () =>
        owner.account.listed
          ? openProvider(owner.account.id)
          : openAgent(owner.agent.id),
    };
  if (id && state.value?.providers.some((p) => p.id === id))
    return { label: t("启用模型"), run: () => openProvider(id) };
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
