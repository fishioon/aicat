<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { host } from "../host";
import {
  busy,
  run,
  say,
  shell,
  state,
  navigate,
  currentExtension as extension,
} from "../state/desktop";
import { t } from "../i18n";
import ChannelField from "./ChannelField.vue";

const id = computed(() => shell.extension);
const native = computed(() => extension.value?.packageFormat === "aicat");
const channel = computed(() => state.value?.messageChannels[id.value]);
const enabled = computed(() => !!extension.value?.enabled);
const disabled = computed(() => enabled.value || busy.value);

const accountId = ref("");
const secret = ref("");
const requiresSecret = computed(
  () =>
    !channel.value?.configured ||
    accountId.value.trim() !== channel.value?.accountId,
);
watch(
  () => channel.value?.accountId,
  (v) => (accountId.value = v ?? ""),
  { immediate: true },
);

const fields = computed(() => extension.value?.configFields ?? []);
const entered = computed(() => fields.value.filter((f) => !f.prepared));
const prepared = computed(() => fields.value.filter((f) => f.prepared));
const primary = computed(
  () => !extension.value?.ready && !extension.value?.automaticSetup,
);
const values = ref<Record<string, string | boolean>>({});
const error = ref("");
let generation = 0;

async function load() {
  if (!native.value) return;
  const request = ++generation;
  const current = id.value;
  try {
    const config = await host.readExtensionConfig(current);
    if (request !== generation || current !== id.value) return;
    const settings = config.settings as Record<string, unknown> | undefined;
    const next: Record<string, string | boolean> = {};
    for (const f of fields.value) {
      const v = settings?.[f.key];
      next[f.key] =
        f.type === "secret"
          ? ""
          : f.type === "boolean"
            ? !!v
            : typeof v === "string"
              ? v
              : "";
    }
    values.value = next;
    error.value = "";
  } catch (e) {
    if (request === generation && current === id.value) error.value = String(e);
  }
}

watch(
  [id, native, () => JSON.stringify(fields.value), enabled],
  () => void load(),
  { immediate: true },
);

async function save() {
  const current = id.value;
  const payload = native.value
    ? { accountId: "", secret: "", values: { ...values.value } }
    : { accountId: accountId.value, secret: secret.value };
  if (!(await run(() => host.configureMessageChannel(current, payload))))
    return;
  if (native.value) {
    if (current !== id.value) return;
    for (const f of fields.value)
      if (f.type === "secret") values.value[f.key] = "";
    say(t("渠道配置已保存，可以启用"));
  } else {
    secret.value = "";
    say(t("鉴权验证通过，可以启用插件"));
  }
}
</script>
<template>
  <section v-if="native" id="native-channel-settings">
    <p v-if="error" role="alert">{{ error }}</p>
    <form v-if="fields.length" class="form" @submit.prevent="save">
      <ChannelField
        v-for="field in entered"
        :key="field.key"
        :field="field"
        v-model="values[field.key]"
        :disabled="disabled"
      />
      <details v-if="prepared.length" class="wide">
        <summary>{{ t("高级设置") }}</summary>
        <div class="form">
          <ChannelField
            v-for="field in prepared"
            :key="field.key"
            :field="field"
            v-model="values[field.key]"
            :disabled="disabled"
          />
        </div>
      </details>
      <div class="acts wide">
        <button class="btn" :class="{ primary }" :disabled="disabled">
          {{ t("保存渠道配置") }}
        </button>
      </div>
    </form>
    <p v-else>{{ t("此渠道无需填写账号配置。") }}</p>
    <p>{{ t("消息处理、model 和 Room prompt 在对应会话中设置。") }}</p>
    <button class="btn" type="button" @click="navigate('messages')">
      {{ t("打开消息") }}
    </button>
  </section>
  <div v-else id="wecom-settings">
    <h2>{{ t("配置机器人") }}</h2>
    <p>
      {{
        t(
          "在企业微信创建使用长连接的智能机器人，将 Bot ID 和 Secret 填入下方。保存并通过鉴权验证后，在本页启用扩展。",
        )
      }}
    </p>
    <form class="form" id="wecom-config" @submit.prevent="save">
      <label for="wecom-bot-id">Bot ID</label>
      <input
        id="wecom-bot-id"
        class="field"
        v-model="accountId"
        :disabled="disabled"
        autocomplete="off"
        required
      />
      <label for="wecom-secret">Secret</label>
      <input
        id="wecom-secret"
        class="field"
        v-model="secret"
        :disabled="disabled"
        type="password"
        autocomplete="new-password"
        :placeholder="!requiresSecret ? t('留空保留已保存的 Secret') : ''"
        :required="requiresSecret"
      />
      <div class="acts wide">
        <button
          id="wecom-save"
          class="btn"
          :class="{ primary: !enabled && (requiresSecret || !!secret) }"
          :disabled="
            disabled || !accountId.trim() || (requiresSecret && !secret.trim())
          "
        >
          {{ t("保存并验证账号") }}
        </button>
      </div>
    </form>
    <p v-if="enabled">
      {{ t("修改账号前请先停用扩展。停用保留账号和消息日志。") }}
    </p>
    <p>{{ t("消息处理、model 和 Room prompt 在对应会话中设置。") }}</p>
    <button class="btn" type="button" @click="navigate('messages')">
      {{ t("打开消息") }}
    </button>
  </div>
</template>
