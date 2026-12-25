<script setup lang="ts">
import { computed, ref } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import { busy, run, say, state } from "../state/desktop";
import { useList } from "../state/list";
import { chatModels, providerAction } from "../state/room-models";

const agent = computed(() => state.value!.roomDefaultAgent);
const codex = computed(() => agent.value === "codex");
const selected = computed(() => state.value!.roomDefaultModel);

// Listing ACP models starts the configured agent. Wait for an explicit request.
const requested = ref("");
const { items, loading, error, reload } = useList(
  () => host.listRoomModels(""),
  () => undefined,
  () =>
    !codex.value && requested.value === agent.value ? agent.value : undefined,
);
const models = computed(() =>
  codex.value ? chatModels.value : new Set(items.value.map((m) => m.model)),
);
const needsProvider = computed(
  () => codex.value && !models.value.size && !selected.value,
);
const unavailable = computed(
  () => selected.value && !models.value.has(selected.value),
);

async function change(event: Event) {
  const field = event.target as HTMLSelectElement;
  const next = field.value;
  field.value = selected.value;
  if (await run(() => host.setRoomDefaultModel(agent.value, next)))
    say(t("设置已保存"));
}
</script>

<template>
  <div class="row">
    <div>
      <h2>
        <label for="room-default-model">{{ t("消息默认模型") }}</label>
      </h2>
      <p>
        {{
          needsProvider
            ? t("暂无可用的对话模型。")
            : t("渠道或会话未单独指定模型时使用。")
        }}
      </p>
      <p v-if="!codex && requested !== agent && selected" class="wrap">
        {{ selected }}
      </p>
    </div>
    <div class="ctl">
      <button
        v-if="needsProvider"
        id="room-default-model"
        class="btn"
        @click="providerAction.run"
      >
        {{ providerAction.label }}
      </button>
      <button
        v-else-if="!codex && requested !== agent"
        id="load-default-models"
        class="btn"
        @click="requested = agent"
      >
        {{ t("读取 {agent} 的模型", { agent }) }}
      </button>
      <template v-else-if="error">
        <span role="alert" class="room-error">{{ error }}</span>
        <button class="btn" @click="reload">{{ t("重试") }}</button>
      </template>
      <select
        v-else
        id="room-default-model"
        class="field"
        :value="selected"
        :disabled="busy || loading"
        @change="change"
      >
        <option value="">
          {{
            loading
              ? t("正在读取…")
              : codex
                ? t("未设置")
                : t("跟随 Agent 默认模型")
          }}
        </option>
        <option v-if="unavailable" disabled :value="selected">
          {{ loading ? selected : t("{model}（不可用）", { model: selected }) }}
        </option>
        <option v-for="id in models" :key="id" :value="id">{{ id }}</option>
      </select>
    </div>
    <p v-if="codex && !models.size && selected" class="wide">
      {{ t("暂无可用的对话模型。") }}
      <button class="link" @click="providerAction.run">
        {{ providerAction.label }}
      </button>
    </p>
  </div>
</template>

<style scoped>
select#room-default-model {
  width: min(240px, 32vw);
  text-overflow: ellipsis;
}
</style>
