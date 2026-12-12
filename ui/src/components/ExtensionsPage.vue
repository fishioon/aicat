<script setup lang="ts">
import MainHeader from "./MainHeader.vue";
import { computed, onUnmounted, reactive, ref, watch } from "vue";
import {
  state,
  shell,
  navigate,
  popup,
  run,
  say,
  modal,
  closeDialog,
  showCertificateRecovery,
  busy,
  confirmDestructive,
  refresh,
  problem,
} from "../state/desktop";
import type {
  ExtensionCategory,
  ExtensionSourceFilter,
} from "../state/desktop";
import { copy } from "../state/traffic";
import { host } from "../host";
import { t } from "../i18n";
import { extensionList, uiOf } from "../extensions";
import type { ExtensionState, Source } from "../generated/mygo";
import SidebarPanel from "./SidebarPanel.vue";
import SidebarItem from "./SidebarItem.vue";
import SidebarGroup from "./SidebarGroup.vue";
import SearchField from "./SearchField.vue";
import ToggleSwitch from "./ToggleSwitch.vue";
import Icon from "./Icon.vue";
import ExtensionIcon from "./ExtensionIcon.vue";

const packageForm = computed({
  get: () => shell.customInstallOpen,
  set: (value: boolean) => {
    shell.customInstallOpen = value;
  },
});
const sourceInfo = ref<Source | null>(null);
const sourceHint = computed(() =>
  sourceInfo.value
    ? ((
        {
          npm: t("NPM 包"),
          github: t("GitHub 仓库"),
          archive: t("安装包地址或路径"),
        } as Record<string, string>
      )[sourceInfo.value.kind] ?? "")
    : t(
        "例如 @publisher/channel、github:owner/repo 或 https://example.com/extension.tgz",
      ),
);
const sourceParseError = ref("");
const sourceError = ref("");
const ignoredSourceOperation = ref("");
const submittingSource = ref(false);
let sourceGeneration = 0;
let active = true;

watch(
  () => shell.customInstallSource,
  async (source, previous) => {
    const previousKind = sourceInfo.value?.kind;
    if (previous !== undefined)
      ignoredSourceOperation.value =
        state.value?.extensionInstallation.startedAt ?? "";
    const generation = ++sourceGeneration;
    sourceInfo.value = null;
    sourceParseError.value = "";
    sourceError.value = "";
    if (!source.trim()) return;
    try {
      const parsed = await host.parseExtensionSource({ source, version: "" });
      if (generation === sourceGeneration) {
        if (previousKind && previousKind !== parsed.kind)
          shell.customInstallVersion = "";
        sourceInfo.value = parsed;
      }
    } catch (error) {
      if (generation === sourceGeneration)
        sourceParseError.value = String(
          error instanceof Error ? error.message : error,
        );
    }
  },
  { immediate: true },
);
watch(
  () => shell.customInstallVersion,
  () => {
    sourceError.value = "";
  },
);

const sourceOperation = computed(() => state.value?.extensionInstallation);
const installingSource = computed(
  () => submittingSource.value || sourceOperation.value?.status === "running",
);
const sourceFailure = computed(() =>
  installingSource.value
    ? ""
    : sourceError.value ||
      (sourceOperation.value?.status === "failed" &&
      sourceOperation.value.startedAt !== ignoredSourceOperation.value
        ? sourceOperation.value.error
        : ""),
);
const sourceFailureText = computed(() => {
  const match = sourceFailure.value.match(/^(.*)（HTTP (\d{3})）$/);
  return match
    ? t("{message}（HTTP {status}）", {
        message: t(match[1]),
        status: match[2],
      })
    : t(sourceFailure.value);
});
const sourceElapsed = computed(() => {
  const started = Date.parse(sourceOperation.value?.startedAt ?? "");
  const end =
    sourceOperation.value?.status === "running"
      ? now.value
      : Date.parse(sourceOperation.value?.finishedAt ?? "");
  return Number.isFinite(started) && Number.isFinite(end)
    ? Math.max(0, Math.floor((end - started) / 1000))
    : 0;
});

