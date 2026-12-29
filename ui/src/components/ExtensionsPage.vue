<script setup lang="ts">
import { computed, reactive, ref, watch } from "vue";
import {
  state,
  currentExtension as selected,
  extensionOf,
  shell,
  navigate,
  popup,
  run,
  problem,
  refresh,
  say,
  modal,
  closeDialog,
  busy,
  errorMessage,
  type MenuEntry,
  confirmDestructive,
} from "../state/desktop";
import { copy } from "../state/traffic";
import RoomPreferences from "./RoomPreferences.vue";
import { useRoomActions } from "../state/room-actions";
import { host } from "../host";
import { locale, t } from "../i18n";
import {
  accountsOf,
  active,
  agentStatus,
  connected,
  extensionList,
  pluginId,
} from "../extensions/groups";
import { extensionName, uiOf } from "../extensions";
import { useChannelRegistration } from "../channels/registration";
import type { ExtensionState } from "../generated/mygo";
import { useAgentUpdate } from "../state/agent-updates";
import {
  cancelInstall,
  installPackage,
  isInstalling,
  isNpmSpec,
  registryLocked,
  setNpmRegistry,
} from "../state/packages";
import ChannelWebButton from "./ChannelWebButton.vue";
import ChannelInitialization from "./ChannelInitialization.vue";
import ExtensionHint from "./ExtensionHint.vue";
import SearchField from "./SearchField.vue";
import MainHeader from "./MainHeader.vue";
import InstallProgress from "./InstallProgress.vue";
import SidebarPanel from "./SidebarPanel.vue";
import SidebarItem from "./SidebarItem.vue";
import SidebarGroup from "./SidebarGroup.vue";
import ExtensionDirectory from "./ExtensionDirectory.vue";
import AgentDefaultModel from "./AgentDefaultModel.vue";
import ACPAccount from "./ACPAccount.vue";
import ACPRegistry from "./ACPRegistry.vue";
import ExtensionSource from "./ExtensionSource.vue";
import HTTPChannelAdd from "./HTTPChannelAdd.vue";
import ToggleSwitch from "./ToggleSwitch.vue";
import IconButton from "./IconButton.vue";
import Icon from "./Icon.vue";
import ExtensionIcon from "./ExtensionIcon.vue";

const information = ref<HTMLDialogElement>();
const adding = ref(false);
watch(
  () => selected.value?.id,
  () => (adding.value = false),
);
const plugin = computed(
  () => selected.value && extensionOf(pluginId(selected.value)),
);
const accounts = computed(() => (plugin.value ? accountsOf(plugin.value) : []));
const multiple = computed(() => accounts.value.length > 1);
const accountList = computed(() => accounts.value.length > 0);
const current = computed(() => {
  if (adding.value) return plugin.value;
  return accounts.value.length === 1 ? accounts.value[0] : selected.value;
});
const { saving: savingRules, updateAccountTriggers } = useRoomActions();
const triggerDefaults = computed(
  () =>
    current.value &&
    state.value?.messageChannels[current.value.id]?.triggerDefaults,
);
const showAccount = computed(
  () => !multiple.value || adding.value || current.value !== plugin.value,
);
const inUse = (x: ExtensionState) =>
  x.packageFormat !== "agent" &&
  [x, ...accountsOf(x)].some(
    (a) => a.enabled || a.enabling || pending.has(a.id),
  );
const quickSetup = (x: ExtensionState) =>
  x.packageFormat === "aicat" &&
  x.installed &&
  x.packageSource !== "managed" &&
  !x.configFields?.length;
