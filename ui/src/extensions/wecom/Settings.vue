<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { host } from "../../host";
import { busy, run, state } from "../../state/desktop";
import { t } from "../../i18n";

const emit = defineEmits<{ saved: [id: string, enable: boolean] }>();
const channel = computed(() => state.value?.messageChannels.wecom);
const accountId = ref("");
const secret = ref("");
const changed = computed(
  () => accountId.value.trim() !== channel.value?.accountId,
);
const requiresSecret = computed(
  () => !channel.value?.configured || changed.value,
);
const dirty = computed(() => changed.value || !!secret.value);
defineExpose({ dirty });
watch(
  () => channel.value?.accountId,
  (v) => (accountId.value = v ?? ""),
  { immediate: true },
);

async function save() {
  if (
    !(await run(() =>
      host.configureMessageChannel("wecom", {
        accountId: accountId.value,
        secret: secret.value,
      }),
    ))
  )
    return;
  secret.value = "";
  emit("saved", "wecom", true);
}
</script>
<template>
  <div id="wecom-settings">
    <p>
      {{
        t(
          "在企业微信创建长连接智能机器人，把机器人详情里的 Bot ID 和 Secret 复制到这里。",
        )
      }}
    </p>
    <form class="form" id="wecom-config" @submit.prevent="save">
      <label for="wecom-bot-id">Bot ID</label>
      <input
        id="wecom-bot-id"
        class="field"
        v-model="accountId"
        :disabled="busy"
        autocomplete="off"
        required
      />
      <label for="wecom-secret">Secret</label>
      <input
        id="wecom-secret"
        class="field"
        v-model="secret"
        :disabled="busy"
        type="password"
        autocomplete="new-password"
        :placeholder="!requiresSecret ? t('留空保留已保存的 Secret') : ''"
        :required="requiresSecret"
      />
      <div v-if="dirty || !channel?.validated" class="acts wide">
        <button
          id="wecom-save"
          class="btn primary"
          :disabled="
            busy || !accountId.trim() || (requiresSecret && !secret.trim())
          "
        >
          {{ t("验证并启用") }}
        </button>
      </div>
    </form>
  </div>
</template>
