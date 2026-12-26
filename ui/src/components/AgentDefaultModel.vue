<script setup lang="ts">
import { computed, ref } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import { busy, run, say, state } from "../state/desktop";
import { useList } from "../state/list";
import { providerAction } from "../state/room-models";
import type { ExtensionState } from "../generated/mygo";

const props = defineProps<{ agent: ExtensionState }>();
const selected = computed(() => props.agent.defaultModel ?? "");
const requested = ref(false);
const {
  items: models,
  loading,
  error,
  reload,
} = useList(
  host.listAgentModels,
  () => (props.agent.modelApi ? state.value?.providersRevision : undefined),
  () => (props.agent.modelApi || requested.value ? props.agent.id : undefined),
);
const unavailable = computed(
  () => selected.value && !models.value.some((m) => m.model === selected.value),
);
async function change(event: Event) {
  const field = event.target as HTMLSelectElement;
  const next = field.value;
  field.value = selected.value;
  if (await run(() => host.setAgentDefaultModel(props.agent.id, next)))
    say(t("设置已保存"));
}
</script>

<template>
  <div class="row">
    <div>
      <h2>
        <label for="agent-default-model">{{ t("默认模型") }}</label>
      </h2>
      <p>{{ t("使用此 Agent 的会话默认采用该模型。") }}</p>
      <p v-if="error" class="room-error" role="alert">{{ error }}</p>
      <p v-else-if="!agent.modelApi && !requested && selected" class="wrap">
        {{ selected }}
      </p>
      <p v-else-if="agent.modelApi && !loading && !models.length">
        {{ t("暂无兼容的对话模型。") }}
      </p>
    </div>
    <div class="ctl">
      <button
        v-if="!agent.modelApi && !requested"
        id="agent-default-model"
        class="btn"
        @click="requested = true"
      >
        {{ t("读取模型列表") }}
      </button>
      <button v-else-if="error" class="btn" @click="reload">
        {{ t("重试") }}
      </button>
      <select
        v-else-if="!agent.modelApi || models.length || selected || loading"
        id="agent-default-model"
        class="field"
        :disabled="busy"
        :aria-busy="loading"
        :value="selected"
        @change="change"
      >
        <option value="" :disabled="loading">
          {{
            loading
              ? t("正在读取…")
              : agent.modelApi
                ? t("未设置")
                : t("跟随 Agent 默认模型")
          }}
        </option>
        <option v-if="unavailable" :value="selected" disabled>
          {{ t("{model}（不可用）", { model: selected }) }}
        </option>
        <option
          v-for="m in models"
          :disabled="loading"
          :key="m.model"
          :value="m.model"
        >
          {{ m.model }}
        </option>
      </select>
      <button
        v-else
        id="agent-default-model"
        class="btn"
        @click="providerAction.run"
      >
        {{ providerAction.label }}
      </button>
    </div>
    <button
      v-if="agent.modelApi && !loading && !models.length && selected"
      class="link"
      @click="providerAction.run"
    >
      {{ providerAction.label }}
    </button>
  </div>
</template>
<style scoped>
.row {
  padding: 22px 0;
}
h2 {
  font-size: var(--t14);
  font-weight: 570;
  margin: 0 0 5px;
}
select {
  width: min(265px, 35vw);
  max-width: 100%;
  height: var(--control-md);
  text-overflow: ellipsis;
}
@container (max-width:465px) {
  .row {
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
    justify-items: start;
  }
  .ctl,
  select {
    width: 100%;
  }
}
</style>
