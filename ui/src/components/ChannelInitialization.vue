<script setup lang="ts">
import { computed } from "vue";
import { Check } from "@lucide/vue";
import type { Progress } from "../generated/mygo";
import { t } from "../i18n";
import ExtensionHint from "./ExtensionHint.vue";

const props = defineProps<{
  progress?: Progress;
  loginChannel?: string;
  messages?: Record<string, string>;
}>();
const steps = computed(() =>
  props.progress?.steps?.length ? props.progress.steps : [t("正在启用…")],
);
const current = computed(() => props.progress?.current ?? 0);
const translate = (key: string) => props.messages?.[key] ?? t(key);
</script>

<template>
  <section
    id="channel-initialization"
    aria-live="polite"
    :aria-label="t('初始化')"
  >
    <ol>
      <li
        v-for="(step, index) in steps"
        :key="index"
        :class="{ done: index < current }"
        :aria-current="index === current ? 'step' : undefined"
      >
        <span class="marker" aria-hidden="true">
          <Check v-if="index < current" :size="14" :stroke-width="2.5" />
          <template v-else>{{ index + 1 }}</template>
        </span>
        <div class="min0">
          <div class="step-label wrap">{{ translate(step) }}</div>
          <p v-if="index === current && progress?.hint" class="instruction">
            <ExtensionHint
              :text="translate(progress.hint)"
              :url="progress.url"
              :login-channel="loginChannel"
            />
          </p>
        </div>
      </li>
    </ol>
  </section>
</template>

<style scoped>
section {
  margin-top: 22px;
  border-block: 1px solid var(--line-strong);
  padding: 26px 4px;
}
ol {
  list-style: none;
  padding: 0;
  margin: 0;
}
li {
  position: relative;
  display: flex;
  gap: 14px;
  color: var(--ink-3);
}
li:not(:last-child) {
  padding-bottom: 28px;
}
li:not(:last-child)::after {
  position: absolute;
  content: "";
  top: 27px;
  bottom: 3px;
  left: 11.5px;
  width: 1px;
  background: var(--line-strong);
}
li.done::after {
  background: var(--brand);
}
.marker {
  display: grid;
  place-items: center;
  flex: none;
  height: 24px;
  width: 24px;
  border: 1px solid var(--line-strong);
  border-radius: 50%;
  font: 550 var(--t12) var(--num);
}
.done {
  color: var(--ink-2);
}
.done .marker {
  background: var(--brand-soft);
  color: var(--brand-ink);
  border-color: transparent;
}
.step-label {
  font: 480 var(--t14) / 24px var(--ui);
}
[aria-current] .marker {
  background: var(--brand-ink);
  color: var(--surface);
  border-color: transparent;
  box-shadow: 0 0 0 4px var(--brand-soft);
}
[aria-current] .step-label {
  color: var(--ink);
  font-weight: 620;
}
.instruction {
  margin-top: 6px;
  color: var(--ink-2);
  line-height: 1.7;
}
</style>
