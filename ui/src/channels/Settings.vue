<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { isConnectionField, useChannelRegistration } from "./registration";
import { host } from "../host";
import { busy, say, state } from "../state/desktop";
import { locale, t } from "../i18n";
import type { ExtensionState, Field } from "../generated/mygo";
import ChannelInitialization from "../components/ChannelInitialization.vue";
import ChannelField from "./ChannelField.vue";
import { Lock } from "@lucide/vue";

const emit = defineEmits<{ saved: [id: string] }>();
const props = defineProps<{
  extension: ExtensionState;
}>();
const id = props.extension.id;
const channel = computed(() => state.value?.messageChannels[id]);
const adding = props.extension.packageSource !== "managed";
const fields = computed(() => {
  const all = props.extension.configFields ?? [];
  return adding ? all.filter(isConnectionField) : all;
});
const required = computed(() =>
  props.extension.enabled ? [] : fields.value.filter((f) => f.required),
);
const optional = computed(() =>
  fields.value.filter((f) => !f.required && !f.section),
);
const sections = computed(() => {
  const grouped = new Map<string, Field[]>();
  for (const field of fields.value) {
    if (!field.section || field.required) continue;
    if (!grouped.has(field.section)) grouped.set(field.section, []);
    grouped.get(field.section)!.push(field);
  }
  return grouped;
});
type Values = Record<string, string | boolean>;
const initial = ref<Values>({});
const values = ref<Values>({});
const addressChanged = computed(() =>
  fields.value.some(
    (f) => f.input === "url" && values.value[f.key] !== initial.value[f.key],
  ),
);
const saved = (key: string) =>
  !addressChanged.value && !!channel.value?.savedSecrets?.includes(key);
const ready = ref(false);
const error = ref("");
const advanced = ref<HTMLDetailsElement>();
const dirty = computed(() =>
  fields.value.some((f) => values.value[f.key] !== initial.value[f.key]),
);
defineExpose({ dirty });

watch(
  () => JSON.stringify(fields.value),
  async (_, __, onCleanup) => {
    let cancelled = false;
    onCleanup(() => {
      cancelled = true;
    });
    ready.value = false;
    error.value = "";
    try {
      const config = adding ? undefined : await host.readExtensionConfig(id);
      if (cancelled) return;
      const settings = config?.settings as Record<string, unknown> | undefined;
      const next: Values = {};
      for (const f of fields.value) {
        const v = settings?.[f.key] ?? f.defaultValue;
        next[f.key] =
          f.type === "boolean"
            ? v === true || v === "true"
            : f.type !== "secret" && typeof v === "string"
              ? v
              : "";
      }
      initial.value = next;
      values.value = { ...next };
      ready.value = true;
    } catch (e) {
      if (!cancelled) error.value = String(e);
    }
  },
  { immediate: true },
);

const { register, login, cancel: cancelLogin } = useChannelRegistration();
function discard() {
  cancelLogin();
  values.value = { ...initial.value };
}

function save() {
  const patch = Object.fromEntries(
    fields.value
      .filter(
        (f) =>
          values.value[f.key] !== initial.value[f.key] ||
          (f.required && f.type === "boolean"),
      )
      .map((f) => [f.key, values.value[f.key]]),
  );
  return register(
    () => host.configureMessageChannel(id, { values: patch }),
    (result) => {
      for (const f of fields.value)
        if (f.type === "secret") values.value[f.key] = "";
      initial.value = { ...values.value };
      emit("saved", result.id);
      if (!result.existing)
        say(t(adding ? "账号已添加，可以启用" : "账号设置已保存"));
    },
  );
}
</script>
<template>
  <section id="native-channel-settings" :aria-busy="!ready && !error">
    <p v-if="!ready && !error" class="ink2 t12">{{ t("加载中…") }}</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <form v-if="ready" class="form" @input="cancelLogin" @submit.prevent="save">
      <h2 v-if="required.length" class="wide">{{ t("连接设置") }}</h2>
      <ChannelField
        v-for="field in required"
        :key="field.key"
        :field="field"
        v-model="values[field.key]"
        :saved="saved(field.key)"
        :disabled="busy"
      />
      <details
        ref="advanced"
        @invalid.capture="advanced && (advanced.open = true)"
        v-if="sections.size || (optional.length && !extension.enabled)"
        class="wide"
      >
        <summary>{{ t("高级设置") }}</summary>
        <div class="form">
          <span v-if="extension.enabled" class="wide fx g6 t12 ink2">
            <Lock :size="13" aria-hidden="true" />{{ t("停用后可编辑") }}
          </span>
          <template v-for="[title, section] in sections" :key="title">
            <h2 class="wide">{{ t(title) }}</h2>
            <ChannelField
              v-for="field in section"
              :key="field.key"
              :field="field"
              v-model="values[field.key]"
              :saved="saved(field.key)"
              :disabled="busy || extension.enabled"
            />
          </template>
          <template v-if="!extension.enabled">
            <ChannelField
              v-for="field in optional"
              :key="field.key"
              :field="field"
              v-model="values[field.key]"
              :saved="saved(field.key)"
              :disabled="busy"
            />
          </template>
        </div>
      </details>
      <div
        v-if="
          !extension.enabled &&
          (required.length || dirty || !channel?.configured || channel.endpoint)
        "
        class="acts wide fx g8"
      >
        <button
          class="btn primary"
          :disabled="
            busy || (!dirty && !channel?.endpoint && channel?.configured)
          "
        >
          {{ t(adding ? "添加账号" : "保存账号设置") }}
        </button>
        <button
          v-if="dirty && !adding"
          type="button"
          class="btn"
          :disabled="busy"
          @click="discard"
        >
          {{ t("放弃修改") }}
        </button>
      </div>
    </form>
    <ChannelInitialization
      v-if="login"
      :progress="login"
      :messages="extension.statusMessages?.[locale]"
    />
  </section>
</template>
<style scoped>
.form > h2:not(:first-child),
details:not(:first-child) {
  border-top: 1px solid var(--line);
  margin-top: 4px;
  padding-top: 16px;
}
summary {
  cursor: pointer;
  font-weight: 550;
  width: fit-content;
}
details[open] summary {
  margin-bottom: 12px;
}
.acts {
  margin-top: 6px;
}
</style>
