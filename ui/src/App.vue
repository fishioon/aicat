<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import {
  state,
  shell,
  settingsSections,
  navigate,
  travel,
  refresh,
  run,
  menu,
  isWindows,
  railWidth,
  sidebarMinWidth,
} from "./state/desktop";
import { host } from "./host";
import { t } from "./i18n";
import { clearSelection } from "./state/traffic";
import { roomsNeedingModel } from "./state/room-models";
import IconButton from "./components/IconButton.vue";
import BrandMark from "./components/BrandMark.vue";
import SidebarToggle from "./components/SidebarToggle.vue";
import Icon from "./components/Icon.vue";
import Overlays from "./components/Overlays.vue";
import TrafficPage from "./components/TrafficPage.vue";
import SettingsPage from "./components/SettingsPage.vue";
import ExtensionsPage from "./components/ExtensionsPage.vue";
import HomeSidebar from "./components/HomeSidebar.vue";
import OverviewPage from "./components/OverviewPage.vue";
import ConnectPage from "./components/ConnectPage.vue";
import MessagesPage from "./components/MessagesPage.vue";
import ProviderPage from "./components/ProviderPage.vue";
import Splitter from "./components/Splitter.vue";

const viewportWidth = ref(window.innerWidth);
const sidebarMax = computed(() =>
  Math.max(
    sidebarMinWidth,
    Math.min(520, viewportWidth.value - railWidth - 320),
  ),
);
const sidebarWidth = computed(() =>
  Math.min(shell.sidebarWidth, sidebarMax.value),
);
const layoutStyle = computed(() => ({
  "--rail-width": railWidth + "px",
  "--sidebar-width": sidebarWidth.value + "px",
}));
const resized = () => (viewportWidth.value = window.innerWidth);
const focused = () => void run(() => host.recheckCertificate());

const settings = computed(() =>
  settingsSections.find(({ route }) => route === shell.route),
);
const sidebarExpanded = computed(() => !shell.sidebarHidden);
const overview = computed(() =>
  ["overview", "connect", "provider"].includes(shell.route),
);
const isExtensions = computed(() => shell.route === "extensions");

const messagesLabel = computed(() =>
  roomsNeedingModel.value.length
    ? t("消息 · {n} 个会话需要配置模型", { n: roomsNeedingModel.value.length })
    : t("消息"),
);
function openMessages() {
  const first = roomsNeedingModel.value[0];
  if (!first) return navigate("messages");
  if (shell.room !== first.id) shell.roomDrawerOpen = false;
  navigate("messages", { room: first.id, schedulesOpen: false });
}

const navItems = computed(() => [
  {
    id: "nav-overview",
    label: t("主页"),
    icon: "home" as const,
    active: overview.value,
    run: () => navigate("overview"),
  },
  {
    id: "nav-messages",
    label: messagesLabel.value,
    warning: roomsNeedingModel.value.length > 0,
    icon: "messages" as const,
    active: shell.route === "messages",
    run: openMessages,
  },
  ...(state.value?.trafficEnabled
    ? [
        {
          id: "nav-traffic",
          label: t("流量"),
          icon: "traffic" as const,
          active: shell.route === "traffic",
          run: () => navigate("traffic"),
        },
      ]
    : []),
  {
    id: "nav-extensions",
    label: t("扩展"),
    icon: "extensions" as const,
    active: isExtensions.value,
    run: () => {
      shell.customInstallOpen = false;
      shell.httpChannelAddOpen = false;
      navigate("extensions", {
        extension: "",
        extensionCategory: "all",
        extensionSource: "all",
      });
    },
  },
]);

watch(
  () => shell.route,
  () => (menu.value = null),
);

function keydown(event: KeyboardEvent) {
  if (event.defaultPrevented || document.querySelector("dialog[open]")) return;
  if (event.key === "Escape") {
    if (menu.value) return void (menu.value = null);
    if (shell.route === "messages" && shell.roomDrawerOpen)
      return void (shell.roomDrawerOpen = false);
    if (
      shell.route === "traffic" &&
      shell.selected &&
      !(event.target instanceof HTMLInputElement)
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
    } else if (event.key === "[" || event.key === "]") {
      event.preventDefault();
      travel(event.key === "[" ? -1 : 1);
    } else if (event.key.toLowerCase() === "k" && shell.route === "traffic") {
      event.preventDefault();
      const search = document.querySelector<HTMLInputElement>("#search");
      search?.focus();
      search?.select();
    }
  }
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
if (import.meta.env.MODE === "e2e")
  window.desktop = { navigate, refresh, state: () => state.value };
</script>
<template>
  <div
    class="window-controls"
    :class="{ 'sidebar-expanded': sidebarExpanded }"
    :style="layoutStyle"
    id="titlebar"
  >
    <span v-if="isWindows" class="window-brand"><BrandMark /> AiCat</span>
    <SidebarToggle v-if="!isWindows || !sidebarExpanded" />
    <span class="grow"></span>
    <span class="hist">
      <IconButton
        id="history-back"
        icon="back"
        :label="t('后退')"
        :disabled="shell.historyAt <= 0"
        @click="travel(-1)"
      />
      <IconButton
        id="history-forward"
        icon="chev"
        :label="t('前进')"
        :disabled="shell.historyAt >= shell.history.length - 1"
        @click="travel(1)"
      />
    </span>
  </div>
  <div class="shell" :style="layoutStyle">
    <nav
      class="rail"
      :class="{ merged: !sidebarExpanded }"
      :aria-label="t('模块')"
      id="navigation"
    >
      <button
        v-for="item in navItems"
        :key="item.id"
        :id="item.id"
        :title="item.label"
        :aria-label="item.label"
        :aria-current="item.active ? 'page' : undefined"
        @click="item.run"
      >
        <Icon :name="item.icon" />
        <span
          v-if="'warning' in item && item.warning"
          class="model-warning-badge"
          aria-hidden="true"
          >!</span
        >
      </button>
      <span class="grow"></span>
      <button
        id="nav-settings"
        :title="t('设置')"
        :aria-label="t('设置')"
        :aria-current="settings ? 'page' : undefined"
        @click="navigate('general')"
      >
        <Icon name="settings" />
      </button>
    </nav>
    <main
      class="page"
      :class="{ 'sidebar-hidden': !sidebarExpanded }"
      id="module-page"
      v-if="state"
    >
      <Splitter
        v-if="sidebarExpanded"
        id="sidebar-split"
        class="sidebar-splitter"
        axis="x"
        unit="px"
        container="#module-page"
        :model-value="sidebarWidth"
        :min="sidebarMinWidth"
        :max="sidebarMax"
        :label="t('调整侧边栏宽度')"
        @update:model-value="shell.sidebarWidth = $event"
      />
      <MessagesPage v-if="shell.route === 'messages'" />
      <div v-if="overview" class="split">
        <HomeSidebar />
        <OverviewPage v-if="shell.route === 'overview'" />
        <ConnectPage v-else-if="shell.route === 'connect'" />
        <ProviderPage v-else-if="shell.route === 'provider'" />
      </div>
      <TrafficPage v-show="shell.route === 'traffic'" />
      <SettingsPage v-if="settings" :title="t(settings.label)" />
      <ExtensionsPage v-if="isExtensions" />
    </main>
  </div>
  <Overlays />
</template>
