<script setup lang="ts">
import { computed, ref } from "vue";
import type { Field } from "../generated/mygo";
import { t, locale } from "../i18n";
import { problem } from "../state/desktop";

const props = defineProps<{
  field: Field;
  disabled: boolean;
  saved: boolean;
}>();
const value = defineModel<string | boolean>();
const id = computed(() => "channel-" + props.field.key);
const hint = computed(() => props.field.hint?.[locale.value]);
const file = ref<HTMLInputElement>();
const port = computed(() => props.field.input === "port");
function validateInput(event: Event) {
  const el = event.target as HTMLInputElement;
  const v = el.value;
  if (props.field.input === "regex") {
    try {
      new RegExp(v.trim());
      el.setCustomValidity(
        v.length > 256 ? t("正则表达式不能超过 256 个字符") : "",
      );
    } catch {
      el.setCustomValidity(t("正则表达式无效，请检查后再保存"));
    }
    return;
  }
  if (!port.value) return;
  el.setCustomValidity(
    v && (!/^\d{1,5}$/.test(v) || +v < 1 || +v > 65535)
      ? t("请输入 1 到 65535 之间的端口")
      : "",
  );
}
async function importFile() {
  const input = file.value!;
  const selected = input.files?.[0];
  if (!selected) return;
  input.value = "";
  if (!selected.size || selected.size > 3072)
    return problem(t("请选择不超过 3 KB 的非空密钥文件"));
  try {
    const bytes = new Uint8Array(await selected.arrayBuffer());
    if (!props.disabled && file.value === input)
      value.value = btoa(String.fromCharCode(...bytes));
    bytes.fill(0);
  } catch (e) {
    problem(e);
  }
}
</script>
<template>
  <label :for="id">{{ field.label || field.key }}</label>
  <input
    v-if="field.type === 'boolean'"
    :id="id"
    type="checkbox"
    v-model="value"
    :disabled="disabled"
  />
  <div v-else class="fx g8 min0">
    <input
      :id="id"
      class="field flex-1 min0"
      :type="field.type === 'secret' ? 'password' : 'text'"
      v-model="value"
      :required="field.required && !saved"
      :disabled="disabled"
      :autocomplete="field.type === 'secret' ? 'new-password' : 'off'"
      :placeholder="
        saved ? t('留空保留已保存的凭据') : (field.placeholder ?? '')
      "
      :aria-describedby="hint ? id + '-hint' : undefined"
      :inputmode="port ? 'numeric' : undefined"
      @input="validateInput"
    />
    <template v-if="field.input === 'base64' && field.type === 'secret'">
      <input ref="file" type="file" hidden @change="importFile" />
      <button
        class="btn"
        type="button"
        :disabled="disabled"
        @click="file?.click()"
      >
        {{ t("导入文件") }}
      </button>
    </template>
  </div>
  <span v-if="hint" class="hint ink2 t12" :id="id + '-hint'">{{ hint }}</span>
</template>
<style scoped>
.hint {
  grid-column: 2;
  margin: -4px 0 6px;
  line-height: 1.5;
}
</style>
