<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { t } from "../i18n";
import { state, shell, errorMessage } from "../state/desktop";
import {
  cancelInstall,
  installPackage,
  isInstalling,
  pendingSource,
} from "../state/packages";
import InstallProgress from "./InstallProgress.vue";

const emit = defineEmits<{ installed: [id: string] }>();
const source = computed(() => shell.customInstallSource.trim());
const failure = ref("");
const operation = computed(() => state.value?.extensionInstallation);
const installing = computed(() => isInstalling());
watch(
  [() => operation.value?.startedAt, () => operation.value?.status],
  ([, status]) => {
    failure.value = status === "failed" ? operation.value!.error : "";
  },
  { immediate: true },
);
watch(source, () => (failure.value = ""));
async function addSource() {
  if (!source.value || installing.value) return;
  failure.value = "";
  try {
    const id = await installPackage({ source: source.value });
    if (id) {
      shell.customInstallSource = "";
      emit("installed", id);
    }
  } catch (error) {
    failure.value = errorMessage(error);
  }
}
</script>

<template>
  <div class="xd">
    <header class="xd-head-below col">
      <h1 class="xd-page-title">{{ t("自定义安装") }}</h1>
      <p class="lede">
        {{
          t(
            "输入 npm 包名、Git 仓库地址、安装包链接或本地路径。私有仓库使用本机 Git 授权。",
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
            aria-describedby="custom-source-hint"
          />
          <InstallProgress
            v-if="installing"
            button-id="custom-install"
            custom
            :agent="!!pendingSource?.acpPackage"
            :operation="operation"
            @cancel="cancelInstall()"
          />
          <button
            v-else
            class="btn primary"
            id="custom-install"
            :disabled="!source"
          >
            {{ t("安装") }}
          </button>
        </div>
        <p class="wide t12 ink3" id="custom-source-hint">
          {{
            t("例如 @publisher/channel@^1.0.0 或 https://github.com/owner/repo")
          }}
        </p>
        <section
          v-if="!installing && (operation?.status === 'cancelled' || failure)"
          class="wide extension-install-status"
          id="custom-install-status"
          aria-live="polite"
        >
          <p v-if="operation?.status === 'cancelled' && !failure">
            {{ t("安装已取消。") }}
          </p>
          <p v-else-if="failure" role="alert" id="custom-install-error">
            {{ t(failure) }}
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
