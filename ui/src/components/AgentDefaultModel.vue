<script setup lang="ts">
import { computed, ref } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import { busy, confirmDestructive, run, say, state } from "../state/desktop";
import { useAgentAccount } from "../state/agent-account";
import { useList } from "../state/list";
import {
  agentProviderAction,
  providerAction as apiAction,
} from "../state/room-models";
import type { ExtensionState } from "../generated/mygo";
const props = defineProps<{ agent: ExtensionState }>();
const account = computed(() => props.agent.nativeAccount);
const { pending, progress, failure, disabled, act, cancel } = useAgentAccount(
  props.agent.id,
);
const accountStatus = computed(() => {
  const a = account.value;
  if (progress.value) return progress.value;
  if (a?.checking) return t("正在检查…");
  if (!a?.linked) return t("未登录");
  if (!a.available) return t("无法读取账号模型，请重新登录。");
  return t("已登录 · 仅供 {agent} 使用", { agent: props.agent.name });
});
function signOut() {
  if (!account.value) return;
  confirmDestructive(
    "退出登录",
    t(
      "退出 {name} 后，使用此账号的会话将无法继续。不会自动切换到其他供应商。",
      { name: account.value.name },
    ),
    () => act("logout"),
  );
}
const requested = ref(false);
const autoLoad = computed(
  () =>
    !!props.agent.modelApi ||
    !!(props.agent.agentHome && props.agent.models?.length),
);
const needsRequest = computed(() => !autoLoad.value && !requested.value);
const configured = computed(() => props.agent.defaultModel ?? "");

const providerAction = computed(() =>
  account.value ? apiAction.value : agentProviderAction(props.agent),
);
const { items, loading, error, reload } = useList(
  () => host.listAgentModels(props.agent.id),
  () => undefined,
  () => (!autoLoad.value && requested.value ? props.agent.id : undefined),
);
const models = computed(() =>
  autoLoad.value ? (props.agent.models ?? []) : items.value,
);
const selected = computed(
  () => models.value.find((m) => m.model === configured.value)?.model ?? "",
);
const description = computed(() => {
  const { nativeAccount: account, agentStatus } = props.agent;
  if (agentStatus === "checking") return t("正在检查…");
  if (needsRequest.value || loading.value)
    return configured.value || t("使用此 Agent 的会话默认采用该模型。");
  if (agentStatus === "account" && account && !account.linked)
    return t("使用 {model} 需要登录 {name}。", {
      model: configured.value.slice(account.id.length + 1),
      name: account.name,
    });
  if (!models.value.length) return t("暂无兼容的对话模型。");
  if (configured.value && !selected.value)
    return t("原默认模型 {model} 暂不可用。", { model: configured.value });
  return t("使用此 Agent 的会话默认采用该模型。");
});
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
  <div v-if="account" class="row">
    <div>
      <h2>{{ t("{name} 账号", { name: account.name }) }}</h2>
      <p aria-live="polite">{{ accountStatus }}</p>
      <p v-if="failure" class="room-error" role="alert">{{ failure }}</p>
    </div>
    <button
      v-if="pending === 'login'"
      id="agent-cancel"
      class="btn"
      @click="cancel"
    >
      {{ t("取消登录") }}
    </button>
    <div v-else class="ctl fx g8">
      <button
        v-if="account.available"
        id="agent-refresh"
        class="btn"
        :disabled="disabled"
        @click="act('refresh')"
      >
        {{ t("刷新状态") }}
      </button>
      <button
        v-else
        id="agent-login"
        class="btn primary"
        :disabled="disabled || account.checking"
        @click="act('login')"
      >
        {{ t("登录 {name}", { name: account.name }) }}
      </button>
      <button
        v-if="account.linked"
        id="agent-logout"
        class="btn ghost ink2"
        :disabled="disabled || account.checking"
        @click="signOut"
      >
        {{ t("退出登录…") }}
      </button>
    </div>
  </div>
  <div class="row">
    <div>
      <h2 id="agent-model-label">{{ t("默认模型") }}</h2>
      <p v-if="error" class="room-error" role="alert">{{ error }}</p>
      <p v-else id="agent-model-description" class="wrap">{{ description }}</p>
    </div>
    <div class="ctl">
      <button
        v-if="needsRequest"
        id="agent-default-model"
        class="btn"
        @click="requested = true"
      >
        {{ t("读取模型列表") }}
      </button>
      <button
        v-else-if="error || (!autoLoad && !loading && !models.length)"
        id="agent-default-model"
        class="btn"
        @click="reload"
      >
        {{ t("重试") }}
      </button>
      <select
        v-else-if="models.length || loading"
        id="agent-default-model"
        class="field"
        aria-labelledby="agent-model-label"
        aria-describedby="agent-model-description"
        :disabled="busy || loading"
        :aria-busy="loading"
        :value="loading ? '' : selected"
        @change="change"
      >
        <option v-if="loading || !selected" disabled value="">
          {{ loading ? t("正在读取…") : t("请选择模型") }}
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
