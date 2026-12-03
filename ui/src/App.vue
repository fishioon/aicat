<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import {
  state,
  shell,
  navigate,
  travel,
  problem,
  refresh,
  run,
  menu,
  toggleSystemProxy,
} from "./state/desktop";
import { host } from "./host";
import { t } from "./i18n";
import { extensionOf } from "./extensions";
import { records, appKey, clearSelection, copy } from "./state/traffic";
import Icon from "./components/Icon.vue";
import NavIcon from "./components/NavIcon.vue";
import Overlays from "./components/Overlays.vue";
import TrafficPage from "./components/TrafficPage.vue";
import SettingsPage from "./components/SettingsPage.vue";
import ExtensionsPage from "./components/ExtensionsPage.vue";
import OverviewPage from "./components/OverviewPage.vue";
import ConnectPage from "./components/ConnectPage.vue";
import MessagesPage from "./components/MessagesPage.vue";
import ProviderPage from "./components/ProviderPage.vue";
import Splitter from "./components/Splitter.vue";

const viewportWidth = ref(window.innerWidth);
const sidebarMax = computed(() =>
  Math.max(224, Math.min(480, viewportWidth.value - 52 - 320)),
);
const sidebarWidth = computed(() =>
  Math.min(shell.sidebarWidth, sidebarMax.value),
);
const layoutStyle = computed(() => ({
  "--sidebar-width": sidebarWidth.value + "px",
}));
function resized() {
  viewportWidth.value = window.innerWidth;
}

const settings = computed(
  () => shell.route === "proxy" || shell.route === "general",
);
const hasSidebar = computed(
  () =>
    settings.value ||
    shell.route === "messages" ||
    shell.route === "traffic" ||
    shell.route === "extensions" ||
    shell.route === "extension-diagnostics",
);
const sidebarLabel = computed(() =>
  t(shell.sidebarHidden ? "展开侧边栏" : "收起侧边栏"),
);
const sidebarId = computed(() =>
  hasSidebar.value
    ? shell.route === "traffic"
      ? "traffic-sidebar"
      : "module-sidebar"
    : undefined,
);
const overview = computed(
  () =>
    shell.route === "overview" ||
    shell.route === "connect" ||
    shell.route === "provider",
);
function appName(key: string) {
  for (const row of records.value.values())
    if (appKey(row) === key) return row.clientApp?.name ?? t("未知应用");
  return key ? key.replace(/^\w+:/, "") : t("未知应用");
}
const crumbs = computed(() => {
  if (shell.route === "extensions" && shell.customInstallOpen)
    return [t("自定义安装")];
  if (shell.route === "messages" && shell.schedulesOpen) return [t("定时规则")];
  if (shell.route === "messages") return [];
  if (overview.value)
    return shell.route === "connect"
      ? [t("接入 Agent")]
      : shell.route === "provider"
        ? [t("接入供应商")]
        : [];
  if (shell.route === "traffic") {
    const parts = [
      shell.app === null ? "" : appName(shell.app),
      shell.host,
      shell.path,
    ].filter(Boolean);
    return parts.length ? [parts.join(" / ")] : [];
  }
  if (shell.route === "extension-diagnostics") {
    return [t(extensionOf(shell.extension)?.name ?? "扩展"), t("诊断")];
  }
  if (settings.value) return [t(shell.route === "proxy" ? "代理" : "通用")];
  const extName = extensionOf(shell.extension)?.name;
  return extName ? [t(extName)] : [];
});
const breadcrumb = computed(() =>
  shell.route === "messages" && !shell.schedulesOpen
    ? shell.roomTitle
    : crumbs.value.join(" › "),
);
const showRoomToolbar = computed(
  () =>
    shell.route === "messages" &&
    !shell.schedulesOpen &&
    Boolean(shell.roomTitle),
);
const roomModeLabel = computed(() => {
  if (shell.roomMode === "proactive") return t("主动模式");
  if (shell.roomMode === "automatic") return t("自动处理");
  if (shell.roomMode === "paused") return t("未自动处理");
  return "";
});
function copyRoomConversation() {
  if (shell.roomConversation)
    void copy("room-conversation", shell.roomConversation);
}