const installedOpen = ref(true);
const ui = computed(() => uiOf(current.value));
const installedExtensions = computed(() =>
  extensionList.value.filter((x) => x.installed),
);
const pending = reactive(new Set<string>());
const enableErrors = reactive<Record<string, string>>({});
const operation = computed(() => plugin.value?.operation);
const installing = computed(() => plugin.value && isInstalling(plugin.value));
const { agentUpdate, checkAgentUpdate } = useAgentUpdate(plugin);
const settings = ref<{ dirty?: boolean }>();
const enabled = computed(() => !!current.value?.enabled);
const progress = computed(() =>
  current.value
    ? state.value?.messageChannels[current.value.id]?.progress
    : undefined,
);
const loginChannel = computed(() =>
  current.value?.packageFormat === "http" && progress.value
    ? current.value.id
    : undefined,
);
const standby = computed(
  () =>
    current.value &&
    state.value?.messageChannels[current.value.id]?.phase === "standby",
);
const lede = computed(() => {
  const x = current.value;
  if (!x) return "";
  const messages = x.statusMessages?.[locale.value];
  if (standby.value) return messages?.STANDBY ?? "";
  if (state.value?.messageChannels[x.id]?.phase === "error") return "";
  const guide = messages?.[x.enabled ? "CONNECTED" : "SETUP"];
  return (
    guide || x.summaries?.[locale.value] || t(plugin.value?.lede ?? x.lede)
  );
});
const status = computed(() => ui.value.status?.());
const workArea = computed(() => ui.value.workArea?.());
const recovery = computed(() => {
  const x = current.value;
  if (!x?.installed || installing.value || x.enabling) return;
  const error = enableErrors[x.id] || state.value?.messageChannels[x.id]?.error;
  return error && ui.value.recovery?.(error, x.statusMessages);
});

const result = computed(() => {
  const op = operation.value;
  if (!op) return "";
  if (op.status === "failed")
    return t(
      op.action === "update"
        ? "更新失败，原版本仍可使用。"
        : op.action === "uninstall"
          ? "卸载未完成，请重试。"
          : "安装失败，请重试。",
    );
  if (op.status === "cancelled")
    return t(
      op.action === "update" ? "更新已取消，原版本仍可使用。" : "安装已取消。",
    );
  if (op.status === "completed" && op.action === "uninstall")
    return t("扩展已卸载，配置和数据已保留");
  return "";
});

function installLabel(x: ExtensionState) {
  if (!x.installed)
    return t(
      ["failed", "cancelled"].includes(x.operation.status)
        ? "重新安装"
        : "安装",
    );
  const version =
    agentUpdate.value?.status === "available"
      ? agentUpdate.value.version
      : x.version;
  return x.packageSource === "registry" && version
    ? t("更新至 {version}", { version })
    : t("检查更新");
}

function uninstall(x: ExtensionState) {
  confirmDestructive(
    "卸载扩展",
    x.nativeAccount?.linked
      ? t("卸载会退出 {name} 账号。使用该账号的会话将暂停，消息记录会保留。", {
          name: x.nativeAccount.name,
        })
      : "删除扩展安装包和自定义安装来源，保留配置、凭据和消息数据。",
    async () => {
      if (await run(() => host.uninstallExtension(x.id))) {
        if (current.value?.id === x.id)
          navigate("extensions", { extension: x.id });
        say(t("扩展已卸载，配置和数据已保留"));
      }
    },
  );
}

function openAddMenu(event: MouseEvent) {
  popup(event.currentTarget as Element, [
    {
      label: "接入 HTTP 消息源",
      run: () => {
        shell.customInstallOpen = false;
        shell.httpChannelAddOpen = true;
      },
    },
    {
      label: "从 ACP Registry 安装",
      run: () => {
        shell.httpChannelAddOpen = false;
        shell.customInstallOpen = "acp";
      },
    },
    {
      label: "自定义安装插件",
      run: () => {
        shell.httpChannelAddOpen = false;
        shell.customInstallOpen = true;
      },
    },
  ]);
}

const acp = ref<InstanceType<typeof ACPRegistry>>();
const acpQuery = ref("");
const directory = computed(
  () => !shell.customInstallOpen && !shell.httpChannelAddOpen && !current.value,
);
const showMirror = computed(() => {
  if (shell.httpChannelAddOpen) return false;
  if (shell.customInstallOpen === "acp") return true;
  if (shell.customInstallOpen) {
    const source = shell.customInstallSource.trim();
    return !source || isNpmSpec(source);
  }
  if (directory.value) return shell.extensionSource !== "builtin";
  const item = plugin.value;
  return (
    item &&
    !item.builtin &&
    (item.packageSource === "registry" ||
      (item.packageSource === "custom" && isNpmSpec(item.packageOrigin ?? "")))
  );
});
const scroll = ref<HTMLElement>();
let directoryTop = 0;
watch(directory, (open) => {
  if (!open) directoryTop = scroll.value?.scrollTop ?? 0;
});
watch(
  [
    directory,
    () => shell.customInstallOpen,
    () => shell.httpChannelAddOpen,
    () => current.value?.id,
  ],
  () => {
    if (shell.customInstallOpen !== "acp") acpQuery.value = "";
    if (scroll.value)
      scroll.value.scrollTop = directory.value ? directoryTop : 0;
  },
  { flush: "post" },
);

