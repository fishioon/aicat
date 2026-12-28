<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { t } from "../i18n";
import { host } from "../host";
import { run, confirmDestructive } from "../state/desktop";
import { useAgentAccount } from "../state/agent-account";
import type { ExtensionState, ACPAuth } from "../generated/mygo";

const props = defineProps<{ agent: ExtensionState }>();
const auth = ref<ACPAuth>();
const selected = ref("");
const { pending, progress, failure, disabled, act, cancel } = useAgentAccount(
  props.agent.id,
  (info) => {
    auth.value = info;
    if (!info.methods.some((m) => m.revision === selected.value))
      selected.value = info.methods[0]?.revision ?? "";
  },
);
const native = computed(() => !props.agent.modelApi);
const method = computed(() =>
  auth.value?.methods.find((m) => m.revision === selected.value),
);
const stateText = computed(() => {
  if (progress.value) return progress.value;
  switch (auth.value?.state) {
    case "authenticated":
      return [t("账号已登录"), ...(auth.value.accounts || [])].join(" · ");
    case "unauthenticated":
      return t("未登录");
    case "not_required":
      return t("无需登录");
    default:
      return t("Agent 未报告登录状态");
  }
});
function signOut() {
  confirmDestructive(
    "退出登录",
    t(
      "退出 {name} 后，使用此账号的会话将无法继续。不会自动切换到其他供应商。",
      { name: props.agent.name },
    ),
    () => act("logout"),
  );
}
async function changeSource(event: Event) {
  const field = event.target as HTMLSelectElement;
  const gateway = field.value === "gateway";
  field.value = native.value ? "agent" : "gateway";
  await run(() => host.setACPSource(props.agent.id, gateway));
}
onMounted(() => {
  if (native.value) void act("status");
});
</script>

<template>
  <div v-if="agent.packageOrigin?.startsWith('acp:')" class="row">
    <div>
      <h2>{{ t("模型来源") }}</h2>
      <p>{{ t("切换来源会影响使用此 Agent 的所有会话。") }}</p>
      <p>
        {{
          native
            ? t("仅由该 Agent 使用，账号不会共享到网关。")
            : t("仅适用于支持 OPENAI_BASE_URL 和 OPENAI_MODEL 的 Agent。")
        }}
      </p>
    </div>
    <select
      id="acp-source"
      class="field"
      :aria-label="t('模型来源')"
      :value="native ? 'agent' : 'gateway'"
      :disabled="disabled"
      @change="changeSource"
    >
      <option value="agent">{{ t("Agent 自有账号") }}</option>
      <option value="gateway">{{ t("AiCat 模型网关") }}</option>
    </select>
  </div>
  <div v-if="native" class="row">
    <div>
      <h2>{{ t("账号登录") }}</h2>
      <p id="acp-status" aria-live="polite">{{ stateText }}</p>
    </div>
    <div class="ctl fx g8">
      <button v-if="pending" class="btn" id="acp-cancel" @click="cancel">
        {{ pending === "login" ? t("取消登录") : t("取消") }}
      </button>
      <template v-else>
        <button
          class="btn"
          id="acp-refresh"
          :disabled="disabled"
          @click="act('status')"
        >
          {{ t("刷新状态") }}
        </button>
        <button
          v-if="
            auth?.logout &&
            auth.state !== 'unauthenticated' &&
            auth.state !== 'not_required'
          "
          id="acp-logout"
          class="btn ghost ink2"
          :disabled="disabled"
          @click="signOut"
        >
          {{ t("退出登录…") }}
        </button>
      </template>
    </div>
    <template
      v-if="
        auth && auth.state !== 'authenticated' && auth.state !== 'not_required'
      "
    >
      <div v-if="method" class="wide login">
        <div class="fx g8">
          <select
            id="acp-method"
            class="field"
            :aria-label="t('登录方式')"
            v-model="selected"
            :disabled="disabled"
          >
            <option
              v-for="m in auth.methods"
              :key="m.revision"
              :value="m.revision"
            >
              {{ m.name }}
            </option>
          </select>
          <button
            id="acp-login"
            class="btn primary"
            :disabled="disabled"
            @click="act('login', method.revision)"
          >
            {{ t("登录") }}
          </button>
        </div>
        <p v-if="method.description" class="wrap">{{ method.description }}</p>
      </div>
      <p v-else class="wide">
        {{ t("Agent 没有提供可用的 ACP 登录方式，请在独立主目录中配置。") }}
      </p>
    </template>
    <p v-if="failure" class="wide error wrap" role="alert">{{ t(failure) }}</p>
  </div>
</template>

<style scoped>
.login {
  margin-top: 10px;
}
.login p {
  margin-top: 6px;
}
select {
  max-width: min(290px, 38vw);
  text-overflow: ellipsis;
}
</style>
