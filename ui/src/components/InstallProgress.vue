<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import { t } from "../i18n";
import type { Operation } from "../generated/mygo";
import IconButton from "./IconButton.vue";

const props = defineProps<{
  buttonId?: string;
  operation?: Operation;
  custom?: boolean;
  agent?: boolean;
}>();
defineEmits<{ cancel: [] }>();

const now = ref(Date.now());
const timer = setInterval(() => {
  now.value = Date.now();
}, 1000);
onUnmounted(() => clearInterval(timer));

const running = computed(() =>
  props.operation?.status === "running" ? props.operation : undefined,
);
const phases: Record<string, string> = {
  preparing: "正在准备安装…",
  verifying: "正在校验…",
  activating: "正在完成安装…",
  removing: "正在卸载扩展…",
  cancelling: "正在取消安装…",
};
const phase = computed(() => {
  const stage = running.value?.stage;
  if (stage === "downloading")
    return t(props.agent ? "正在下载 Agent…" : "正在下载插件…");
  return t(phases[stage ?? ""] ?? phases.preparing);
});
const hint = computed(() => {
  const start = Date.parse(running.value?.startedAt ?? "");
  if (!Number.isFinite(start)) return;
  const seconds = Math.max(0, Math.floor((now.value - start) / 1000));
  const elapsed = t("已用 {seconds} 秒", { seconds });
  return running.value?.stage === "downloading"
    ? elapsed + " · " + t("下载受网络影响。")
    : elapsed;
});
</script>

<template>
  <div class="fx g6 flex-none">
    <button
      :id="buttonId"
      type="button"
      class="btn ext-pill-btn install-progress"
      disabled
      :title="hint"
    >
      <span class="spin" aria-hidden="true"></span>
      <span role="status">{{ phase }}</span>
    </button>
    <IconButton
      v-if="running?.cancellable"
      :id="custom ? 'custom-install-cancel' : 'extension-install-cancel'"
      icon="x"
      :label="t('取消安装')"
      @click="$emit('cancel')"
    />
  </div>
</template>

<style scoped>
.install-progress:disabled {
  gap: 6px;
  border-color: transparent;
  background: var(--chrome);
  color: var(--ink-2);
  opacity: 1;
  cursor: default;
}
.spin {
  border-color: currentColor;
  border-right-color: transparent;
}
</style>
