<script setup lang="ts">
import type { Field } from "../generated/mygo";
import { t } from "../i18n";

defineProps<{ field: Field; disabled: boolean }>();
const value = defineModel<string | boolean>();
</script>
<template>
  <label :for="`channel-${field.key}`">{{ field.label || field.key }}</label>
  <input
    v-if="field.type === 'boolean'"
    :id="`channel-${field.key}`"
    type="checkbox"
    v-model="value"
    :disabled="disabled"
  />
  <input
    v-else
    :id="`channel-${field.key}`"
    class="field"
    :type="field.type === 'secret' ? 'password' : 'text'"
    v-model="value"
    :required="field.required && field.type !== 'secret' && !field.prepared"
    :disabled="disabled"
    :autocomplete="field.type === 'secret' ? 'new-password' : 'off'"
    :placeholder="
      field.type === 'secret'
        ? t('留空保留已保存的凭据')
        : field.prepared
          ? t('启用时自动获取')
          : ''
    "
  />
</template>