function choose(id: string) {
  adding.value = false;
  shell.customInstallOpen = false;
  shell.httpChannelAddOpen = false;
  navigate("extensions", { extension: id });
}

function detailStateLabel(x: ExtensionState) {
  if (!x.enabled) return t(x.canEnable || quickSetup(x) ? "未开启" : "待配置");
  const ch = state.value?.messageChannels[x.id];
  if (ch?.phase === "standby")
    return x.statusMessages?.[locale.value]?.ACCOUNT_INACTIVE ?? t("等待切换");
  if (ch)
    return t(
      ch.phase === "error"
        ? "未连接"
        : ch.phase === "connected"
          ? "已连接"
          : "正在连接",
    );
  return t("已启用");
}

const toggleDisabled = (x: ExtensionState) =>
  !x.enabling &&
  (pending.has(x.id) ||
    busy.value ||
    isInstalling(extensionOf(pluginId(x))) ||
    (!x.enabled &&
      ((!x.canEnable && !quickSetup(x)) ||
        (x.id === current.value?.id && !!settings.value?.dirty))));

function saved(id: string, enable = false) {
  if (selected.value?.id !== id || adding.value) choose(id);
  enableErrors[id] = "";
  const x = extensionOf(id);
  if (enable && x && !x.enabled && x.canEnable) void set(x, true);
}

async function set(x: ExtensionState, on: boolean) {
  if (busy.value) return;
  enableErrors[x.id] = "";
  const apply = async () => {
    try {
      await host.setExtensionEnabled(x.id, on);
    } catch (error) {
      const code = errorMessage(error);
      if (on && uiOf(x).recovery?.(code, x.statusMessages)) {
        enableErrors[x.id] = code;
        if (current.value?.id !== x.id && shell.route === "extensions")
          choose(x.id);
        return;
      }
      enableErrors[x.id] = x.statusMessages?.[locale.value]?.[code] ?? code;
      throw new Error(enableErrors[x.id]);
    }
  };
  if ((x.package || x.packageFormat === "http") && on) {
    pending.add(x.id);
    try {
      await apply();
    } catch (error) {
      problem(error);
    } finally {
      pending.delete(x.id);
      await refresh().catch(problem);
    }
    if (!extensionOf(x.id)?.enabled) return;
  } else if (!(await run(apply))) return;
  if (enableErrors[x.id]) return;
  say(
    t(on ? "已启用 {name}" : "已停用 {name}", {
      name: extensionName(extensionOf(pluginId(x)) ?? x),
    }),
  );
}

const {
  register,
  login: waiting,
  cancel: cancelLogin,
} = useChannelRegistration();
watch(() => selected.value?.id, cancelLogin);

async function toggle(x: ExtensionState) {
  if (quickSetup(x)) {
    if (waiting.value) return cancelLogin();
    return register(
      () => host.configureMessageChannel(x.id, { values: {} }),
      (result) => saved(result.id, !result.existing),
    );
  }
  if (multiple.value && !x.enabled && !x.enabling) choose(x.id);
  if (x.enabling) return host.cancelExtensionEnable(x.id).catch(problem);
  return set(x, !x.enabled);
}

