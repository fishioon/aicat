<script lang="ts">
import { computed, onMounted, ref, shallowRef } from "vue";
import { host } from "../host";
import {
  busy,
  errorMessage,
  navigate,
  run,
  say,
  state,
} from "../state/desktop";
import { t } from "../i18n";
import type { CodexRuntime } from "../generated/mygo";

// A download belongs to the app and can outlive the settings view.
const runtime = shallowRef<CodexRuntime>();
const transfer = shallowRef<AbortController>();
const failure = ref("");
const checking = ref(false);
let request = 0;

async function refresh(readVersion: boolean) {
  if (transfer.value) return;
  const id = ++request;
  checking.value = true;
  failure.value = "";
  try {
    const result = await host.codexRuntime(readVersion);
    if (id !== request) return;
    runtime.value = result;
    return result;
  } catch (error) {
    if (id === request) failure.value = errorMessage(error);
  } finally {
    if (id === request) checking.value = false;
  }
}

async function install() {
  const previous = runtime.value?.version;
  transfer.value = new AbortController();
  const { signal } = transfer.value;
  failure.value = "";
  try {
    await host.installCodex.with({ signal })(!!state.value?.codexMirror);
  } catch (error) {
    if (!signal.aborted) {
      failure.value = errorMessage(error);
      return;
    }
  } finally {
    transfer.value = undefined;
  }
  const current = await refresh(true);
  if (!current || signal.aborted) return;
  if (!current.available) failure.value = t("安装失败，请重试。");
  else if (!previous) say(t("Codex 已安装"));
  else if (current.version === previous) say(t("已是最新版本"));
  else say(t("Codex 已更新，重启 aicat 后生效"));
}
</script>
<script setup lang="ts">
import ToggleSwitch from "./ToggleSwitch.vue";
const props = defineProps<{ room?: boolean }>();
const missing = computed(() => runtime.value?.available === false);
const canInstall = computed(() => runtime.value?.source === "managed");
const path = computed(() =>
  missing.value && canInstall.value ? "" : runtime.value?.path,
);
const status = computed(() => {
  const cli = runtime.value;
  if (transfer.value)
    return cli?.available ? t("正在检查并更新…") : t("正在安装 Codex…");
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
  return [source, cli.version].join(" ").trim();
});
onMounted(() => refresh(!props.room));
</script>
<template>
  <template v-if="room">
    <div v-if="missing || transfer" class="room-drawer-row fx between">
      <span class="t11 ink3">{{
        transfer ? t("正在安装 Codex…") : t("Codex 运行时不可用")
      }}</span>
      <button
        id="room-codex-settings"
        type="button"
        class="btn"
        @click="navigate('general')"
      >
        {{ t("前往设置") }}
      </button>
    </div>
  </template>
  <div v-else id="codex-runtime" class="row">
    <div>
      <h2>{{ t("Codex 运行时") }}</h2>
      <p role="status" :class="{ waiting: transfer }">
        <i v-if="transfer" class="spin"></i>{{ status }}
      </p>
    </div>
    <div class="ctl">
      <button v-if="transfer" class="btn" @click="transfer.abort()">
        {{ t("取消") }}
      </button>
      <template v-else>
        <button
          id="codex-recheck"
          class="btn"
          :disabled="checking || busy"
          @click="refresh(true)"
        >
          {{ t("重新检测") }}
        </button>
        <button
          v-if="canInstall"
          id="codex-install"
          class="btn"
          :class="{ primary: missing }"
          :disabled="checking || busy"
          @click="install"
        >
          {{ missing ? t("安装 Codex") : t("检查并更新") }}
        </button>
      </template>
    </div>
    <div v-if="path" id="codex-path" class="wide t12 ink2 wrap sel-text">
      {{ path }}
    </div>
    <div v-if="canInstall" class="wide between">
      <div>
        <h2>{{ t("优先使用国内镜像") }}</h2>
        <p>{{ t("先从 npmmirror 下载 Codex，失败后改用 npm 官方源。") }}</p>
      </div>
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
