<script setup lang="ts">
import { computed, ref, watch, onUnmounted } from "vue";
import { host } from "../host";
import { busy, run, say, state } from "../state/desktop";
import { t } from "../i18n";
import type {
  HTTPRegistration,
  ExtensionState,
  Field,
} from "../generated/mygo";
import ChannelInitialization from "../components/ChannelInitialization.vue";
import ChannelField from "./ChannelField.vue";
import SyncRule from "./SyncRule.vue";
import { Lock } from "@lucide/vue";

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
const syncSection = computed(() =>
  [...sections.value.values()].find(
    (section) =>
      section.length === 2 &&
      section.every((f) => f.type === "string" && f.input === "regex") &&
      section.some((f) => f.key === "direct_remark_pattern") &&
      section.some((f) => f.key === "group_remark_pattern"),
  ),
);
const matching = ref<Record<string, boolean>>({});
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
const valueFor = (key: string) =>
  matching.value[key] === false ? "" : values.value[key];
const dirty = computed(() =>
  fields.value.some(
    (f) =>
      valueFor(f.key) !== initial.value[f.key] ||
      (matching.value[f.key] && !values.value[f.key]),
  ),
);
defineExpose({ dirty });

watch(
  () => JSON.stringify([fields.value, channel.value?.accountId]),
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
      matching.value = Object.fromEntries(
        (syncSection.value ?? []).map(({ key }) => {
          if (!String(next[key]).trim()) next[key] = "";
          return [key, !!next[key]];
        }),
      );
      initial.value = next;
      values.value = { ...next };
      ready.value = true;
    } catch (e) {
      if (!cancelled) error.value = String(e);
    }
  },
  { immediate: true },
);

const login = ref<HTTPRegistration["login"]>();
let retry: ReturnType<typeof setTimeout>;
let revision = 0;
function cancelLogin() {
  clearTimeout(retry);
  login.value = undefined;
  revision++;
}
onUnmounted(cancelLogin);
async function save() {
  cancelLogin();
  const current = revision;
  const patch = Object.fromEntries(
    fields.value
      .filter(
        (f) =>
          valueFor(f.key) !== initial.value[f.key] ||
          (f.required && f.type === "boolean"),
      )
      .map((f) => [f.key, valueFor(f.key)]),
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
  if (current !== revision) return;
  if (result.login) {
    login.value = result.login;
    retry = setTimeout(save, 2000);
    return;
  }
  for (const f of fields.value)
    values.value[f.key] = f.type === "secret" ? "" : valueFor(f.key);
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
      <template v-for="[title, section] in sections" :key="title">
        <h2 class="wide fx between g8">
          {{ section === syncSection ? t("消息同步") : title }}
          <span v-if="extension.enabled" class="fx g6 t12 ink2">
            <Lock :size="13" aria-hidden="true" />{{ t("停用后可编辑") }}
          </span>
        </h2>
        <template v-if="section === syncSection">
          <SyncRule
            v-for="field in section"
            :key="field.key"
            :field-key="field.key"
            v-model="values[field.key]"
            v-model:matching="matching[field.key]"
            :readonly="extension.enabled"
            :disabled="busy"
          />
        </template>
        <ChannelField
          v-else
          v-for="field in section"
          :key="field.key"
          :field="field"
          v-model="values[field.key]"
          :saved="saved(field.key)"
          :disabled="busy || extension.enabled"
        />
      </template>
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
          (required.length || dirty || !channel?.configured || channel.endpoint)
        "
        class="acts wide"
      >
        <button
          class="btn primary"
          :disabled="
            busy || (!dirty && !channel?.endpoint && channel?.configured)
          "
        >
          {{ t("保存渠道配置") }}
        </button>
      </div>
    </form>
    <ChannelInitialization v-if="login" :progress="login" />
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
h2 span {
  font-weight: var(--ui-weight);
}
details[open] summary {
  margin-bottom: 12px;
}
.acts {
  margin-top: 6px;
}
</style>
