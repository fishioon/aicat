<script setup lang="ts">
import { computed, reactive, ref } from "vue";
import {
  state,
  currentExtension as current,
  extensionOf,
  shell,
  navigate,
  popup,
  run,
  say,
  modal,
  closeDialog,
  showCertificateRecovery,
  busy,
  errorMessage,
  type MenuEntry,
  confirmDestructive,
} from "../state/desktop";
import { copy } from "../state/traffic";
import { host } from "../host";
import { locale, t } from "../i18n";
import { uiOf } from "../extensions";
import type { ExtensionState } from "../generated/mygo";
import { cancelInstall, installPackage, isInstalling } from "../state/packages";
import MainHeader from "./MainHeader.vue";
import InstallProgress from "./InstallProgress.vue";
import SidebarPanel from "./SidebarPanel.vue";
import SidebarItem from "./SidebarItem.vue";
import SidebarGroup from "./SidebarGroup.vue";
import ExtensionDirectory from "./ExtensionDirectory.vue";
import ExtensionSource from "./ExtensionSource.vue";
import ToggleSwitch from "./ToggleSwitch.vue";
import IconButton from "./IconButton.vue";
import Icon from "./Icon.vue";
import ExtensionIcon from "./ExtensionIcon.vue";

const installedOpen = ref(true);
const ui = computed(() => uiOf(current.value));
const installedExtensions = computed(
  () => state.value?.extensions.filter((x) => x.installed) ?? [],
);
const enabling = ref("");
const enableErrors = reactive<Record<string, string>>({});
const operation = computed(() => current.value?.operation);
const installing = computed(() => current.value && isInstalling(current.value));
const settings = ref<{ dirty?: boolean }>();
const enabled = computed(() => !!current.value?.enabled);
const lede = computed(() => {
  const x = current.value;
  if (!x) return "";
  const guide =
    x.statusMessages?.[locale.value]?.[x.enabled ? "CONNECTED" : "SETUP"];
  return guide || t(x.lede);
});
const status = computed(() => ui.value.status?.());
const workArea = computed(() => ui.value.workArea?.());
const recovery = computed(() => {
  const x = current.value;
  if (!x?.installed || installing.value || enabling.value === x.id) return;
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
  if (installing.value) return t(x.installed ? "更新中…" : "安装中…");
  if (!x.installed)
    return t(
      ["failed", "cancelled"].includes(x.operation.status)
        ? "重新安装"
        : "安装",
    );
  return x.packageSource === "registry"
    ? t("更新至 {version}", { version: x.version })
    : t("检查更新");
}

function uninstall(x: ExtensionState) {
  confirmDestructive(
    "卸载扩展",
    "删除扩展安装包，保留配置、凭据和消息数据。",
    async () => {
      if (await run(() => host.uninstallExtension(x.id))) {
        if (current.value?.id === x.id)
          navigate("extensions", { extension: x.id });
        say(t("扩展已卸载，配置和数据已保留"));
      }
    },
  );
}

function choose(id: string) {
  shell.customInstallOpen = false;
  navigate("extensions", { extension: id });
}

function detailStateLabel(x: ExtensionState) {
  if (enabling.value === x.id) return t("正在启用…");
  if (!x.enabled) return t(x.canEnable ? "未开启" : "待配置");
  const ch = state.value?.messageChannels[x.id];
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
  busy.value ||
  isInstalling(x) ||
  (!x.enabled &&
    (!x.canEnable || (x.id === current.value?.id && !!settings.value?.dirty)));

function saved(id: string, enable = false) {
  enableErrors[id] = "";
  const x = extensionOf(id);
  if (enable && x && !x.enabled && x.canEnable) void set(x, true);
}

async function set(x: ExtensionState, on: boolean) {
  if (busy.value) return;
  enableErrors[x.id] = "";
  if (on) enabling.value = x.id;
  const ok = await run(async () => {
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
  });
  enabling.value = "";
  if (!ok || enableErrors[x.id]) return;
  const done = t(on ? "已启用 {name}" : "已停用 {name}", { name: t(x.name) });
  say(
    x.restart
      ? t("{action}，{restart}", { action: done, restart: t(x.restart) })
      : done,
  );
}

function toggle(x: ExtensionState) {
  if (x.enabled) return set(x, false);
  if (!x.needsTrust || state.value?.certificate.trusted) return set(x, true);
  if (showCertificateRecovery()) return;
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

function openExtensionMenu(event: MouseEvent, x: ExtensionState) {
  const xui = uiOf(x);
  const inDir = current.value?.id !== x.id;
  const entries: MenuEntry[] = [];
  if (inDir) entries.push({ label: "配置与详情", run: () => choose(x.id) });
  if (inDir && x.installed)
    entries.push({
      label: x.enabled ? "停用" : "启用",
      disabled: toggleDisabled(x),
      run: () => toggle(x),
    });
  if (x.packagePresent)
    entries.push({
      label: "卸载扩展",
      id: "extension-menu-uninstall",
      disabled: x.enabled || busy.value || isInstalling(x),
      run: () => uninstall(x),
    });
  entries.push(...(xui.menu?.() ?? []), {
    label: "复制扩展标识符",
    run: () => copy("extension-id", x.id),
  });
  popup(event.currentTarget as Element, entries);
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
        :current="!shell.customInstallOpen && !current"
        :label="t('全部扩展')"
        @click="choose('')"
      >
        <template #icon><Icon name="extensions" /></template>
        <span class="side-count num">{{ state.extensions.length }}</span>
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
              :class="{ muted: !x.enabled }"
              :current="!shell.customInstallOpen && current?.id === x.id"
              :label="t(x.name)"
              @click="choose(x.id)"
            >
              <template #icon><ExtensionIcon :extension="x" /></template>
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
            v-if="shell.customInstallOpen || current"
            class="ext-crumb fx g6"
            id="breadcrumb"
            :aria-label="t('当前位置')"
          >
            <button
              type="button"
              id="extension-back-directory"
              class="ext-crumb-btn"
              @click="choose('')"
            >
              {{ t("扩展") }}
            </button>
            <span class="ink3" aria-hidden="true">/</span>
            <span v-if="shell.customInstallOpen" class="ext-crumb-cur trunc">{{
              t("自定义安装")
            }}</span>
            <span v-else-if="current" class="ext-crumb-cur trunc">{{
              t(current.name)
            }}</span>
          </nav>
          <span v-else id="breadcrumb" class="sr">{{ t("扩展") }}</span>
        </template>
      </MainHeader>

      <div class="main-scroll">
        <ExtensionSource v-if="shell.customInstallOpen" @installed="choose" />
        <ExtensionDirectory
          v-else-if="!current"
          @choose="choose"
          @menu="openExtensionMenu"
        />
        <div
          v-else-if="current"
          class="xd extension-detail"
          :data-extension="current.id"
        >
          <header class="xd-head-below col">
            <div class="xd-head-top fx between">
              <div class="xd-identity fx flex-1 min0">
                <ExtensionIcon class="extension-emblem" :extension="current" />
                <div class="flex-1 min0">
                  <h1 class="xd-page-title">{{ t(current.name) }}</h1>
                  <div class="xd-meta-row fx">
                    <div v-if="current.installed" class="xd-switch-wrap">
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
                    <template v-if="workArea">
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

              <div class="fx g8 flex-none">
                <button
                  v-if="!current.installed || current.updateAvailable"
                  :id="
                    current.installed ? 'extension-update' : 'extension-install'
                  "
                  type="button"
                  class="btn"
                  :class="{ 'primary ext-pill-btn': !current.installed }"
                  :disabled="
                    (current.installed && enabled) || busy || installing
                  "
                  @click="installPackage(current, current.installed)"
                >
                  {{ installLabel(current) }}
                </button>
                <IconButton
                  v-if="current.installed || current.packagePresent"
                  id="extension-menu"
                  aria-haspopup="menu"
                  icon="more"
                  :label="t('更多操作')"
                  @click="openExtensionMenu($event, current)"
                />
              </div>
            </div>

            <p class="lede">{{ lede }}</p>

            <section
              v-if="installing || (result && !recovery)"
              id="extension-install-status"
              class="extension-install-status"
              :aria-busy="installing"
            >
              <InstallProgress
                v-if="installing"
                :operation="operation"
                @cancel="cancelInstall(current.id)"
              />
              <p v-else role="status" aria-live="polite">{{ result }}</p>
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
              v-if="recovery"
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
                status &&
                current.installed &&
                !installing &&
                enabling !== current.id
              "
              class="xd-status sel-text wrap fx g6 t12 ink2"
              :id="status.id"
            >
              <Icon name="info" />{{ status.text }}
            </p>
          </header>

          <section
            v-if="current.installed && ui.Settings"
            class="extension-panel"
            id="extension-settings-page"
            :data-extension="current.id"
          >
            <component
              ref="settings"
              :is="ui.Settings"
              :key="current.id"
              v-on="current.package ? { saved } : {}"
            />
          </section>
          <section v-if="ui.Body" class="extension-panel">
            <component :is="ui.Body" :key="current.id" />
          </section>
          <details
            :key="current.id"
            id="extension-information"
            class="extension-information t12 ink2"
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
                    : current.packageSource === "github"
                      ? "GitHub"
                      : current.packageSource === "custom"
                        ? t("自定义")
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
                  (current.packageSource === "github"
                    ? t("默认分支")
                    : t("随 aicat 发布"))
                }}
              </dd>
            </dl>
            <p
              v-if="current.package"
              id="extension-package-source"
              class="xd-meta t12 ink2"
            >
              <span
                >{{ t("下载来源") }}：{{
                  current.packageOrigin || current.registry
                }}</span
              >
              <span
                ><code
                  >{{ current.package
                  }}{{ current.version ? "@" + current.version : "" }}</code
                ></span
              >
            </p>
          </details>
        </div>
      </div>
    </section>
  </div>
</template>
