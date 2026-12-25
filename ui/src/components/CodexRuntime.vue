<script setup lang="ts">
import { computed, ref, shallowRef, watch } from "vue";
import { host } from "../host";
import {
  busy,
  errorMessage,
  extensionOf,
  navigate,
  run,
  state,
} from "../state/desktop";
import { isInstalling } from "../state/packages";
import { t } from "../i18n";
import type { CodexRuntime } from "../generated/mygo";
import ToggleSwitch from "./ToggleSwitch.vue";

const props = defineProps<{ room?: boolean }>();
const runtime = shallowRef<CodexRuntime>();
const failure = ref("");
const checking = ref(false);
const plugin = computed(() => extensionOf("codex"));
const transfer = computed(() => isInstalling(plugin.value));
async function refresh() {
  checking.value = true;
  failure.value = "";
  try {
    runtime.value = await host.codexRuntime(!props.room);
  } catch (error) {
    failure.value = errorMessage(error);
  } finally {
    checking.value = false;
  }
}
watch(
  [transfer, () => plugin.value?.operation.finishedAt],
  ([pending]) => {
    if (!pending) void refresh();
  },
  { immediate: true },
);
const status = computed(() => {
  const cli = runtime.value;
  if (checking.value) return t("正在检测…");
  if (!cli) return "";
  if (!cli.available)
    return cli.source === "configured"
      ? t("请检查 aicat.yaml 中的 messageExecution.codexBinary。")
      : t("未找到可用的 Codex。可从 npm 安装官方包，仅供 aicat 的 Room 使用。");
  const source = {
    configured: t("自定义路径"),
    system: t("系统安装"),
    managed: t("由 aicat 管理"),
  }[cli.source];
  return source;
});
</script>
<template>
  <template v-if="room">
    <div
      v-if="runtime?.available === false || transfer || failure"
      class="room-drawer-row fx between"
    >
      <span class="t11 ink3">{{
        transfer ? t("正在安装 Codex…") : t("Codex 运行时不可用")
      }}</span>
      <button
        id="room-codex-settings"
        type="button"
        class="btn"
        @click="navigate('extensions', { extension: 'codex' })"
      >
        {{ t("查看扩展") }}
      </button>
    </div>
  </template>
  <div v-else id="codex-runtime" class="row">
    <div class="min0">
      <h2>{{ t("运行环境") }}</h2>
      <p role="status">
        {{ status }}
        <code
          v-if="runtime?.path"
          id="codex-path"
          :title="runtime.path"
          class="trunc sel-text"
          >{{ runtime.path }}</code
        >
      </p>
    </div>
    <button
      id="codex-recheck"
      class="btn"
      :disabled="checking || busy || transfer"
      @click="refresh"
    >
      {{ t("重新检测") }}
    </button>
    <div v-if="runtime?.source === 'managed'" class="wide between">
      <label for="codex-mirror">{{ t("优先使用国内镜像") }}</label>
      <ToggleSwitch
        id="codex-mirror"
        :label="t('优先使用国内镜像')"
        :checked="!!state?.codexMirror"
        :disabled="!!transfer || checking || busy"
        @change="(enabled) => run(() => host.setCodexMirror(enabled))"
      />
    </div>
    <p v-if="failure" class="wide error wrap sel-text" role="alert">
      {{ failure }}
    </p>
  </div>
</template>

<style scoped>
#codex-path {
  display: inline-block;
  max-width: calc(100% - 6px);
  vertical-align: bottom;
  margin-inline-start: 6px;
  font: var(--t12)/1.5 var(--code);
}
</style>
