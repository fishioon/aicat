<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import {
  state,
  shell,
  navigate,
  travel,
  refresh,
  run,
  menu,
  railWidth,
  sidebarMinWidth,
} from "./state/desktop";
import { host } from "./host";
import { t } from "./i18n";
import { clearSelection } from "./state/traffic";
import Icon from "./components/Icon.vue";
import NavIcon from "./components/NavIcon.vue";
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
function resized() {
  viewportWidth.value = window.innerWidth;
}

const settings = computed(
  () => shell.route === "proxy" || shell.route === "general",
);
const hasSidebar = computed(() => true);
const sidebarExpanded = computed(
  () => hasSidebar.value && !shell.sidebarHidden,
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
if (import.meta.env.MODE === "e2e") {
  window.desktop = { navigate, refresh, state: () => state.value };
}
</script>
<template>
  <div
    class="window-controls"
    :class="{ 'sidebar-expanded': sidebarExpanded }"
    :style="layoutStyle"
    id="titlebar"
  >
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
    <span class="grow"></span>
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
  </div>
  <div class="shell" :style="layoutStyle">
    <nav
      class="rail"
      :class="{ merged: !sidebarExpanded }"
      :aria-label="t('模块')"
      id="navigation"
    >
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
        @click="
          shell.customInstallOpen = false;
          navigate('extensions', {
            extension: '',
            extensionCategory: 'all',
            extensionSource: 'all',
          });
        "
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