function extensionMenu(x: ExtensionState, inDir: boolean) {
  const xui = uiOf(x);
  const accounts = accountsOf(x);
  const target = accounts[0] ?? x;
  const entries: MenuEntry[] = [];
  if (inDir) entries.push({ label: "配置与详情", run: () => choose(x.id) });
  if (
    inDir &&
    x.installed &&
    x.packageFormat !== "agent" &&
    accounts.length < 2
  )
    entries.push({
      label: target.enabling ? "取消启用" : target.enabled ? "停用" : "启用",
      disabled: toggleDisabled(target),
      run: () => toggle(target),
    });
  if (!inDir && agentUpdate.value)
    entries.push({
      label: "检查更新",
      id: "extension-menu-check-update",
      disabled: agentUpdate.value.status === "checking",
      run: () => checkAgentUpdate(),
    });
  if (!inDir && x.installed && x.packageFormat !== "http")
    entries.push({
      id: "extension-info",
      label: "扩展信息",
      run: () => information.value?.showModal(),
    });
  if (x.packagePresent)
    entries.push({
      label: "卸载扩展",
      id: "extension-menu-uninstall",
      disabled: inUse(x) || busy.value || isInstalling(x),
      run: () => uninstall(x),
    });
  entries.push(...(xui.menu?.() ?? []));
  return entries;
}
const detailMenu = computed(() =>
  plugin.value ? extensionMenu(plugin.value, false) : [],
);
function openExtensionMenu(event: MouseEvent, item?: ExtensionState) {
  popup(
    event.currentTarget as Element,
    item ? extensionMenu(item, true) : detailMenu.value,
  );
}
function openAccount(account: ExtensionState) {
  if (account.enabled && account.packageSource === "managed") {
    const channel = state.value!.messageChannels[account.id];
    modal.value = {
      title: "账号详情",
      message:
        account.statusMessages?.[locale.value]?.[channel.error || ""] ||
        channel.error ||
        (channel.phase === "standby"
          ? account.statusMessages?.[locale.value]?.STANDBY ||
            detailStateLabel(account)
          : t("当前账号 {id}", { id: channel.accountId })),
      actions: [{ label: "关闭", run: closeDialog }],
    };
    return;
  }
  choose(account.id);
}
</script>

