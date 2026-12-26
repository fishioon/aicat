<script setup lang="ts">
import { onBeforeUnmount, ref } from "vue";
import type { AccountProvider, ExtensionState } from "../generated/mygo";
import { host } from "../host";
import { t } from "../i18n";
import { busy, errorMessage, refresh } from "../state/desktop";
import { openAgent } from "../state/room-models";

const props = defineProps<{
  account: AccountProvider;
  agent: ExtensionState;
}>();
const emit = defineEmits<{ pending: [boolean] }>();
const step = ref("");
const error = ref("");
let cancelled = false;
async function act(action: "login" | "logout") {
  if (step.value) return;
  const id = props.agent.id;
  cancelled = false;
  error.value = "";
  emit("pending", true);
  try {
    if (!props.agent.installed) {
      step.value = "install";
      await host.installExtension(id);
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
  if (step.value !== "login" && step.value !== "install") return;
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
      <h2 role="status">
        {{
          step === "install"
            ? t("正在安装 {agent}…", { agent: agent.name })
            : step === "login"
              ? t("请在浏览器中完成登录。")
              : account.checking && agent.installed
                ? t("正在检查…")
                : account.models.length
                  ? t("账号已登录")
                  : t("使用已有订阅")
        }}
      </h2>
      <p>
        {{
          agent.installed
            ? t("仅供 {agent} 使用，消耗账号套餐额度。", { agent: agent.name })
            : t("登录前将自动安装 {agent} 扩展。", { agent: agent.name })
        }}
      </p>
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
        v-if="step === 'login' || step === 'install'"
        class="btn"
        id="provider-cancel"
        @click="cancel"
      >
        {{ step === "install" ? t("取消安装") : t("取消登录") }}
      </button>
      <template v-else>
        <button
          v-if="account.linked && agent.installed"
          class="btn"
          id="provider-logout"
          :disabled="busy || !!step || account.checking"
          @click="act('logout')"
        >
          {{ t("退出登录") }}
        </button>
        <button
          v-if="!account.models.length"
          id="provider-login"
          class="btn primary"
          :disabled="busy || !!step || (account.checking && agent.installed)"
          @click="act('login')"
        >
          {{
            agent.installed
              ? t("登录 {name}", { name: account.name })
              : t("安装并登录")
          }}
        </button>
        <button v-else class="btn primary" @click="openAgent(agent.id)">
          {{ t("查看 {name}", { name: agent.name }) }}
        </button>
      </template>
    </div>
  </div>
</template>
