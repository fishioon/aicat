<script setup lang="ts">
import { computed, ref, watchEffect } from "vue";
import { ChevronDown } from "@lucide/vue";
import { t } from "../i18n";
import { regexError } from "./regex";

const props = defineProps<{
  fieldKey: string;
  readonly: boolean;
  disabled: boolean;
}>();
const pattern = defineModel<string | boolean>({ required: true });
const matching = defineModel<boolean>("matching", { required: true });
const id = "channel-" + props.fieldKey;
const direct = props.fieldKey === "direct_remark_pattern";
const title = computed(() => t(direct ? "私聊" : "群聊"));
const defaultScope = computed(() => t(direct ? "全部私聊" : "不同步"));
const text = computed(() => String(pattern.value));
const hint = computed(() => {
  if (!matching.value)
    return t(direct ? "同步所有联系人的私聊。" : "停止同步和发送群消息。");
  const prefix = text.value.trim().match(/^\^([\p{L}\p{N}_-]{1,24})(\\\.)?$/u);
  if (prefix)
    return t(
      direct
        ? "联系人备注以「{prefix}」开头时才同步。"
        : "你设置的群备注以「{prefix}」开头时才同步。",
      { prefix: prefix[1] + (prefix[2] ? "." : "") },
    );
  return t(
    direct
      ? "只同步联系人备注匹配正则表达式的私聊。"
      : "只匹配你设置的群备注，不匹配群名称。",
  );
});
const input = ref<HTMLInputElement>();
const error = computed(() =>
  text.value && !text.value.trim()
    ? t("请输入备注正则表达式")
    : regexError(text.value),
);
watchEffect(() => input.value?.setCustomValidity(error.value));
</script>

<template>
  <div class="sync-rule wide min0">
    <div class="fx between g8">
      <div class="min0">
        <strong>{{ title }}</strong>
        <p class="t12 ink2 wrap" :id="id + '-hint'">{{ hint }}</p>
      </div>
      <span v-if="readonly" class="scope">{{
        matching ? t("按备注匹配") : defaultScope
      }}</span>
      <div v-else class="picker fx" :class="{ matching }">
        <select
          v-model="matching"
          :id="id + '-mode'"
          :aria-label="t('{kind}同步范围', { kind: title })"
          :aria-describedby="id + '-hint'"
          :disabled="disabled"
        >
          <option :value="false">{{ defaultScope }}</option>
          <option :value="true">{{ t("按备注匹配") }}</option>
        </select>
        <ChevronDown :size="13" aria-hidden="true" />
      </div>
    </div>
    <template v-if="matching">
      <code v-if="readonly" class="expr sel-text">{{ text }}</code>
      <template v-else>
        <input
          ref="input"
          v-model="pattern"
          class="field code"
          :id="id"
          :disabled="disabled"
          :aria-label="t(direct ? '私聊备注正则' : '群聊备注正则')"
          :aria-describedby="id + (error ? '-error' : '-hint')"
          :aria-invalid="!!error"
          :placeholder="t('请输入备注正则表达式')"
          spellcheck="false"
          autocomplete="off"
          required
        />
        <p v-if="error" :id="id + '-error'" class="t12 error" role="alert">
          {{ error }}
        </p>
      </template>
    </template>
  </div>
</template>

<style scoped>
.sync-rule + .sync-rule {
  border-top: 1px solid var(--line);
  padding-top: 14px;
  margin-top: 2px;
}
strong,
.scope {
  font-weight: 550;
}
p {
  margin-top: 4px;
}
.scope,
.picker {
  flex: none;
}
.picker {
  position: relative;
  color: var(--ink-2);
  border-radius: var(--r2);
}
.picker:hover {
  background: var(--hover);
}
.picker.matching {
  color: var(--brand-ink);
  background: var(--brand-soft);
}
select {
  appearance: none;
  background: transparent;
  border: 0;
  border-radius: inherit;
  padding: 0 26px 0 10px;
  min-height: var(--control-md);
  cursor: pointer;
}
.picker svg {
  pointer-events: none;
  position: absolute;
  right: 8px;
}
.field,
.expr {
  display: block;
  margin-top: 9px;
}
.field {
  width: 100%;
  min-height: var(--control-md);
}
.expr {
  max-width: 100%;
  width: fit-content;
  padding: 3px 8px;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
  background: var(--sunken);
  border-radius: var(--r1);
}
.error {
  color: var(--bad);
}
</style>
