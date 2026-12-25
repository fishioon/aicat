<script setup lang="ts">
import { t } from "../i18n";
import { busy } from "../state/desktop";
defineProps<{ prefix: string; enabled?: boolean; endpoint?: string }>();
const name = defineModel<string>("name", { required: true });
const url = defineModel<string>("url", { required: true });
const username = defineModel<string>("username", { required: true });
const token = defineModel<string>("token", { required: true });
</script>
<template>
  <label :for="prefix + '-name'">{{ t("渠道名称") }}</label>
  <input
    :id="prefix + '-name'"
    class="field"
    v-model="name"
    :disabled="busy"
    :placeholder="t('留空自动使用服务名称')"
    autocomplete="off"
  />
  <template v-if="!enabled">
    <label :for="prefix + '-url'">{{ t("服务地址") }}</label>
    <input
      :id="prefix + '-url'"
      class="field"
      v-model="url"
      :disabled="busy"
      placeholder="http://127.0.0.1:8080"
      autocomplete="off"
      spellcheck="false"
      required
    />
    <label :for="prefix + '-username'">{{ t("登录账号") }}</label>
    <input
      :id="prefix + '-username'"
      class="field"
      v-model="username"
      :disabled="busy"
      :autocomplete="endpoint ? 'username' : 'off'"
      spellcheck="false"
      required
    />
    <label :for="prefix + '-token'">{{ t("密码或 API Key") }}</label>
    <input
      :id="prefix + '-token'"
      class="field"
      v-model="token"
      :disabled="busy"
      type="password"
      autocomplete="new-password"
      :placeholder="
        endpoint && endpoint === url.trim()
          ? t('留空保留原凭据')
          : t('密码或 API Key（可选）')
      "
    />
  </template>
</template>
