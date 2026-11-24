<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { host } from "../host";
import { shell, state, busy, run, say, navigate } from "../state/desktop";
import { t } from "../i18n";
import ChannelField from "./ChannelField.vue";

const id = computed(() => shell.extension);
const extension = computed(() =>
  state.value?.extensions.find((x) => x.id === id.value),
);
const fields = computed(() => extension.value?.configFields ?? []);
const entered = computed(() => fields.value.filter((field) => !field.prepared));
const prepared = computed(() => fields.value.filter((field) => field.prepared));
const folded = computed(() =>
  extension.value?.automaticSetup && !prepared.value.length
    ? fields.value
    : prepared.value,
);
const open = computed(() =>
  folded.value === fields.value ? [] : entered.value,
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
    error.value = String(e);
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
        v-for="field in open"
        :key="field.key"
        :field="field"
        v-model="values[field.key]"
        :disabled="!!extension?.enabled || busy"
      />
      <details v-if="folded.length" class="wide">
        <summary>{{ t("高级设置") }}</summary>
        <div class="form">
          <ChannelField
            v-for="field in folded"
            :key="field.key"
            :field="field"
            v-model="values[field.key]"
            :disabled="!!extension?.enabled || busy"
          />
          <div v-if="!open.length" class="acts wide">
            <button
              class="btn"
              :class="{
                primary: !extension?.ready && !extension?.automaticSetup,
              }"
              :disabled="extension?.enabled || busy"
            >
              {{ t("保存渠道配置") }}
            </button>
          </div>
        </div>
      </details>
      <div v-if="open.length" class="acts wide">
        <button
          class="btn"
          :class="{ primary: !extension?.ready && !extension?.automaticSetup }"
          :disabled="extension?.enabled || busy"
        >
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
