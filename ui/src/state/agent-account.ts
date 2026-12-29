import { computed, onBeforeUnmount, ref } from "vue";
import type { ACPAuth } from "../generated/mygo";
import { host } from "../host";
import { t } from "../i18n";
import { busy, errorMessage, refresh, confirmDestructive } from "./desktop";

type Action = "login" | "logout" | "refresh" | "status";

export function useAgentAccount(id: string, onACP?: (info: ACPAuth) => void) {
  const pending = ref<Action>();
  const failure = ref("");
  const disabled = computed(() => busy.value || !!pending.value);
  const progress = computed(() => {
    if (pending.value === "login") return t("请在浏览器中完成登录。");
    if (pending.value === "logout") return t("正在退出…");
    return pending.value ? t("正在检查…") : "";
  });
  let cancelled = false;
  async function act(action: Action, revision = "") {
    if (pending.value) return;
    pending.value = action;
    cancelled = false;
    failure.value = "";
    try {
      if (onACP) {
        const info = await host.acpAccount(id, action, revision);
        if (!cancelled) {
          onACP(info);
          failure.value = info.modelError ?? "";
        }
      } else await host.agentAccount(id, action);
    } catch (err) {
      if (!cancelled) failure.value = errorMessage(err);
    } finally {
      await refresh().catch(() => {});
      pending.value = undefined;
    }
  }
  function signOut(name: string) {
    confirmDestructive(
      "退出登录",
      t(
        "退出 {name} 后，使用此账号的会话将无法继续。不会自动切换到其他供应商。",
        { name },
      ),
      () => act("logout"),
    );
  }
  function cancel() {
    cancelled = true;
    void host
      .cancelAgentLogin(id)
      .catch((e) => (failure.value = errorMessage(e)));
  }
  onBeforeUnmount(() => {
    if (pending.value && (onACP || pending.value === "login")) cancel();
  });
  return { pending, progress, failure, disabled, act, cancel, signOut };
}
