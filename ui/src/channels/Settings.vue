<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { host } from "../host";
import { busy, run, say, state } from "../state/desktop";
import { t } from "../i18n";
import type {
  HTTPRegistration,
  ExtensionState,
  Field,
} from "../generated/mygo";
import ChannelField from "./ChannelField.vue";

const emit = defineEmits<{ saved: [id: string] }>();
const props = defineProps<{
  extension: ExtensionState;
}>();
const id = props.extension.id;
const channel = computed(() => state.value?.messageChannels[id]);
const fields = computed(() => props.extension.configFields ?? []);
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
      const config = await host.readExtensionConfig(id);
      if (cancelled) return;
      const settings = config.settings as Record<string, unknown> | undefined;
      const next: Values = {};
      for (const f of fields.value) {
        const v =
          f.key === "username"
            ? channel.value?.username
            : (settings?.[f.key] ?? f.defaultValue);
        next[f.key] =
          f.type === "boolean"
            ? !!v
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

async function save() {
  const patch = Object.fromEntries(
    fields.value
      .filter(
        (f) =>
          values.value[f.key] !== initial.value[f.key] ||
          (f.required && f.type === "boolean"),
      )
      .map((f) => [f.key, values.value[f.key]]),
  );
  let result!: HTTPRegistration;
  if (
    !(await run(async () => {
      result = await host.configureMessageChannel(id, {
        values: patch,
      });
    }))
  )
    return;
  for (const f of fields.value)
    if (f.type === "secret") values.value[f.key] = "";
  initial.value = { ...values.value };
  emit("saved", result.id);
  say(
    result.existing
      ? t("该账号已接入，已打开原渠道")
      : t("渠道配置已保存，可以启用"),
  );
}
</script>
<template>
  <section id="native-channel-settings" :aria-busy="!ready && !error">
    <p v-if="!ready && !error" class="ink2 t12">{{ t("加载中…") }}</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <form v-if="ready" class="form" @submit.prevent="save">
      <h2 v-if="required.length" class="wide">{{ t("连接设置") }}</h2>
      <ChannelField
        v-for="field in required"
        :key="field.key"
        :field="field"
        v-model="values[field.key]"
        :saved="saved(field.key)"
        :disabled="busy"
      />
      <template v-for="[title, section] in sections" :key="title">
        <h2 class="wide">{{ title }}</h2>
        <ChannelField
          v-for="field in section"
          :key="field.key"
          :field="field"
          v-model="values[field.key]"
          :saved="saved(field.key)"
          :disabled="busy || extension.enabled"
        />
      </template>
      <p v-if="sections.size && extension.enabled" class="wide ink2 t12">
        {{ t("请先停用渠道再修改配置。") }}
      </p>
      <details v-if="optional.length && !extension.enabled" class="wide">
        <summary>{{ t("高级设置") }}</summary>
        <div class="form">
          <ChannelField
            v-for="field in optional"
            :key="field.key"
            :field="field"
            v-model="values[field.key]"
            :saved="saved(field.key)"
            :disabled="busy"
          />
        </div>
      </details>
      <div
        v-if="
          !extension.enabled &&
          (required.length || dirty || !channel?.username || channel.endpoint)
        "
        class="acts wide"
      >
        <button
          class="btn primary"
          :disabled="
            busy ||
            (!dirty &&
              !!channel?.username &&
              !channel.endpoint &&
              channel.configured)
          "
        >
          {{ t("保存渠道配置") }}
        </button>
      </div>
    </form>
  </section>
</template>
<style scoped>
.form > h2:not(:first-child),
details {
  border-top: 1px solid var(--line);
  margin-top: 4px;
  padding-top: 16px;
}
summary {
  cursor: pointer;
  color: var(--ink-2);
  width: fit-content;
}
details[open] .form > h2:not(:first-child),
details {
  border-top: 1px solid var(--line);
  margin-top: 4px;
  padding-top: 16px;
}
summary {
  margin-bottom: 12px;
}
.acts {
  margin-top: 6px;
}
</style>
