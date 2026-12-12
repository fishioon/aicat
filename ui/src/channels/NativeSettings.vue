<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { host } from "../host";
import {
  shell,
  currentExtension as extension,
  busy,
  run,
  say,
  navigate,
} from "../state/desktop";
import { t } from "../i18n";
import ChannelField from "./ChannelField.vue";

const id = computed(() => shell.extension);
const fields = computed(() => extension.value?.configFields ?? []);
const groups = computed(() => {
  const folded = fields.value.filter((field) => field.prepared);
  if (!folded.length && extension.value?.automaticSetup)
    return { open: [], folded: fields.value };
  return { open: fields.value.filter((field) => !field.prepared), folded };
});
const disabled = computed(() => !!extension.value?.enabled || busy.value);
const primary = computed(
  () => !extension.value?.ready && !extension.value?.automaticSetup,
);
const values = ref<Record<string, string | boolean>>({});
const error = ref("");
let generation = 0;

async function load() {
  const request = ++generation;
  const current = id.value;
  try {
    const config = await host.readExtensionConfig(current);
    if (request !== generation || current !== id.value) return;
    const settings = config.settings as Record<string, unknown> | undefined;
    const next: Record<string, string | boolean> = {};
    for (const field of fields.value) {
      const value = settings?.[field.key];
      next[field.key] =
        field.type === "secret"
          ? ""
          : field.type === "boolean"
            ? !!value
            : typeof value === "string"
              ? value
              : "";
    }
    values.value = next;
    error.value = "";
  } catch (e) {
    if (request === generation && current === id.value) error.value = String(e);
  }
}

async function save() {
  const current = id.value;
  if (
    await run(() =>
      host.configureMessageChannel(current, {
        accountId: "",
        secret: "",
        values: { ...values.value },
      }),
    )
  ) {
    if (current !== id.value) return;
    for (const field of fields.value)
      if (field.type === "secret") values.value[field.key] = "";
    say(t("渠道配置已保存，可以启用"));
  }
}

watch(
  [id, () => JSON.stringify(fields.value), () => extension.value?.enabled],
  () => void load(),
  {
    immediate: true,
  },
);
</script>
<template>
  <section id="native-channel-settings">
    <p v-if="error" role="alert">{{ error }}</p>
    <form v-if="fields.length" class="form" @submit.prevent="save">
      <ChannelField
        v-for="field in groups.open"
        :key="field.key"
        :field="field"
        v-model="values[field.key]"
        :disabled="disabled"
      />
      <details v-if="groups.folded.length" class="wide">
        <summary>{{ t("高级设置") }}</summary>
        <div class="form">
          <ChannelField
            v-for="field in groups.folded"
            :key="field.key"
            :field="field"
            v-model="values[field.key]"
            :disabled="disabled"
          />
          <div v-if="!groups.open.length" class="acts wide">
            <button class="btn" :class="{ primary }" :disabled="disabled">
              {{ t("保存渠道配置") }}
            </button>
          </div>
        </div>
      </details>
      <div v-if="groups.open.length" class="acts wide">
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
</template>