async function addSource() {
  if (installingSource.value || !sourceInfo.value) return;
  sourceError.value = "";
  submittingSource.value = true;
  try {
    const id = await host.installExtensionSource({
      source: shell.customInstallSource.trim(),
      version:
        sourceInfo.value.kind === "archive"
          ? ""
          : shell.customInstallVersion.trim(),
    });
    await refresh();
    if (active && shell.route === "extensions" && packageForm.value) choose(id);
    say(t("插件已安装，请配置并验证账号"));
  } catch (e) {
    await refresh();
    if (sourceOperation.value?.status !== "cancelled")
      sourceError.value = e instanceof Error ? e.message : String(e);
  } finally {
    submittingSource.value = false;
    await refresh();
  }
}

async function cancelSource() {
  try {
    await host.cancelExtensionSourceInstallation();
    await refresh();
  } catch (error) {
    problem(error);
  }
}

const sections = reactive({ installed: true });
const current = computed(() =>
  shell.extension
    ? extensionList().find((x) => x.id === shell.extension)
    : undefined,
);
const ui = computed(() => uiOf(current.value?.id ?? ""));
const installedExtensions = computed(() =>
  extensionList().filter((x) => x.installed),
);
const submitting = ref("");
const enabling = ref("");
const enableErrors = reactive<Record<string, string>>({});
const now = ref(Date.now());
const timer = setInterval(() => {
  now.value = Date.now();
}, 1000);
onUnmounted(() => {
  active = false;
  clearInterval(timer);
});

const operation = computed(() => current.value?.operation);
const installing = computed(
  () =>
    operation.value?.status === "running" ||
    submitting.value === current.value?.id,
);
const elapsed = computed(() => {
  const started = Date.parse(operation.value?.startedAt ?? "");
  const end =
    operation.value?.status === "running"
      ? now.value
      : Date.parse(operation.value?.finishedAt ?? "");
  return Number.isFinite(started) && Number.isFinite(end)
    ? Math.max(0, Math.floor((end - started) / 1000))
    : 0;
});
const installationPhase = (stage?: string) =>
  t(
    (
      {
        preparing: "正在准备安装…",
        downloading: "正在下载插件与依赖…",
        verifying: "正在校验插件…",
        activating: "正在完成安装…",
        removing: "正在卸载扩展…",
        cancelling: "正在取消安装…",
      } as Record<string, string>
    )[stage ?? ""] ?? "正在准备安装…",
  );
const phase = computed(() => installationPhase(operation.value?.stage));
const result = computed(() => {
  const op = operation.value;
  if (op?.status === "failed")
    return t(
      op.action === "update"
        ? "更新失败，原版本仍可使用。"
        : op.action === "uninstall"
          ? "卸载未完成，请重试。"
          : "安装失败，请重试。",
    );
  if (op?.status === "cancelled")
    return t(
      op.action === "update" ? "更新已取消，原版本仍可使用。" : "安装已取消。",
    );
  if (op?.status === "completed")
    return t(
      op.action === "uninstall"
        ? "扩展已卸载，配置和数据已保留"
        : op.action === "update"
          ? "插件已更新，请重新验证账号后启用"
          : "插件已安装，请配置并验证账号",
    );
  return "";
});

async function packageAction(
  action: "install" | "update",
  target?: ExtensionState,
) {
  const x = target ?? current.value;
  if (!x) return;
  const xInstalling =
    x.operation?.status === "running" || submitting.value === x.id;
  if (xInstalling) return;
  submitting.value = x.id;
  try {
    await (action === "update"
      ? host.updateExtension(x.id)
      : host.installExtension(x.id));
    await refresh();
    say(
      t(
        action === "update"
          ? "插件已更新，请重新验证账号后启用"
          : "插件已安装，请配置并验证账号",
      ),
    );
  } catch (error) {
    await refresh().catch(() => {});
    const op = state.value?.extensions.find(
      (item) => item.id === x.id,
    )?.operation;
    if (op?.status !== "failed" && op?.status !== "cancelled") problem(error);
  } finally {
    submitting.value = "";
  }
}

