<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import {
  busy,
  errorMessage,
  problem,
  refresh,
  run,
  say,
  state,
} from "../state/desktop";
import { useList } from "../state/list";
import Seg from "./Seg.vue";
import { providerAction } from "../state/room-models";
import type { ExtensionState } from "../generated/mygo";

const props = defineProps<{ agent: ExtensionState }>();
const setup = computed(() => props.agent.agentStatus === "setup");
const sourceError = ref("");
const selected = computed(() => props.agent.defaultModel ?? "");
const requested = ref(false);
const pending = ref("");
const cancelling = ref(false);
const autoLoad = computed(() => props.agent.modelApi || props.agent.useAccount);
const sources = computed(
  () =>
    [
      ["account", t("{agent} 账号", { agent: props.agent.name })],
      ["provider", t("AICat 供应商")],
    ] as const,
);
const {
  items: models,
  loading,
  error,
  reload,
} = useList(
  () => host.listAgentModels(props.agent.id),
  () => (props.agent.modelApi ? state.value?.providersRevision : undefined),
  () =>
    !setup.value && (autoLoad.value || requested.value)
      ? props.agent.useAccount
        ? "account"
        : "provider"
      : undefined,
);
const automaticLabel = computed(() => {
  const model = models.value.find((m) => m.isDefault);
  if (model) return t("自动 · {model}", { model: model.displayName });
  if (props.agent.supportsAccount) return t("自动选择");
  return props.agent.modelApi ? t("未设置") : t("跟随 Agent 默认模型");
});
const unavailable = computed(
  () => selected.value && !models.value.some((m) => m.model === selected.value),
);
async function changeSource(action: string) {
  if (pending.value || busy.value) return;
  const { id, useAccount } = props.agent;
  if (
    !setup.value &&
    action === (useAccount ? "account" : "provider") &&
    !error.value
  )
    return;
  sourceError.value = "";
  pending.value = action;
  try {
    await host.setAgentSource(id, action);
    await refresh();
    if (useAccount && action !== "provider") reload();
  } catch (err) {
    if (!cancelling.value) sourceError.value = errorMessage(err);
  } finally {
    pending.value = "";
    cancelling.value = false;
  }
}
async function cancelLogin() {
  if (pending.value !== "account" || cancelling.value) return;
  cancelling.value = true;
  try {
    await host.cancelAgentLogin(props.agent.id);
  } catch (err) {
    cancelling.value = false;
    problem(err);
  }
}
onUnmounted(cancelLogin);

async function change(event: Event) {
  const field = event.target as HTMLSelectElement;
  const next = field.value;
  field.value = selected.value;
  if (await run(() => host.setAgentDefaultModel(props.agent.id, next)))
    say(t("设置已保存"));
}
</script>

<template>
  <div v-if="setup" class="row setup">
    <div>
      <h2>{{ t("使用已有订阅") }}</h2>
      <p v-if="pending === 'account'" role="status">
        {{ t("请在浏览器中完成登录。") }}
      </p>
      <p v-else>{{ t("登录后自动选择模型，无需配置 API。") }}</p>
    </div>
    <div class="ctl">
      <button
        v-if="pending === 'account'"
        class="btn"
        :disabled="cancelling"
        @click="cancelLogin"
      >
        {{ t("取消登录") }}
      </button>
      <template v-else>
        <button
          id="agent-source-account"
          class="btn primary"
          :disabled="busy || !!pending"
          @click="changeSource('account')"
        >
          {{ t("登录 {agent}", { agent: agent.name }) }}
        </button>
        <button
          id="agent-source-provider"
          class="btn"
          :disabled="busy || !!pending"
          @click="changeSource('provider')"
        >
          {{ t("使用 AICat 供应商") }}
        </button>
      </template>
    </div>
  </div>
  <div v-else-if="agent.supportsAccount" class="row">
    <div>
      <h2>{{ t("模型来源") }}</h2>
      <p v-if="pending === 'account'" role="status">
        {{ t("请在浏览器中完成登录。") }}
        <button class="link" :disabled="cancelling" @click="cancelLogin">
          {{ t("取消登录") }}
        </button>
      </p>
      <p v-else-if="agent.useAccount && !loading && !error">
        {{ t("账号已登录") }}
        <button
          id="agent-logout"
          class="link"
          :disabled="busy || !!pending"
          @click="changeSource('logout')"
        >
          {{ t("退出登录") }}
        </button>
      </p>
      <p v-else>{{ t("切换来源会影响使用此 Agent 的所有会话。") }}</p>
    </div>
    <Seg
      :model-value="agent.useAccount ? 'account' : 'provider'"
      :options="sources"
      :label="t('模型来源')"
      id-prefix="agent-source-"
      :disabled="busy || !!pending"
      @update:model-value="changeSource"
    />
  </div>
  <p v-if="sourceError" class="room-error wrap" role="alert">
    {{ sourceError }}
  </p>
  <div v-if="!setup" class="row">
    <div>
      <h2>
        <label for="agent-default-model">{{ t("默认模型") }}</label>
      </h2>
      <p
        v-if="
          !selected && agent.modelApi && agent.supportsAccount && models.length
        "
      >
        {{ t("自动使用首个已启用的兼容模型。") }}
      </p>
      <p v-else-if="!error">{{ t("使用此 Agent 的会话默认采用该模型。") }}</p>
      <p v-if="error" class="room-error" role="alert">{{ error }}</p>
      <p v-else-if="!autoLoad && !requested && selected" class="wrap">
        {{ selected }}
      </p>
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
      <button
        v-else-if="error && agent.useAccount"
        class="btn"
        :disabled="busy || !!pending"
        @click="changeSource('account')"
      >
        {{ t("登录并重试") }}
      </button>
      <button v-else-if="error" class="btn" @click="reload">
        {{ t("重试") }}
      </button>
      <select
        v-else-if="!agent.modelApi || models.length || selected || loading"
        id="agent-default-model"
        class="field"
        :disabled="busy || !!pending || loading"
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
.seg :deep(button) {
  flex: 1;
  height: 100%;
}
.seg,
select.field {
  width: min(290px, 35vw);
  max-width: 100%;
  height: var(--control-md);
  text-overflow: ellipsis;
}
@container (max-width:550px) {
  .setup {
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
  }
  .setup .ctl {
    justify-content: flex-start;
  }
}
@container (max-width:465px) {
  .row {
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
    justify-items: start;
  }
  .ctl,
  .seg,
  select.field {
    width: 100%;
  }
}
</style>
