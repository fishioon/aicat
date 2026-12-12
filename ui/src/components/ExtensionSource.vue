<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import { state, shell, errorMessage } from "../state/desktop";
import { cancelInstall, installPackage, isInstalling } from "../state/packages";
import InstallProgress from "./InstallProgress.vue";

const emit = defineEmits<{ installed: [id: string] }>();
const kinds: Record<string, string> = {
  npm: "NPM 包",
  github: "GitHub 仓库",
  archive: "安装包地址或路径",
};
const kind = ref("");
let previousKind = "";
const parseError = ref("");
const failure = ref("");
const operation = computed(() => state.value?.extensionInstallation);
const installing = computed(() => isInstalling());
const hint = computed(() =>
  t(
    parseError.value ||
      kinds[kind.value] ||
      "例如 @publisher/channel、github:owner/repo 或 https://example.com/extension.tgz",
  ),
);

watch(
  () => shell.customInstallSource,
  async (source, _, onCleanup) => {
    let stale = false;
    onCleanup(() => (stale = true));
    kind.value = parseError.value = "";
    if (!source.trim()) return;
    try {
      const parsed = await host.parseExtensionSource({ source, version: "" });
      if (stale) return;
      if (previousKind && previousKind !== parsed.kind)
        shell.customInstallVersion = "";
      previousKind = kind.value = parsed.kind;
    } catch (error) {
      if (!stale) parseError.value = errorMessage(error);
    }
  },
  { immediate: true },
);
watch(
  [() => operation.value?.startedAt, () => operation.value?.status],
  ([, status]) => {
    failure.value = status === "failed" ? operation.value!.error : "";
  },
  { immediate: true },
);
watch(
  [() => shell.customInstallSource, () => shell.customInstallVersion],
  () => (failure.value = ""),
);
const failureText = computed(() => {
  const match = failure.value.match(/^(.*)（HTTP (\d{3})）$/);
  return match
    ? t("{message}（HTTP {status}）", {
        message: t(match[1]),
        status: match[2],
      })
    : t(failure.value);
});
async function addSource() {
  if (!kind.value) return;
  failure.value = "";
  try {
    const id = await installPackage({
      source: shell.customInstallSource.trim(),
      version:
        kind.value === "archive" ? "" : shell.customInstallVersion.trim(),
    });
    if (id) emit("installed", id);
  } catch (error) {
    failure.value = errorMessage(error);
  }
}
</script>

<template>
  <div class="xd">
    <header class="xd-head-below">
      <h1 class="xd-page-title">{{ t("自定义安装") }}</h1>
      <p class="lede">
        {{
          t(
            "填写 NPM 包名、公开 GitHub 仓库、下载地址或本地安装包的完整路径（.tgz 或 .tar.gz）。",
          )
        }}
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
            :disabled="installing"
            autocomplete="off"
            spellcheck="false"
            :aria-invalid="!!parseError"
            aria-describedby="custom-source-hint"
          />
          <button
            class="btn primary"
            id="custom-install"
            :disabled="!kind || installing"
          >
            {{ t(installing ? "安装中…" : "安装") }}
          </button>
        </div>
        <p
          class="wide custom-source-hint"
          id="custom-source-hint"
          aria-live="polite"
        >
          {{ hint }}
        </p>
        <details
          v-if="kind !== 'archive'"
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
              :disabled="installing"
              :placeholder="
                t(
                  kind === 'github'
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
          v-if="installing || operation?.status === 'cancelled' || failure"
          class="wide extension-install-status"
          id="custom-install-status"
          :aria-busy="installing"
          aria-live="polite"
        >
          <InstallProgress
            v-if="installing"
            custom
            :operation="operation"
            @cancel="cancelInstall()"
          />
          <p v-else-if="operation?.status === 'cancelled' && !failure">
            {{ t("安装已取消。") }}
          </p>
          <p v-else-if="failure" role="alert" id="custom-install-error">
            {{ failureText }}
          </p>
        </section>
        <div class="acts wide">
          <button
            class="btn"
            type="button"
            @click="shell.customInstallOpen = false"
          >
            {{ t("返回扩展") }}
          </button>
        </div>
      </form>
    </section>
  </div>
</template>
