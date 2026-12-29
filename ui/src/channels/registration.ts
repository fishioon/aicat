import { onUnmounted, ref } from "vue";
import { t } from "../i18n";
import type { HTTPRegistration, Progress, Field } from "../generated/mygo";
import { errorMessage, run, say } from "../state/desktop";

export function isConnectionField(field: Field) {
  return (
    field.required ||
    !field.section ||
    field.type === "secret" ||
    field.input === "url"
  );
}

export function useChannelRegistration({ inlineErrors = false } = {}) {
  const error = ref("");
  const pending = ref(false);
  const login = ref<Progress>();
  let timer: ReturnType<typeof setTimeout>;
  let revision = 0;
  function cancel() {
    revision++;
    clearTimeout(timer);
    login.value = undefined;
    error.value = "";
    pending.value = false;
  }
  onUnmounted(cancel);

  function register(
    request: () => Promise<HTTPRegistration>,
    done: (result: HTTPRegistration) => void,
  ) {
    cancel();
    const current = revision;
    async function attempt() {
      pending.value = true;
      let result: HTTPRegistration | undefined;
      const ok = await run(async () => {
        try {
          result = await request();
        } catch (e) {
          if (!inlineErrors) throw e;
          if (current === revision) error.value = errorMessage(e);
        }
      });
      if (current !== revision) return;
      pending.value = false;
      if (!ok) return cancel();
      if (!result) {
        login.value = undefined;
        return;
      }
      login.value = result.login;
      if (result.login) {
        timer = setTimeout(attempt, 2000);
        return;
      }
      if (result.existing) say(t("该账号已接入，已打开原渠道"));
      done(result);
    }
    return attempt();
  }
  return { register, login, cancel, error, pending };
}
