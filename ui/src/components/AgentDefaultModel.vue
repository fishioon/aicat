<script setup lang="ts">
import { computed, ref } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import { busy, run, say, state } from "../state/desktop";
import ProviderLogin from "./ProviderLogin.vue";
import { useList } from "../state/list";
import {
  agentProviderAction,
  providerAction as apiAction,
} from "../state/room-models";
import type { ExtensionState } from "../generated/mygo";
const props = defineProps<{ agent: ExtensionState }>();
const requested = ref(false);
const autoLoad = computed(() => !!props.agent.modelApi);
const selected = computed(() => props.agent.defaultModel ?? "");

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
async function setDefault() {
  if (await run(() => host.setDefaultAgent(props.agent.id)))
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
        <option v-if="loading || !selected" disabled value="">
          {{ loading ? t("正在读取…") : t("未设置") }}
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
  <div class="row">
    <div>
      <h2>{{ t("默认 Agent") }}</h2>
      <p>{{ t("未单独指定 Agent 的会话使用此设置。") }}</p>
    </div>
    <span v-if="state?.roomDefaultAgent === agent.id" class="ink2">{{
      t("已设为默认")
    }}</span>
    <button
      v-else
      id="agent-set-default"
      class="btn"
      :disabled="busy"
      @click="setDefault"
    >
      {{ t("设为默认") }}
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