<template>
  <div class="split" v-if="state">
    <SidebarPanel
      :heading="t('扩展')"
      id="module-sidebar"
      :aria-label="t('扩展列表')"
    >
      <SidebarItem
        id="extensions-all"
        class="xitem"
        :current="
          !shell.customInstallOpen && !shell.httpChannelAddOpen && !current
        "
        :label="t('全部扩展')"
        @click="choose('')"
      >
        <template #icon><Icon name="extensions" /></template>
        <span class="side-count num">{{ extensionList.length }}</span>
      </SidebarItem>
      <SidebarGroup
        button-id="extensions-installed"
        :label="t('已安装')"
        :expanded="installedOpen"
        :count="installedExtensions.length"
        @toggle="installedOpen = !installedOpen"
      >
        <ul class="side-group-list">
          <li v-for="x in installedExtensions" :key="x.id">
            <SidebarItem
              :id="'extension-' + x.id"
              class="xitem"
              :class="{ muted: !active(x) }"
              :current="
                !shell.customInstallOpen &&
                !shell.httpChannelAddOpen &&
                plugin?.id === x.id
              "
              :label="extensionName(x)"
              @click="choose(x.id)"
            >
              <template #icon><ExtensionIcon :extension="x" /></template>
              <span
                v-if="active(x)"
                class="ext-status-dot"
                :title="
                  x.packageFormat === 'agent' ? agentStatus(x) : t('已启用')
                "
              ></span>
            </SidebarItem>
          </li>
        </ul>
      </SidebarGroup>
    </SidebarPanel>

    <section class="main main-col extensions-main">
      <MainHeader
        class="extension-header"
        :class="{ 'mh-borderless': !directory && !shell.customInstallOpen }"
      >
        <template #leading>
          <nav
            v-if="!directory"
            class="ext-crumb fx g6"
            id="breadcrumb"
            :aria-label="t('当前位置')"
          >
            <button
              type="button"
              id="extension-back-directory"
              class="ext-crumb-btn"
              :aria-label="t('扩展')"
              :title="t('扩展')"
              @click="choose('')"
            >
              <Icon name="back" class="compact-only" /><span
                class="full-label"
                >{{ t("扩展") }}</span
              >
            </button>
            <span class="ink3" aria-hidden="true">/</span>
            <span v-if="shell.customInstallOpen" class="ext-crumb-cur trunc">{{
              shell.customInstallOpen === "acp"
                ? "ACP Registry"
                : t("自定义安装")
            }}</span>
            <span
              v-else-if="shell.httpChannelAddOpen"
              class="ext-crumb-cur trunc"
              >{{ t("接入 HTTP 消息源") }}</span
            >
            <span v-else-if="plugin" class="ext-crumb-cur trunc">{{
              extensionName(plugin)
            }}</span>
          </nav>
          <h1 v-else id="breadcrumb" class="mh-title trunc">
            {{ t("全部扩展") }}
          </h1>
        </template>
        <template #actions v-if="directory || showMirror">
          <label
            v-if="showMirror"
            class="npm-mirror fx g6 t12 ink2"
            :title="t('npm 下载源') + ' · ' + state.npmRegistryURL"
          >
            <span class="full-label">{{ t("npm 国内镜像") }}</span><span
              class="compact-only"
              >{{ t("镜像") }}</span
            >
            <ToggleSwitch
              id="npm-mirror"
              class="sm"
              :checked="state.npmRegistry === 'npmmirror'"
              :disabled="registryLocked"
              :label="t('npm 国内镜像')"
              @change="setNpmRegistry($event ? 'npmmirror' : 'npm')"
            />
          </label>
          <template v-if="directory">
            <SearchField
              id="extension-search"
              v-model="shell.extensionQuery"
              :class="{ filled: shell.extensionQuery }"
              :label="t('在扩展中搜索')"
              @escape="
                shell.extensionQuery = '';
                ($event.target as HTMLInputElement).blur();
              "
            />
            <button
              id="channel-package-add"
              type="button"
              class="btn primary"
              aria-haspopup="menu"
              :aria-label="t('添加')"
              :title="t('添加')"
              @click="openAddMenu"
            >
              <Icon name="plus" /><span>{{ t("添加") }}</span>
            </button>
          </template>
          <template v-else-if="shell.customInstallOpen === 'acp'">
            <SearchField
              id="acp-search"
              v-model="acpQuery"
              :class="{ filled: acpQuery }"
              :label="t('搜索 Agent 或 npm 包')"
              @escape="
                acpQuery = '';
                ($event.target as HTMLInputElement).blur();
              "
            />
            <button
              id="acp-registry-refresh"
              :aria-label="t('刷新目录')"
              class="btn"
              :disabled="acp?.loading || isInstalling()"
              :title="t('刷新目录')"
              @click="acp?.refresh()"
            >
              <Icon name="refresh" class="compact-only" /><span
                class="full-label"
                >{{ t("刷新") }}</span
              >
            </button>
          </template>
        </template>
      </MainHeader>

      <div ref="scroll" class="main-scroll">
        <ACPRegistry
          v-if="shell.customInstallOpen === 'acp'"
          ref="acp"
          :query="acpQuery"
          @installed="choose"
        />
        <ExtensionSource
          v-else-if="shell.customInstallOpen"
          @installed="choose"
        />
        <HTTPChannelAdd v-else-if="shell.httpChannelAddOpen" @added="choose" />
        <ExtensionDirectory
          v-else-if="!current"
          @choose="choose"
          @menu="openExtensionMenu"
        />
        <div
          v-else-if="current && plugin"
          class="xd extension-detail"
          :class="{ 'agent-detail': current.packageFormat === 'agent' }"
          :data-extension="current.id"
        >
          <header class="xd-head-below col">
            <div class="xd-head-top fx between">
              <div class="xd-identity fx flex-1 min0">
                <ExtensionIcon class="extension-emblem" :extension="plugin" />
                <div class="flex-1 min0">
                  <h1 class="xd-page-title">{{ extensionName(plugin) }}</h1>
                  <div class="xd-meta-row fx">
                    <span v-if="multiple" class="ink2">{{
                      t("{count} 个账号，{connected} 个已连接", {
                        count: accounts.length,
                        connected: accounts.filter(connected).length,
                      })
                    }}</span>
                    <span v-else-if="adding" class="ink2">{{
                      t("添加账号")
                    }}</span>
                    <span v-else-if="current.enabling || waiting" class="ink2">
                      {{ t("正在初始化") }}
                      <template v-if="progress?.steps?.length">
                        · {{ progress.current + 1 }} /
                        {{ progress.steps.length }}</template
                      >
                    </span>
                    <span
                      v-else-if="current.packageFormat === 'agent'"
                      class="ink2"
                    >
                      <template v-if="current.publisher"
                        >{{ current.publisher }} ·
                      </template>
                      {{ agentStatus(current) }}
                      <template v-if="current.installedVersion">
                        · {{ current.installedVersion }}</template
                      >
                    </span>
                    <div v-else-if="current.installed" class="xd-switch-wrap">
                      <ToggleSwitch
                        :id="'feature-' + current.id"
                        class="sm"
                        :checked="enabled"
                        :label="t(enabled ? '停用' : '启用')"
                        :disabled="toggleDisabled(current)"
                        @change="toggle(current)"
                      />
                      <button
                        type="button"
                        class="xd-state-text t12 ink2"
                        :disabled="toggleDisabled(current)"
                        @click="toggle(current)"
                      >
                        {{ detailStateLabel(current) }}
                      </button>
                    </div>
                    <span v-else class="ink3">{{ t("未安装") }}</span>
                    <template
                      v-if="
                        workArea &&
                        !multiple &&
                        current.packageFormat !== 'agent'
                      "
                    >
                      <span class="ink3" aria-hidden="true">·</span>
                      <button
                        type="button"
                        class="xd-module-tag"
                        @click="workArea.run()"
                      >
                        <Icon :name="workArea.icon" />
                        <span>{{ t(workArea.label) }}</span>
                      </button>
                    </template>
                  </div>
                </div>
              </div>

              <button
                v-if="(current.enabling || waiting) && !multiple"
                :id="'feature-' + current.id"
                type="button"
                class="btn flex-none"
                @click="toggle(current)"
              >
                {{ t("取消启用") }}
              </button>
              <div v-else class="fx g8 flex-none xd-actions">
                <button
                  v-if="workArea && current.packageFormat === 'agent'"
                  class="btn primary"
                  @click="workArea.run()"
                >
                  <Icon :name="workArea.icon" />{{ t(workArea.label) }}
                </button>
                <ChannelWebButton
                  v-if="!accountList && current.enabled"
                  :id="current.id"
                />
                <InstallProgress
                  v-if="installing"
                  :button-id="
                    plugin.installed ? 'extension-update' : 'extension-install'
                  "
                  :operation="operation"
                  :agent="plugin.packageFormat === 'agent'"
                  @cancel="cancelInstall(plugin.id)"
                />
                <span
                  v-else-if="agentUpdate && agentUpdate.status !== 'available'"
                  id="extension-update-status"
                  class="fx g8 ink2 t12"
                  role="status"
                >
                  <template v-if="agentUpdate.status === 'failed'">
                    {{ t("检查更新失败") }}
                    <button
                      type="button"
                      class="btn"
                      @click="checkAgentUpdate()"
                    >
                      {{ t("重试") }}
                    </button>
                  </template>
                  <template v-else>
                    {{
                      t(
                        agentUpdate.status === "current"
                          ? "已是最新版本"
                          : "正在检查更新…",
                      )
                    }}
                  </template>
                </span>
                <button
                  v-else-if="
                    !plugin.installed || plugin.updateAvailable || agentUpdate
                  "
                  :id="
                    plugin.installed ? 'extension-update' : 'extension-install'
                  "
                  type="button"
                  class="btn"
                  :class="{ 'primary ext-pill-btn': !plugin.installed }"
                  :disabled="(plugin.installed && inUse(plugin)) || busy"
                  @click="installPackage(plugin, plugin.installed)"
                >
                  {{ installLabel(plugin) }}
                </button>
                <IconButton
                  v-if="detailMenu.length"
                  id="extension-menu"
                  aria-haspopup="menu"
                  icon="more"
                  :label="t('更多操作')"
                  @click="openExtensionMenu"
                />
              </div>
            </div>

            <p v-if="!multiple && !current.enabling && lede" class="lede">
              <ExtensionHint :text="lede" />
            </p>

            <section
              v-if="!current.enabling && !installing && result && !recovery"
              id="extension-install-status"
              class="extension-install-status"
              :aria-busy="installing"
            >
              <p role="status" aria-live="polite">{{ result }}</p>
              <button
                v-if="
                  operation?.status === 'failed' &&
                  !current.installed &&
                  current.packageFormat === 'aicat'
                "
                type="button"
                class="btn"
                @click="shell.customInstallOpen = true"
              >
                {{ t("从其他来源安装") }}
              </button>
              <details v-if="operation?.status === 'failed'">
                <summary>{{ t("错误详情") }}</summary>
                <pre>{{ operation.error }}</pre>
              </details>
            </section>
            <component
              v-if="showAccount && recovery"
              :is="recovery"
              :enabled="enabled"
              :disabled="toggleDisabled(current)"
              @retry="set(current, true)"
            />
            <p
              v-else-if="enableErrors[current.id]"
              id="extension-enable-error"
              role="alert"
              class="xd-status sel-text wrap fx g6 t12 error"
            >
              {{ enableErrors[current.id] }}
            </p>
            <p
              v-else-if="
                showAccount &&
                (!accountList ||
                  !enabled ||
                  state.messageChannels[current.id]?.error) &&
                status &&
                current.installed &&
                !installing &&
                !current.enabling
              "
              class="xd-status sel-text wrap fx g6 t12 ink2"
              :id="status.id"
            >
              {{ status.text }}
            </p>
          </header>

          <section
            v-if="plugin.installed && accountList"
            class="extension-panel"
          >
            <div class="fx between">
              <h2 class="account-heading">
                {{
                  t(
                    adding
                      ? "添加账号"
                      : multiple || standby
                        ? "账号"
                        : "当前账号",
                  )
                }}
              </h2>
              <button
                id="add-account"
                type="button"
                class="account-add fx g4"
                :disabled="busy || installing"
                @click="adding = !adding"
              >
                <Icon v-if="!adding" name="plus" />{{
                  t(adding ? "取消" : "添加账号")
                }}
              </button>
            </div>
            <template v-if="!adding">
              <div
                v-for="a in accounts"
                :key="a.id"
                class="account-row fx g8"
                :class="{
                  editing: multiple && current.id === a.id && !a.enabled,
                }"
                :data-account="a.id"
              >
                <span class="account-avatar" aria-hidden="true">{{
                  Array.from(
                    state.messageChannels[a.id]?.username ||
                      state.messageChannels[a.id]?.accountId ||
                      "?",
                  )[0].toUpperCase()
                }}</span>
                <div class="col g4 flex-1 min0">
                  <button class="trunc" @click="openAccount(a)">
                    {{
                      state.messageChannels[a.id]?.username ||
                      state.messageChannels[a.id]?.accountId
                    }}
                  </button>
                  <span
                    class="ink2 t12 trunc"
                    v-if="
                      state.messageChannels[a.id]?.username &&
                      state.messageChannels[a.id]?.accountId &&
                      state.messageChannels[a.id]?.accountId !==
                        state.messageChannels[a.id]?.username
                    "
                    >{{ state.messageChannels[a.id]?.accountId }}</span
                  >
                </div>
                <ChannelWebButton v-if="a.enabled" :id="a.id" />
                <template v-if="multiple">
                  <button
                    v-if="a.enabling"
                    :id="'feature-' + a.id"
                    class="btn"
                    @click="toggle(a)"
                  >
                    {{ t("取消启用") }}
                  </button>
                  <template v-else>
                    <span class="ink2 t12 flex-none">{{
                      a.enabled ? detailStateLabel(a) : t("已停用")
                    }}</span>
                    <ToggleSwitch
                      :id="'feature-' + a.id"
                      class="sm"
                      :checked="a.enabled"
                      :label="t(a.enabled ? '停用' : '启用')"
                      :disabled="toggleDisabled(a)"
                      @change="toggle(a)"
                    />
                  </template>
                </template>
              </div>
            </template>
          </section>
          <ChannelInitialization
            v-if="
              waiting || current.enabling || (current.enabled && loginChannel)
            "
            :progress="waiting || progress"
            :login-channel="loginChannel"
            :messages="current.statusMessages?.[locale]"
          />
          <section
            v-if="showAccount && current.installed && triggerDefaults"
            :key="current.id"
            id="account-triggers"
            class="extension-panel"
          >
            <h2>{{ t("会话默认设置") }}</h2>
            <p class="ink2 t12">
              {{
                t(
                  "会话单独修改的设置优先，其他设置跟随账号。关闭 Agent 仍会接收消息。",
                )
              }}
            </p>
            <RoomPreferences
              v-for="kind in ['direct', 'group']"
              :key="kind"
              :source="triggerDefaults[kind]"
              :direct="kind === 'direct'"
              :title="
                kind === 'direct' ? t('私聊启用 Agent') : t('群聊启用 Agent')
              "
              :prefix="'account-' + kind"
              :saving="savingRules"
              :save="
                (patch, message) =>
                  updateAccountTriggers(current!.id, kind, patch, message)
              "
            />
          </section>
          <section
            v-if="
              showAccount &&
              current.installed &&
              !current.enabling &&
              ui.Settings &&
              !quickSetup(current)
            "
            class="extension-panel"
            id="extension-settings-page"
            :data-extension="current.id"
          >
            <component
              ref="settings"
              v-bind="
                current.pluginId || current.channelId
                  ? { extension: current }
                  : {}
              "
              :is="ui.Settings"
              :key="current.id"
              v-on="
                current.package || current.packageFormat === 'http'
                  ? { saved }
                  : {}
              "
            />
          </section>
          <section
            v-if="current.packageFormat === 'agent' && current.installed"
            class="extension-panel"
          >
            <ACPAccount
              v-if="current.agentHome"
              :key="current.agentHome + current.installedVersion"
              :agent="current"
            />
            <div v-if="current.agentHome" class="row">
              <div class="min0">
                <h2>{{ t("独立主目录") }}</h2>
                <p>
                  {{
                    t(
                      "请在独立主目录中配置 Agent 的工具权限。Room 回复需要 messages_send。",
                    )
                  }}
                </p>
                <p class="sel-text wrap">{{ current.agentHome }}</p>
              </div>
              <button
                class="btn flex-none"
                @click="copy('agent-home', current.agentHome)"
              >
                {{ t("复制路径") }}
              </button>
            </div>
            <AgentDefaultModel
              :key="current.agentHome || current.id"
              :agent="current"
            />
          </section>
          <section v-if="ui.Body" class="extension-panel">
            <component :is="ui.Body" :key="current.id" />
          </section>
          <component
            :is="plugin.installed ? 'dialog' : 'section'"
            ref="information"
            aria-labelledby="extension-info-title"
            v-if="plugin.packageFormat !== 'http'"
            :key="plugin.id"
            id="extension-information"
            class="extension-information sel-text t12 ink2"
          >
            <div class="fx between">
              <h2 id="extension-info-title">{{ t("扩展信息") }}</h2>
              <IconButton
                v-if="plugin.installed"
                icon="x"
                :label="t('关闭')"
                @click="information?.close()"
              />
            </div>
            <dl>
              <dt>{{ t("标识符") }}</dt>
              <dd>
                <code>{{ plugin.id }}</code>
              </dd>
              <dt>{{ t("发布者") }}</dt>
              <dd>{{ plugin.publisher || "aicat" }}</dd>
              <dt>{{ t("来源") }}</dt>
              <dd>
                {{
                  plugin.builtin
                    ? t("内置")
                    : plugin.packageSource === "github"
                      ? "GitHub"
                      : plugin.packageSource === "custom"
                        ? t("自定义")
                        : plugin.packageFormat !== "openclaw"
                          ? "NPM"
                          : "OpenClaw"
                }}
              </dd>
              <dt>{{ t("版本") }}</dt>
              <dd>
                {{
                  plugin.installedVersion ||
                  plugin.version ||
                  (plugin.packageSource === "github"
                    ? t("默认分支")
                    : plugin.packageFormat === "agent"
                      ? "latest"
                      : t("随 aicat 发布"))
                }}
              </dd>
              <template v-if="plugin.package">
                <dt>{{ t("下载来源") }}</dt>
                <dd id="extension-package-source" class="col g4">
                  <span>{{ plugin.packageOrigin || plugin.registry }}</span>
                  <code
                    >{{ plugin.package
                    }}{{ plugin.version ? "@" + plugin.version : "" }}</code
                  >
                </dd>
              </template>
            </dl>
          </component>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.extension-information h2 {
  color: var(--ink);
  font-size: var(--t14);
}
.extension-information dl {
  gap: 12px;
  margin-top: 16px;
}
.extension-information dd {
  color: var(--ink);
  overflow-wrap: anywhere;
}

.account-heading {
  margin: 0;
}
.account-add {
  color: var(--brand-ink);
  font-size: var(--t13);
}
.account-avatar {
  display: grid;
  place-items: center;
  flex: none;
  width: 30px;
  height: 30px;
  border-radius: 50%;
  color: var(--brand-ink);
  background: var(--brand-soft);
  font-weight: 550;
}
.account-row {
  min-height: 54px;
}
.account-row + .account-row {
  border-top: 1px solid var(--line);
}
.account-row.editing button.trunc {
  color: var(--brand-ink);
  font-weight: 550;
}
.account-row button.trunc {
  width: fit-content;
  max-width: 100%;
  text-align: left;
}
</style>
