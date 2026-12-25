<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import { t } from "../i18n";
import type { Operation } from "../generated/mygo";

const props = defineProps<{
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

const elapsed = computed(() => {
  const operation = props.operation;
  const start = Date.parse(operation?.startedAt ?? "");
  const end =
    operation?.status === "running"
      ? now.value
      : Date.parse(operation?.finishedAt ?? "");
  return Number.isFinite(start) && Number.isFinite(end)
    ? Math.max(0, Math.floor((end - start) / 1000))
    : 0;
});
const phases: Record<string, string> = {
  preparing: "正在准备安装…",
  downloading: "正在下载插件与依赖…",
  verifying: "正在校验插件…",
  activating: "正在完成安装…",
  removing: "正在卸载扩展…",
  cancelling: "正在取消安装…",
};
const phase = computed(() =>
  t(phases[props.operation?.stage ?? ""] ?? phases.preparing),
);
</script>
<template>
  <p v-if="custom">{{ phase }}</p>
  <p v-else role="status" aria-live="polite">{{ phase }}</p>
  <progress :aria-label="phase"></progress>
  <p :class="{ muted: !custom }">
    {{ t("已用 {seconds} 秒", { seconds: elapsed }) }}
    <template v-if="!custom && !agent && operation?.stage === 'downloading'">
      · {{ t("下载受网络影响，最长等待 3 分钟。") }}
    </template>
  </p>
  <button
    v-if="operation?.cancellable"
    :id="custom ? 'custom-install-cancel' : 'extension-install-cancel'"
    type="button"
    class="btn"
    @click="$emit('cancel')"
  >
    {{ t("取消安装") }}
  </button>
</template>
