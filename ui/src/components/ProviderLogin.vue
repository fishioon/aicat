<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from "vue";
import type { AccountProvider, ExtensionState } from "../generated/mygo";
import { host } from "../host";
import { t } from "../i18n";
import {
  busy,
  confirmDestructive,
  errorMessage,
  refresh,
} from "../state/desktop";
import { openAgent, openProvider } from "../state/room-models";

const props = defineProps<{
  inExtension?: boolean;
  account: AccountProvider;
  agent: ExtensionState;
}>();
const emit = defineEmits<{ pending: [boolean] }>();
type Action = "login" | "loginAndAdd" | "logout" | "add" | "remove";
const step = ref<Action | "install" | "">("");
const error = ref("");
const signingIn = computed(
  () => step.value === "login" || step.value === "loginAndAdd",
);
const waiting = computed(() => props.agent.installed && props.account.checking);
const ready = computed(
  () =>
    props.agent.installed &&
    props.account.linked &&
    props.account.models.length > 0,
);
const loginHere = computed(() => props.inExtension && !props.account.listed);
const title = computed(() => {
  if (step.value === "install")
    return t("正在安装 {agent}…", { agent: props.agent.name });
  if (signingIn.value) return t("请在浏览器中完成登录。");
  if (waiting.value) return t("正在检查…");
  if (props.inExtension || (props.account.linked && !ready.value))
    return t("{name} 账号", { name: props.account.name });
  return ready.value ? t("账号已登录") : t("使用已有订阅");
});
const detail = computed(() => {
  const agent = props.agent.name;
  if (!props.agent.installed)
    return t(
      "将安装 {agent}。登录后，其他 Agent 和本机应用可通过网关使用账号额度。",
      { agent },
    );
  if (props.account.linked && !ready.value && loginHere.value) return "";
  if (props.inExtension) {
    if (!props.account.linked)
      return t("登录后仅供 {agent} 使用，不会自动加入供应商。", { agent });
    return props.account.listed
      ? t("已通过本机网关共享，调用会消耗账号额度。")
      : t(
          "当前仅供 {agent} 使用。加入后，其他 Agent 和本机应用可使用账号额度。",
          { agent },
        );
  }
  if (props.account.listed)
    return t(
      "已向其他 Agent 和本机应用共享账号额度。移出后仅供 {agent} 使用。",
      { agent },
    );
  return t(
    "加入后，其他 Agent 和本机应用可通过网关调用已启用的模型，消耗账号额度。",
  );
});
function signOut() {
  confirmDestructive(
    "退出登录",
    t(
      "退出 {name} 后，使用此账号的会话将无法继续。不会自动切换到其他供应商。",
      { name: props.account.name },
    ),
    () => act("logout"),
  );
}
let cancelled = false;
async function act(action: Action) {
  if (step.value) return;
  const id = props.agent.id;
  cancelled = false;
  error.value = "";
  emit("pending", true);
  try {
    if (!props.agent.installed) {
      step.value = "install";
      await host.installProviderExtension(id);
      await refresh();
      if (cancelled) return;
    }
    step.value = action;
    await host.providerAccount(id, action);
  } catch (e) {
    if (!cancelled) error.value = errorMessage(e);
  } finally {
    await refresh().catch(() => {});
    step.value = "";
    emit("pending", false);
  }
}
async function cancel() {
  if (!signingIn.value && step.value !== "install") return;
  cancelled = true;
  try {
    if (step.value === "install")
      await host.cancelExtensionInstallation(props.agent.id);
    else await host.cancelProviderLogin(props.agent.id);
  } catch (e) {
    error.value = errorMessage(e);
  }
}
onBeforeUnmount(() => {
  void cancel();
  emit("pending", false);
});
</script>
<template>
  <div class="row">
    <div>
      <h2 role="status">{{ title }}</h2>
      <p v-if="detail">{{ detail }}</p>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <p
        v-else-if="
          agent.installed &&
          account.linked &&
          !account.checking &&
          !account.models.length
        "
        class="error"
      >
        {{ t("无法读取账号模型，请重新登录。") }}
      </p>
    </div>
    <div class="ctl">
      <button
        v-if="signingIn || step === 'install'"
        class="btn"
        id="provider-cancel"
        @click="cancel"
      >
        {{ step === "install" ? t("取消安装") : t("取消登录") }}
      </button>
      <template v-else>
        <button
          v-if="
            account.linked && agent.installed && (inExtension || account.listed)
          "
          class="btn"
          id="provider-logout"
          :disabled="busy || !!step || waiting"
          @click="signOut"
        >
          {{ t("退出登录") }}
        </button>
        <button
          v-if="account.listed && !inExtension"
          class="btn"
          id="provider-remove"
          :disabled="busy || !!step"
          @click="act('remove')"
        >
          {{ t("移出供应商") }}
        </button>
        <button
          v-if="!ready"
          :id="inExtension ? 'agent-login' : 'provider-login'"
          class="btn primary"
          :disabled="busy || !!step || waiting"
          @click="act(loginHere ? 'login' : 'loginAndAdd')"
        >
          {{
            !agent.installed
              ? t("安装、登录并共享")
              : loginHere || account.listed
                ? t("登录 {name}", { name: account.name })
                : t("登录并加入供应商")
          }}
        </button>
        <button
          v-else-if="!account.listed"
          id="provider-add"
          class="btn"
          :class="{ primary: !inExtension }"
          :disabled="busy || !!step"
          @click="act('add')"
        >
          {{ t("加入供应商") }}
        </button>
        <button
          v-else-if="inExtension"
          class="btn"
          @click="openProvider(account.id)"
        >
          {{ t("管理模型") }}
        </button>
        <button v-else class="btn primary" @click="openAgent(agent.id)">
          {{ t("查看 {name}", { name: agent.name }) }}
        </button>
      </template>
    </div>
  </div>
</template>