const install = () => packageAction("install");
const update = () => packageAction("update");

function installFromDirectory(x: ExtensionState) {
  choose(x.id);
  void packageAction("install", x);
}

async function cancelInstall() {
  if (!current.value) return;
  try {
    await host.cancelExtensionInstallation(current.value.id);
    await refresh();
  } catch (error) {
    problem(error);
  }
}

function uninstall(target?: ExtensionState) {
  const x = target ?? current.value;
  if (!x) return;
  confirmDestructive(
    "卸载扩展",
    "删除扩展安装包，保留配置、凭据和消息数据。",
    async () => {
      if (await run(() => host.uninstallExtension(x.id))) {
        if (current.value?.id === x.id) {
          navigate("extensions", { extension: x.id });
        }
        say(t("扩展已卸载，配置和数据已保留"));
      }
    },
  );
}

const diagnostics = computed(() => shell.route === "extension-diagnostics");
const enabled = computed(() => !!current.value?.enabled);
const status = computed(() => {
  const own = ui.value.status?.();
  if (own) return own;
  return undefined;
});
const workAreas = computed(() => ui.value.workAreas?.() ?? []);

function isChannel(x: ExtensionState) {
  return x.categories.includes("消息渠道");
}

function sourceOf(x: ExtensionState): ExtensionSourceFilter {
  if (x.builtin) return "builtin";
  if (x.packageSource && x.packageSource !== "registry") return "custom";
  return "recommended";
}

function matchesSearchAndSource(x: ExtensionState) {
  if (
    shell.extensionSource !== "all" &&
    sourceOf(x) !== shell.extensionSource
  ) {
    return false;
  }
  const terms = shell.extensionQuery
    .trim()
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean);
  const tags = terms.filter((term) => term.startsWith("tag:"));
  const words = terms.filter((term) => !term.startsWith("tag:"));
  if (!tags.every((tag) => tag === "tag:channel" && isChannel(x))) {
    return false;
  }
  const text = [
    t(x.name),
    x.id,
    "aicat",
    t(x.summary),
    ...x.categories.map((c) => t(c)),
  ]
    .join(" ")
    .toLowerCase();
  return words.every((word) => text.includes(word));
}

const baseMatches = computed(() =>
  extensionList().filter(matchesSearchAndSource),
);
const categoryCounts = computed(() => ({
  all: baseMatches.value.length,
  core: baseMatches.value.filter((x) => !isChannel(x)).length,
  channel: baseMatches.value.filter((x) => isChannel(x)).length,
}));
const matches = computed(() =>
  baseMatches.value.filter((x) => {
    if (shell.extensionCategory === "core") return !isChannel(x);
    if (shell.extensionCategory === "channel") return isChannel(x);
    return true;
  }),
);
const directoryGroups = computed(() =>
  [
    {
      key: "core",
      title: t("核心能力"),
      items: matches.value.filter((x) => !isChannel(x)),
    },
    {
      key: "channel",
      title: t("消息渠道"),
      items: matches.value.filter((x) => isChannel(x)),
    },
  ].filter((g) => g.items.length > 0),
);

const sourceFilterLabel = computed(
  () =>
    (
      ({
        all: t("全部来源"),
        builtin: t("内置"),
        recommended: t("官方推荐"),
        custom: t("自定义"),
      }) as Record<ExtensionSourceFilter, string>
    )[shell.extensionSource],
);

function openSourceFilter(event: MouseEvent) {
  const options: { key: ExtensionSourceFilter; label: string }[] = [
    { key: "all", label: "全部来源" },
    { key: "builtin", label: "内置" },
    { key: "recommended", label: "官方推荐" },
    { key: "custom", label: "自定义" },
  ];
  popup(
    event.currentTarget as Element,
    options.map((item) => ({
      label: item.label,
      run: () => {
        shell.extensionSource = item.key;
      },
    })),
  );
}

function setCategory(cat: ExtensionCategory) {
  shell.extensionCategory = cat;
}

function openDirectory() {
  packageForm.value = false;
  navigate("extensions", { extension: "" });
}