watch(
  () => shell.route,
  () => {
    menu.value = null;
  },
);

function keydown(event: KeyboardEvent) {
  if (event.defaultPrevented || document.querySelector("dialog[open]")) return;
  if (event.key === "Escape") {
    if (menu.value) {
      menu.value = null;
      return;
    }
    if (shell.route === "messages" && shell.roomDrawerOpen) {
      shell.roomDrawerOpen = false;
      return;
    }
    if (
      shell.route === "traffic" &&
      shell.selected &&
      !(event.target instanceof HTMLInputElement) &&
      !document.querySelector("dialog[open]")
    ) {
      const fromRow = !!(event.target as Element)?.closest?.("#rows-viewport");
      clearSelection();
      if (fromRow)
        document.querySelector<HTMLElement>("#rows-viewport")?.focus();
    }
  }
  if (event.metaKey || event.ctrlKey) {
    if (event.key === ",") {
      event.preventDefault();
      navigate("general");
    }
    if (event.key === "[") {
      event.preventDefault();
      travel(-1);
    }
    if (event.key === "]") {
      event.preventDefault();
      travel(1);
    }
    if (event.key.toLowerCase() === "k" && shell.route === "traffic") {
      event.preventDefault();
      const search = document.querySelector<HTMLInputElement>("#search");
      search?.focus();
      search?.select();
    }
  }
}
function focused() {
  void run(() => host.recheckCertificate());
}
onMounted(() => {
  document.addEventListener("keydown", keydown);
  window.addEventListener("focus", focused);
  window.addEventListener("resize", resized);
});
onUnmounted(() => {
  document.removeEventListener("keydown", keydown);
  window.removeEventListener("focus", focused);
  window.removeEventListener("resize", resized);
});
window.desktop = {
  navigate,
  problem,
  refresh,
  toggleSystemProxy,
  state: () => state.value,
};
</script>
<template>
  <header
    class="titlebar"
    :class="{ 'sidebar-expanded': hasSidebar && !shell.sidebarHidden }"
    :style="layoutStyle"
    id="titlebar"
  >
    <div class="titlebar-controls">
      <span class="hist">
        <button
          id="history-back"
          class="icon-btn"
          :aria-label="t('后退')"
          :title="t('后退')"
          :disabled="shell.historyAt <= 0"
          @click="travel(-1)"
        >
          <Icon name="back" />
        </button>
        <button
          id="history-forward"
          class="icon-btn"
          :aria-label="t('前进')"
          :title="t('前进')"
          :disabled="shell.historyAt >= shell.history.length - 1"
          @click="travel(1)"
        >
          <Icon name="chev" />
        </button>
      </span>
      <button
        id="sidebar-toggle"
        class="icon-btn"
        :disabled="!hasSidebar"
        :aria-label="sidebarLabel"
        :title="sidebarLabel"
        :aria-expanded="hasSidebar ? !shell.sidebarHidden : undefined"
        :aria-controls="sidebarId"
        @click="shell.sidebarHidden = !shell.sidebarHidden"
      >
        <Icon name="sidebar" />
      </button>
    </div>
    <div
      v-if="showRoomToolbar"
      class="crumb room-crumb"
      id="breadcrumb"
      :aria-label="t('当前位置') + ' ' + breadcrumb"
    >
      <span class="room-crumb-title" :title="shell.roomTitle">{{
        shell.roomTitle
      }}</span>
      <button
        v-if="shell.roomConversation"
        id="room-conversation-copy"
        type="button"
        class="room-crumb-id"
        :title="t('点击复制会话标识')"
        @click="copyRoomConversation"
      >
        {{ shell.roomConversation }}
      </button>
      <span
        v-if="roomModeLabel"
        class="room-crumb-mode"
        :class="shell.roomMode"
        >{{ roomModeLabel }}</span
      >
    </div>
    <div
      v-else
      class="crumb"
      id="breadcrumb"
      :aria-label="t('当前位置') + (breadcrumb ? ' ' + breadcrumb : '')"
    >
      <template v-for="(part, index) in crumbs" :key="index"
        ><Icon v-if="index" name="chev" /><span>{{ part }}</span></template
      >
    </div>
    <span class="grow"></span>
    <template v-if="showRoomToolbar">
      <label class="search titlebar-search">
        <Icon name="search" />
        <input
          id="room-stream-search"
          class="field"
          v-model="shell.roomSearch"
          :placeholder="t('搜索发送者、ID 或内容')"
          :aria-label="t('搜索发送者、ID 或内容')"
        />
      </label>
      <button
        id="room-drawer-toggle"
        class="icon-btn"
        :class="{ active: shell.roomDrawerOpen }"
        :aria-label="t('会话设置')"
        :title="t('会话设置')"
        :aria-expanded="shell.roomDrawerOpen"
        @click="shell.roomDrawerOpen = !shell.roomDrawerOpen"
      >
        <Icon name="inspector" />
      </button>
    </template>
  </header>
  <div class="shell" :style="layoutStyle">
    <nav class="rail" :aria-label="t('模块')" id="navigation">
      <button
        id="nav-overview"
        :title="t('主页')"
        :aria-label="t('主页')"
        :aria-current="overview ? 'page' : undefined"
        @click="navigate('overview')"
      >
        <NavIcon name="home" />
      </button>
      <button
        id="nav-messages"
        :title="t('消息')"
        :aria-label="t('消息')"
        :aria-current="shell.route === 'messages' ? 'page' : undefined"
        @click="navigate('messages')"
      >
        <NavIcon name="messages" />
      </button>
      <button
        v-if="state?.trafficEnabled"
        id="nav-traffic"
        :title="t('流量')"
        :aria-label="t('流量')"
        :aria-current="shell.route === 'traffic' ? 'page' : undefined"
        @click="navigate('traffic')"
      >
        <NavIcon name="traffic" />
      </button>
      <button
        id="nav-extensions"
        :title="t('扩展')"
        :aria-label="t('扩展')"
        :aria-current="
          shell.route === 'extensions' ||
          shell.route === 'extension-diagnostics'
            ? 'page'
            : undefined
        "
        @click="navigate('extensions')"
      >
        <NavIcon name="extensions" />
      </button>
      <span class="grow"></span>
      <button
        id="nav-settings"
        :title="t('设置')"
        :aria-label="t('设置')"
        :aria-current="settings ? 'page' : undefined"
        @click="navigate('general')"
      >
        <NavIcon name="settings" />
      </button>
    </nav>
    <main
      class="page"
      :class="{ 'sidebar-hidden': shell.sidebarHidden }"
      id="module-page"
      v-if="state"
    >
      <Splitter
        v-if="hasSidebar && !shell.sidebarHidden"
        id="sidebar-split"
        class="sidebar-splitter"
        axis="x"
        unit="px"
        container="#module-page"
        :model-value="sidebarWidth"
        :min="224"
        :max="sidebarMax"
        :label="t('调整侧边栏宽度')"
        @update:model-value="shell.sidebarWidth = $event"
      />
      <MessagesPage v-if="shell.route === 'messages'" />
      <OverviewPage v-if="shell.route === 'overview'" />
      <ConnectPage v-else-if="shell.route === 'connect'" />
      <ProviderPage v-else-if="shell.route === 'provider'" />
      <TrafficPage v-show="shell.route === 'traffic'" />
      <SettingsPage v-if="settings" />
      <ExtensionsPage
        v-if="
          shell.route === 'extensions' ||
          shell.route === 'extension-diagnostics'
        "
      />
    </main>
  </div>
  <Overlays />
</template>
