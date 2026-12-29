import { onUnmounted, ref } from "vue";
import { t } from "../i18n";
import type { HTTPRegistration, Progress, Field } from "../generated/mygo";
import { run, say } from "../state/desktop";

export function isConnectionField(field: Field) {
  return (
    field.required ||
    !field.section ||
    field.type === "secret" ||
    field.input === "url"
  );
}

export function useChannelRegistration() {
  const login = ref<Progress>();
  let timer: ReturnType<typeof setTimeout>;
  let revision = 0;
  function cancel() {
    revision++;
    clearTimeout(timer);
    login.value = undefined;
  }
  onUnmounted(cancel);

  function register(
    request: () => Promise<HTTPRegistration>,
    done: (result: HTTPRegistration) => void,
  ) {
    cancel();
    const current = revision;
    async function attempt() {
      let result!: HTTPRegistration;
      const ok = await run(async () => {
        result = await request();
      });
      if (current !== revision) return;
      if (!ok) return cancel();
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
  return { register, login, cancel };
}