function choose(id: string) {
  packageForm.value = false;
  navigate("extensions", { extension: id });
}

function openCustomInstall() {
  packageForm.value = true;
}

function resetFilters() {
  shell.extensionQuery = "";
  shell.extensionCategory = "all";
  shell.extensionSource = "all";
}

function detailStateLabel(x: ExtensionState) {
  if (!x.installed) return t("未安装");
  if (enabling.value === x.id) return t("正在启用…");
  if (!x.enabled) return t("未开启");
  const channel = state.value?.messageChannels[x.id];
  if (channel) {
    return channel.phase === "connected" ? t("已连接") : t("正在连接");
  }
  return t("已启用");
}

function toggleDisabled(x: ExtensionState) {
  const xInstalling =
    x.operation?.status === "running" || submitting.value === x.id;
  return (
    busy.value ||
    xInstalling ||
    (!x.enabled && !x.ready && x.packageFormat !== "aicat")
  );
}

async function set(x: ExtensionState, on: boolean) {
  enableErrors[x.id] = "";
  if (on) enabling.value = x.id;
  try {
    if (
      !(await run(async () => {
        try {
          await host.setExtensionEnabled(x.id, on);
        } catch (error) {
          enableErrors[x.id] =
            error instanceof Error ? error.message : String(error);
          throw error;
        }
      }))
    )
      return;
  } finally {
    enabling.value = "";
  }
  const done = t(on ? "已启用 {name}" : "已停用 {name}", { name: t(x.name) });
  say(
    x.restart
      ? t("{action}，{restart}", { action: done, restart: t(x.restart) })
      : done,
  );
}

function toggle(target?: ExtensionState) {
  const x = target ?? current.value;
  if (!x) return;
  if (x.enabled) return set(x, false);
  if (!x.needsTrust) return set(x, true);
  if (showCertificateRecovery()) return;
  if (state.value?.certificate.trusted) return set(x, true);
  modal.value = {
    title: "需要先安装证书",
    message: t(
      "启用后，aicat 会解密这个扩展需要的 HTTPS 连接，需要先安装并信任本机根证书。安装后自动启用这个扩展。",
    ),
    actions: [
      { label: "取消", run: closeDialog },
      {
        label: "安装证书",
        tone: "primary",
        run: async () => {
          closeDialog();
          if (await run(() => host.installCertificate())) await set(x, true);
        },
      },
    ],
  };
}

