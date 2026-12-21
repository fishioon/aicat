import { onUnmounted, ref } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import type { HTTPRegistration, Progress } from "../generated/mygo";
import { run, say } from "../state/desktop";

export function useHTTPRegistration() {
  const login = ref<Progress>();
  let timer: ReturnType<typeof setTimeout>;
  function cancel() {
    clearTimeout(timer);
    login.value = undefined;
  }
  let unmounted = false;
  onUnmounted(() => {
    unmounted = true;
    cancel();
  });

  async function register(
    id: string,
    name: string,
    url: string,
    username: string,
    password: string,
    done: (id: string) => void,
  ) {
    clearTimeout(timer);
    let result!: HTTPRegistration;
    if (
      !(await run(async () => {
        result = await host.registerHTTPChannel(
          id,
          name,
          url,
          username,
          password,
        );
      }))
    )
      return cancel();
    if (unmounted) return;
    login.value = result.login;
    const retry = () => register(id, name, url, username, password, done);
    if (result.login) {
      timer = setTimeout(retry, 2000);
    } else {
      if (result.existing) say(t("该账号已接入，已打开原渠道"));
      done(result.id);
    }
  }
  return { register, login, cancel };
}
