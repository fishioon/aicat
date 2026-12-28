<script setup lang="ts">
import { computed } from "vue";
import {
  shell,
  popup,
  busy,
  type ExtensionSourceFilter,
} from "../state/desktop";
import { t } from "../i18n";
import { active, agentStatus, extensionList } from "../extensions/groups";
import { extensionName, extensionSummary } from "../extensions";
import type { ExtensionState } from "../generated/mygo";
import { installPackage, isInstalling } from "../state/packages";
import SearchField from "./SearchField.vue";
import IconButton from "./IconButton.vue";
import Icon from "./Icon.vue";
import ExtensionIcon from "./ExtensionIcon.vue";

const emit = defineEmits<{
  choose: [id: string];
  menu: [event: MouseEvent, item: ExtensionState];
}>();
function installFromDirectory(x: ExtensionState) {
  emit("choose", x.id);
  void installPackage(x);
}
const sourceOf = (x: ExtensionState): ExtensionSourceFilter =>
  x.builtin
    ? "builtin"
    : x.packageSource === "custom"
      ? "custom"
      : "recommended";

const sources = {
  all: "全部来源",
  builtin: "内置",
  recommended: "官方推荐",
  custom: "自定义",
} as const;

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

function openSourceFilter(event: MouseEvent) {
  popup(
    event.currentTarget as Element,
    (Object.keys(sources) as ExtensionSourceFilter[]).map((key) => ({
      label: sources[key],
      run: () => (shell.extensionSource = key),
    })),
  );
}

const categories = computed(() => {
  const terms = shell.extensionQuery.toLowerCase().split(/\s+/).filter(Boolean);
  const core: ExtensionState[] = [];
  const agents: ExtensionState[] = [];
  const channel: ExtensionState[] = [];
  for (const x of extensionList.value) {
    if (
      shell.extensionSource !== "all" &&
      sourceOf(x) !== shell.extensionSource
    )
      continue;
    const isAgent = x.packageFormat === "agent";
    const isChannel = x.categories.includes("消息渠道");
    const text = [
      extensionName(x),
      x.id,
      "aicat",
      extensionSummary(x),
      ...x.categories.map((c) => t(c)),
    ]
      .join(" ")
      .toLowerCase();
    if (
      terms.every((term) =>
        term.startsWith("tag:")
          ? (term === "tag:channel" && isChannel) ||
            (term === "tag:agent" && isAgent)
          : text.includes(term),
      )
    )
      (isAgent ? agents : isChannel ? channel : core).push(x);
  }
  return [
    { key: "all", title: t("全部"), items: [...core, ...agents, ...channel] },
    { key: "core", title: t("核心能力"), items: core },
    { key: "agent", title: "Agent", items: agents },
    { key: "channel", title: t("消息渠道"), items: channel },
  ] as const;
});
const directoryGroups = computed(() =>
  categories.value.filter(
    (g) =>
      g.key !== "all" &&
      g.items.length &&
      (shell.extensionCategory === "all" || shell.extensionCategory === g.key),
  ),
);

function resetFilters() {
  shell.extensionQuery = "";
  shell.extensionCategory = "all";
  shell.extensionSource = "all";
}
</script>

<template>
  <div class="ext-dir" id="extensions-directory">
    <header class="ext-dir-head">
      <h1 class="ext-dir-title">{{ t("扩展") }}</h1>
      <div class="ext-dir-toolbar fx g8">
        <SearchField
          id="extension-search"
          v-model="shell.extensionQuery"
          :label="t('在扩展中搜索')"
        />
        <button
          id="extension-source-filter"
          type="button"
          class="btn ext-pill-btn"
          aria-haspopup="menu"
          @click="openSourceFilter"
        >
          <span>{{ t(sources[shell.extensionSource]) }}</span>
          <Icon name="chev" class="ext-chev-down" />
        </button>
        <button
          id="channel-package-add"
          type="button"
          class="btn primary ext-pill-btn"
          aria-haspopup="menu"
          @click="openAddMenu"
        >
          <Icon name="plus" />
          <span>{{ t("添加…") }}</span>
        </button>
      </div>
    </header>

    <div
      class="ext-filter-pills fx g6"
      role="tablist"
      :aria-label="t('扩展分类')"
    >
      <button
        v-for="tab in categories"
        :key="tab.key"
        :id="'extension-cat-' + tab.key"
        type="button"
        class="ext-pill-tab t12 ink2"
        :class="{ active: shell.extensionCategory === tab.key }"
        :aria-selected="shell.extensionCategory === tab.key"
        @click="shell.extensionCategory = tab.key"
      >
        <span>{{ tab.title }}</span>
        <span class="ext-pill-count t11 ink3 num">{{ tab.items.length }}</span>
      </button>
    </div>

    <template v-if="directoryGroups.length">
      <section
        v-for="group in directoryGroups"
        :key="group.key"
        class="ext-dir-section"
        :data-group="group.key"
      >
        <div class="ext-dir-section-head fx g6">
          <h2>{{ group.title }}</h2>
          <span class="t12 ink3 num">{{ group.items.length }}</span>
        </div>
        <div class="ext-dir-grid">
          <div
            v-for="x in group.items"
            :key="x.id"
            :id="'directory-extension-' + x.id"
            class="ext-dir-row fx"
            role="button"
            tabindex="0"
            @click="emit('choose', x.id)"
            @keydown.enter.self="emit('choose', x.id)"
            @keydown.space.self.prevent="emit('choose', x.id)"
          >
            <ExtensionIcon :extension="x" class="ext-dir-icon" />
            <div class="flex-1 min0">
              <div class="ext-dir-name-line fx min0">
                <span class="ext-dir-name trunc">{{ extensionName(x) }}</span>
                <span
                  v-if="x.installed"
                  class="ext-badge t11 ink3 trunc"
                  :title="
                    x.packageFormat === 'agent' ? agentStatus(x) : undefined
                  "
                  :class="{ on: active(x) }"
                >
                  {{
                    x.packageFormat === "agent"
                      ? agentStatus(x)
                      : t(active(x) ? "已启用" : "未开启")
                  }}
                </span>
              </div>
              <p class="t12 ink2 trunc mt2">{{ extensionSummary(x) }}</p>
            </div>
            <div class="fx flex-none" @click.stop>
              <button
                v-if="!x.installed"
                type="button"
                class="btn directory-install"
                :id="'directory-install-' + x.id"
                :disabled="busy || isInstalling(x)"
                :aria-label="t('安装 {name}', { name: extensionName(x) })"
                @click="installFromDirectory(x)"
              >
                {{ t("安装") }}
              </button>
              <IconButton
                v-else
                :id="'directory-menu-' + x.id"
                aria-haspopup="menu"
                icon="more"
                :label="t('更多操作')"
                @click="emit('menu', $event, x)"
              />
            </div>
          </div>
        </div>
      </section>
    </template>
    <div v-else class="ext-dir-empty">
      <p>{{ t("没有匹配的扩展。") }}</p>
      <button type="button" class="btn" @click="resetFilters">
        {{ t("重置筛选") }}
      </button>
    </div>
  </div>
</template>