function openExtensionMenu(event: MouseEvent, target?: ExtensionState) {
  const x = target ?? current.value;
  if (!x) return;
  const xui = uiOf(x.id);
  const inDirectory = !current.value || current.value.id !== x.id;
  const xInstalling =
    x.operation?.status === "running" || submitting.value === x.id;
  popup(event.currentTarget as Element, [
    ...(inDirectory
      ? [
          {
            label: "配置与详情",
            run: () => choose(x.id),
          },
        ]
      : []),
    ...(!diagnostics.value && x.installed && xui.Diagnostics
      ? [
          {
            label: "诊断",
            id: "extension-menu-diagnostics",
            run: () => navigate("extension-diagnostics", { extension: x.id }),
          },
        ]
      : []),
    ...(inDirectory && x.installed
      ? [
          {
            label: x.enabled ? "停用" : "启用",
            disabled: toggleDisabled(x),
            run: () => toggle(x),
          },
        ]
      : []),
    ...(x.packagePresent
      ? [
          {
            label: "卸载扩展",
            id: "extension-menu-uninstall",
            disabled: x.enabled || busy.value || xInstalling,
            run: () => uninstall(x),
          },
        ]
      : []),
    ...(xui.menu?.() ?? []),
    {
      label: "复制扩展标识符",
      run: () => copy("extension-id", x.id),
    },
  ]);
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
        :current="!packageForm && !current"
        :label="t('全部扩展')"
        @click="openDirectory"
      >
        <template #icon><Icon name="extensions" /></template>
        <span class="side-count num">{{ extensionList().length }}</span>
      </SidebarItem>
      <SidebarGroup
        button-id="extensions-installed"
        :label="t('已安装')"
        :expanded="sections.installed"
        :count="installedExtensions.length"
        @toggle="sections.installed = !sections.installed"
      >
        <ul class="side-group-list">
          <li v-for="x in installedExtensions" :key="x.id">
            <SidebarItem
              :id="'extension-' + x.id"
              class="xitem"
              :class="{ muted: !x.enabled }"
              :current="!packageForm && current?.id === x.id"
              :label="t(x.name)"
              @click="choose(x.id)"
            >
              <template #icon><ExtensionIcon :name="x.id" /></template>
              <span
                v-if="x.enabled"
                class="ext-status-dot"
                :title="t('已启用')"
              ></span>
            </SidebarItem>
          </li>
        </ul>
      </SidebarGroup>
    </SidebarPanel>

    <section class="main main-col">
      <MainHeader class="mh-borderless">
        <template #leading>
          <nav
            v-if="packageForm || current"
            class="ext-crumb"
            id="breadcrumb"
            :aria-label="t('当前位置')"
          >
            <button
              type="button"
              id="extension-back-directory"
              class="ext-crumb-btn"
              @click="openDirectory"
            >
              {{ t("扩展") }}
            </button>
            <span class="ext-crumb-sep" aria-hidden="true">/</span>
            <template v-if="packageForm">
              <span class="ext-crumb-cur">{{ t("自定义安装") }}</span>
            </template>
            <template v-else-if="current && diagnostics">
              <button
                type="button"
                class="ext-crumb-btn"
                @click="navigate('extensions', { extension: current.id })"
              >
                {{ t(current.name) }}
              </button>
              <span class="ext-crumb-sep" aria-hidden="true">/</span>
              <span class="ext-crumb-cur">{{ t("诊断") }}</span>
            </template>
            <template v-else-if="current">
              <span class="ext-crumb-cur">{{ t(current.name) }}</span>
            </template>
          </nav>
          <span v-else id="breadcrumb" class="sr">{{ t("扩展") }}</span>
        </template>
      </MainHeader>

      <div class="main-scroll">
        <div v-if="packageForm" class="xd">
          <header class="xd-head-below">
            <h1 class="xd-page-title">{{ t("自定义安装") }}</h1>
            <p class="lede">
              {{ t("填写 NPM 包名、公开 GitHub 仓库、下载地址或本地安装包的完整路径（.tgz 或 .tar.gz）。") }}
            </p>
          </header>
          <section class="extension-panel">
            <form
              class="form custom-install-form"
              id="channel-package-form"
              @submit.prevent="addSource"
            >
              <label for="custom-source">{{ t("安装来源") }}</label>
              <div class="acts">
                <input
                  id="custom-source"
                  class="field grow"
                  v-model="shell.customInstallSource"
                  :placeholder="t('包名、仓库地址、下载链接或本地路径')"
                  :disabled="installingSource"
                  autocomplete="off"
                  spellcheck="false"
                  :aria-invalid="!!sourceParseError"
                  aria-describedby="custom-source-hint"
                />
                <button
                  class="btn primary"
                  id="custom-install"
                  :disabled="!sourceInfo || installingSource"
                >
                  {{ t(installingSource ? "安装中…" : "安装") }}
                </button>
              </div>
              <p
                class="wide custom-source-hint"
                id="custom-source-hint"
                aria-live="polite"
              >
                {{ sourceParseError ? t(sourceParseError) : sourceHint }}
              </p>
              <details
                v-if="sourceInfo?.kind !== 'archive'"
                class="wide"
                id="custom-more-options"
              >
                <summary>{{ t("更多选项") }}</summary>
                <div class="form">
                  <label for="custom-version">{{ t("版本") }}</label>
                  <input
                    id="custom-version"
                    class="field"
                    v-model="shell.customInstallVersion"
                    :disabled="installingSource"
                    :placeholder="
                      t(
                        sourceInfo?.kind === 'github'
                          ? '分支、标签或 commit；留空使用默认分支'
                          : '固定版本或标签；留空使用 latest',
                      )
                    "
                    autocomplete="off"
                    spellcheck="false"
                  />
                </div>
              </details>
              <section
                v-if="
                  installingSource ||
                  sourceOperation?.status === 'cancelled' ||
                  sourceFailure
                "
                class="wide extension-install-status"
                id="custom-install-status"
                :aria-busy="installingSource"
                aria-live="polite"
              >
                <template v-if="installingSource">
                  <p>{{ installationPhase(sourceOperation?.stage) }}</p>
                  <progress
                    :aria-label="installationPhase(sourceOperation?.stage)"
                  ></progress>
                  <p>
                    {{ t("已用 {seconds} 秒", { seconds: sourceElapsed }) }}
                  </p>
                  <button
                    v-if="sourceOperation?.cancellable"
                    class="btn"
                    id="custom-install-cancel"
                    type="button"
                    @click="cancelSource"
                  >
                    {{ t("取消安装") }}
                  </button>
                </template>
                <p
                  v-else-if="
                    sourceOperation?.status === 'cancelled' && !sourceFailure
                  "
                >
                  {{ t("安装已取消。") }}
                </p>
                <p v-if="sourceFailure" role="alert" id="custom-install-error">
                  {{ sourceFailureText }}
                </p>
              </section>
              <div class="acts wide">
                <button class="btn" type="button" @click="packageForm = false">
                  {{ t("返回扩展") }}
                </button>
              </div>
            </form>
          </section>
        </div>

        <div v-else-if="!current" class="ext-dir" id="extensions-directory">
          <header class="ext-dir-head">
            <div>
              <h1 class="ext-dir-title">{{ t("扩展") }}</h1>
              <p class="ext-dir-sub">
                {{ t("连接核心能力与消息渠道，扩展你的 aicat 网关") }}
              </p>
            </div>
            <div class="ext-dir-toolbar">
              <SearchField
                id="extension-search"
                v-model="shell.extensionQuery"
                :label="t('在扩展中搜索')"
                :placeholder="t('搜索扩展')"
              />
              <button
                id="extension-source-filter"
                type="button"
                class="btn ext-pill-btn"
                aria-haspopup="menu"
                @click="openSourceFilter"
              >
                <span>{{ sourceFilterLabel }}</span>
                <Icon name="chev" class="ext-chev-down" />
              </button>
              <button
                id="channel-package-add"
                type="button"
                class="btn primary ext-pill-btn"
                @click="openCustomInstall"
              >
                <Icon name="plus" />
                <span>{{ t("添加") }}</span>
              </button>
            </div>
          </header>

          <div
            class="ext-filter-pills"
            role="tablist"
            :aria-label="t('扩展分类')"
          >
            <button
              id="extension-cat-all"
              type="button"
              class="ext-pill-tab"
              :class="{ active: shell.extensionCategory === 'all' }"
              :aria-selected="shell.extensionCategory === 'all'"
              @click="setCategory('all')"
            >
              <span>{{ t("全部") }}</span>
              <span class="ext-pill-count num">{{ categoryCounts.all }}</span>
            </button>
            <button
              id="extension-cat-core"
              type="button"
              class="ext-pill-tab"
              :class="{ active: shell.extensionCategory === 'core' }"
              :aria-selected="shell.extensionCategory === 'core'"
              @click="setCategory('core')"
            >
              <span>{{ t("核心能力") }}</span>
              <span class="ext-pill-count num">{{ categoryCounts.core }}</span>
            </button>
            <button
              id="extension-cat-channel"
              type="button"
              class="ext-pill-tab"
              :class="{ active: shell.extensionCategory === 'channel' }"
              :aria-selected="shell.extensionCategory === 'channel'"
              @click="setCategory('channel')"
            >
              <span>{{ t("消息渠道") }}</span>
              <span class="ext-pill-count num">{{
                categoryCounts.channel
              }}</span>
            </button>
          </div>

          <template v-if="directoryGroups.length">
            <section
              v-for="group in directoryGroups"
              :key="group.key"
              class="ext-dir-section"
              :data-group="group.key"
            >
              <div class="ext-dir-section-head">
                <h2>{{ group.title }}</h2>
                <span class="num">{{ group.items.length }}</span>
              </div>
              <div class="ext-dir-grid">
                <div
                  v-for="x in group.items"
                  :key="x.id"
                  :id="'directory-extension-' + x.id"
                  class="ext-dir-row"
                  role="button"
                  tabindex="0"
                  @click="choose(x.id)"
                  @keydown.enter.self="choose(x.id)"
                >
                  <ExtensionIcon :name="x.id" class="ext-dir-icon" />
                  <div class="ext-dir-info">
                    <div class="ext-dir-name-line">
                      <span class="ext-dir-name">{{ t(x.name) }}</span>
                      <span v-if="x.enabled" class="ext-badge on">{{
                        t("已启用")
                      }}</span>
                      <span v-else-if="x.installed" class="ext-badge">{{
                        t("未开启")
                      }}</span>
                    </div>
                    <p class="ext-dir-desc">{{ t(x.summary) }}</p>
                  </div>
                  <div class="ext-dir-act" @click.stop>
                    <button
                      v-if="!x.installed"
                      :id="'directory-install-' + x.id"
                      type="button"
                      class="icon-btn"
                      :disabled="busy"
                      :aria-label="t('安装')"
                      :title="t('安装')"
                      @click="installFromDirectory(x)"
                    >
                      <Icon name="plus" />
                    </button>
                    <button
                      v-else
                      :id="'directory-menu-' + x.id"
                      type="button"
                      class="icon-btn"
                      aria-haspopup="menu"
                      :aria-label="t('更多操作')"
                      :title="t('更多操作')"
                      @click="openExtensionMenu($event, x)"
                    >
                      <Icon name="more" />
                    </button>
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

        <div
          v-else-if="current"
          class="xd extension-detail"
          :data-extension="current.id"
        >
          <header class="xd-head-below">
            <div class="xd-head-top">
              <div class="xd-identity">
                <ExtensionIcon class="extension-emblem" :name="current.id" />
                <div class="xd-title-wrap">
                  <h1 class="xd-page-title">{{ t(current.name) }}</h1>
                  <div class="xd-meta-row">
                    <div v-if="current.installed" class="xd-switch-wrap">
                      <ToggleSwitch
                        :id="'feature-' + current.id"
                        class="sm"
                        :checked="enabled"
                        :label="t(enabled ? '停用' : '启用')"
                        :disabled="toggleDisabled(current)"
                        @change="toggle()"
                      />
                      <button
                        type="button"
                        class="xd-state-text"
                        :disabled="toggleDisabled(current)"
                        @click="toggle()"
                      >
                        {{ detailStateLabel(current) }}
                      </button>
                    </div>
                    <span v-else class="xd-state-muted">{{ t("未安装") }}</span>
                    <template v-if="enabled && workAreas.length">
                      <span class="xd-sep" aria-hidden="true">·</span>
                      <button
                        v-for="area in workAreas"
                        :key="area.label"
                        type="button"
                        class="xd-module-tag"
                        @click="area.run()"
                      >
                        <Icon :name="area.icon" />
                        <span>{{ t(area.label) }}</span>
                      </button>
                    </template>
                  </div>
                </div>
              </div>

              <div class="xd-head-acts">
                <button
                  v-if="!current.installed"
                  id="extension-install"
                  type="button"
                  class="btn primary ext-pill-btn"
                  :disabled="busy || installing"
                  @click="install"
                >
                  {{
                    installing
                      ? t("安装中…")
                      : operation?.status === "failed" ||
                          operation?.status === "cancelled"
                        ? t("重新安装")
                        : t("安装")
                  }}
                </button>
                <button
                  v-if="current.updateAvailable"
                  id="extension-update"
                  type="button"
                  class="btn"
                  :disabled="enabled || busy || installing"
                  @click="update"
                >
                  {{
                    installing
                      ? t("更新中…")
                      : current.packageSource !== "registry"
                        ? t("检查更新")
                        : t("更新至 {version}", { version: current.version })
                  }}
                </button>
                <button
                  v-if="diagnostics"
                  id="extension-diagnostics-configure"
                  type="button"
                  class="btn"
                  @click="navigate('extensions', { extension: current.id })"
                >
                  {{ t("配置") }}
                </button>
                <button
                  v-if="current.installed || current.packagePresent"
                  id="extension-menu"
                  type="button"
                  class="icon-btn"
                  aria-haspopup="menu"
                  :aria-label="t('更多操作')"
                  :title="t('更多操作')"
                  @click="openExtensionMenu($event, current)"
                >
                  <Icon name="more" />
                </button>
              </div>
            </div>

            <p class="lede">{{ t(current.lede) }}</p>

            <section
              v-if="installing || result"
              id="extension-install-status"
              class="extension-install-status"
              :aria-busy="installing"
            >
              <p role="status" aria-live="polite">
                {{ installing ? phase : result }}
              </p>
              <template v-if="installing">
                <progress :aria-label="phase"></progress>
                <p class="muted">
                  {{ t("已用 {seconds} 秒", { seconds: elapsed }) }}
                  <template v-if="operation?.stage === 'downloading'">
                    · {{ t("下载受网络影响，最长等待 3 分钟。") }}</template
                  >
                </p>
                <button
                  v-if="operation?.cancellable"
                  id="extension-install-cancel"
                  type="button"
                  class="btn"
                  @click="cancelInstall"
                >
                  {{ t("取消安装") }}
                </button>
              </template>
              <button
                v-if="
                  operation?.status === 'failed' &&
                  !current.installed &&
                  current.packageFormat === 'aicat'
                "
                type="button"
                class="btn"
                @click="openCustomInstall"
              >
                {{ t("从其他来源安装") }}
              </button>
              <details v-if="operation?.status === 'failed'">
                <summary>{{ t("错误详情") }}</summary>
                <pre>{{ operation.error }}</pre>
              </details>
            </section>
            <p
              v-if="enableErrors[current.id]"
              id="extension-enable-error"
              role="alert"
              class="xd-status error"
            >
              {{ enableErrors[current.id] }}
            </p>
            <p
              v-if="status && current.installed && !installing"
              class="xd-status"
              :id="status.id"
            >
              <Icon name="info" />{{ status.text }}
            </p>
          </header>

          <section
            v-if="
              current.installed && (diagnostics ? ui.Diagnostics : ui.Settings)
            "
            class="extension-panel"
            :id="
              diagnostics
                ? 'extension-diagnostics-page'
                : 'extension-settings-page'
            "
            :data-extension="current.id"
          >
            <component
              :is="diagnostics ? ui.Diagnostics : ui.Settings"
              :key="current.id + shell.route"
            />
          </section>
          <section v-if="!diagnostics && ui.Body" class="extension-panel">
            <component :is="ui.Body" :key="current.id" />
          </section>
          <details
            v-if="!diagnostics"
            :key="current.id"
            id="extension-information"
            class="extension-information"
          >
            <summary>{{ t("扩展信息") }}</summary>
            <dl>
              <dt>{{ t("标识符") }}</dt>
              <dd>
                <code>{{ current.id }}</code>
              </dd>
              <dt>{{ t("发布者") }}</dt>
              <dd>{{ current.publisher || "aicat" }}</dd>
              <dt>{{ t("来源") }}</dt>
              <dd>
                {{
                  current.builtin
                    ? t("内置")
                    : current.packageFormat === "aicat"
                      ? "NPM"
                      : "OpenClaw"
                }}
              </dd>
              <dt>{{ t("版本") }}</dt>
              <dd>
                {{
                  current.installedVersion ||
                  current.version ||
                  t("随 aicat 发布")
                }}
              </dd>
            </dl>
            <p
              v-if="current.package"
              id="extension-package-source"
              class="xd-meta"
            >
              <span
                >{{ t("下载来源") }}：{{
                  current.packageOrigin || current.registry
                }}</span
              >
              <span
                ><code>{{ current.package }}@{{ current.version }}</code></span
              >
            </p>
          </details>
        </div>
      </div>
    </section>
  </div>
</template>
