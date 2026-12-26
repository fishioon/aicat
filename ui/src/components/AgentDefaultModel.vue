<script setup lang="ts">
import { computed, ref } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import { busy, run, say } from "../state/desktop";
import ProviderLogin from "./ProviderLogin.vue";
import { useList } from "../state/list";
import {
  providerChoices,
  providerName,
  agentProviderAction,
  providerAction as apiAction,
} from "../state/room-models";
import type { ExtensionState } from "../generated/mygo";
const props = defineProps<{ agent: ExtensionState }>();
const requested = ref(false);
const autoLoad = computed(() => !!props.agent.modelApi);
const selected = computed(() => props.agent.defaultModel ?? "");
const providers = computed(() => providerChoices(props.agent));
const providerAction = computed(() =>
  props.agent.accountProvider && !props.agent.accountProvider.linked
    ? apiAction.value
    : agentProviderAction(props.agent),
);
const { items, loading, error, reload } = useList(
  () => host.listAgentModels(props.agent.id),
  () => undefined,
  () => (!autoLoad.value && requested.value ? props.agent.id : undefined),
);
const models = computed(() =>
  autoLoad.value ? (props.agent.models ?? []) : items.value,
);
const unavailable = computed(
  () => selected.value && !models.value.some((m) => m.model === selected.value),
);
const automaticLabel = computed(() => {
  const model = models.value.find((m) => m.isDefault);
  if (model) return t("自动 · {model}", { model: model.displayName });
  if (props.agent.autoProvider)
    return t("{model}（不可用）", {
      model: providerName(props.agent.autoProvider),
    });
  return autoLoad.value ? t("未设置") : t("跟随 Agent 默认模型");
});
async function changeProvider(event: Event) {
  const field = event.target as HTMLSelectElement;
  const next = field.value;
  field.value = props.agent.provider ?? "";
  if (await run(() => host.setAgentProvider(props.agent.id, next)))
    say(t("设置已保存"));
}

async function change(event: Event) {
  const field = event.target as HTMLSelectElement;
  const next = field.value;
  field.value = selected.value;
  if (await run(() => host.setAgentDefaultModel(props.agent.id, next)))
    say(t("设置已保存"));
}
</script>

<template>
  <ProviderLogin
    v-if="agent.accountProvider"
    in-extension
    :agent="agent"
    :account="agent.accountProvider"
  />
  <div v-if="autoLoad" class="row">
    <div>
      <h2>
        <label for="agent-provider">{{ t("模型来源") }}</label>
      </h2>
      <p>
        {{ t("会话只能选择此范围内的模型。") }}
      </p>
    </div>
    <select
      id="agent-provider"
      class="field"
      :disabled="busy"
      :value="agent.provider ?? ''"
      @change="changeProvider"
    >
      <option value="">{{ t("全部可用模型") }}</option>
      <option
        v-if="agent.provider && !providers.some((p) => p.id === agent.provider)"
        disabled
        :value="agent.provider"
      >
        {{ t("{model}（不可用）", { model: providerName(agent.provider) }) }}
      </option>
      <option v-for="p in providers" :key="p.id" :value="p.id">
        {{ p.name }}
      </option>
    </select>
  </div>
  <div class="row">
    <div>
      <h2>
        <label for="agent-default-model">{{ t("默认模型") }}</label>
      </h2>
      <p v-if="!error && (!autoLoad || models.length)">
        {{ t("使用此 Agent 的会话默认采用该模型。") }}
      </p>
      <p v-if="error" class="room-error" role="alert">{{ error }}</p>
      <p v-else-if="!autoLoad && !requested && selected" class="wrap">
        {{ selected }}
      </p>
      <p v-else-if="agent.agentStatus === 'checking'">{{ t("正在检查…") }}</p>
      <p v-else-if="agent.modelApi && !loading && !models.length">
        {{ t("暂无兼容的对话模型。") }}
      </p>
    </div>
    <div class="ctl">
      <button
        v-if="!autoLoad && !requested"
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
        :disabled="busy || loading"
        :aria-busy="loading"
        :value="loading ? '' : selected"
        @change="change"
      >
        <option value="" :disabled="loading">
          {{ loading ? t("正在读取…") : automaticLabel }}
        </option>
        <option v-if="!loading && unavailable" :value="selected" disabled>
          {{ t("{model}（不可用）", { model: selected }) }}
        </option>
        <option
          v-for="m in models"
          :disabled="loading"
          :key="m.model"
          :value="m.model"
        >
          {{ m.displayName }}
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
.link {
  margin-inline-start: 6px;
}
select.field {
  width: min(290px, 35vw);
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
  select.field {
    width: 100%;
  }
}
</style>
