import { onUnmounted, ref } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import type { HTTPRegistration, Progress } from "../generated/mygo";
import { closeDialog, modal, run, say } from "../state/desktop";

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
    token: string,
    done: (id: string) => void,
    confirmation = "",
  ) {
    clearTimeout(timer);
    let result!: HTTPRegistration;
    if (
      !(await run(async () => {
        result = await host.registerHTTPChannel(
          id,
          name,
          url,
          token,
          confirmation,
        );
      }))
    )
      return cancel();
    if (unmounted) return;
    login.value = result.login;
    const retry = () =>
      register(id, name, url, token, done, result.confirmation ?? confirmation);
    if (result.login) {
      timer = setTimeout(retry, 2000);
    } else if (result.confirmation) {
      modal.value = {
        title: "复用已有渠道",
        message: t(
          "账号 {account} 已有渠道 {channel}。确认信任 {url} 并沿用原会话和定时任务？",
          {
            account: result.accountId,
            channel: result.previous || result.id,
            url,
          },
        ),
        actions: [
          { label: "取消", run: closeDialog },
          {
            label: "确认接入",
            tone: "primary",
            run: () => {
              closeDialog();
              return retry();
            },
          },
        ],
      };
    } else {
      if (result.existing) say(t("该账号已接入，已打开原渠道"));
      done(result.id);
    }
  }
  return { register, login, cancel };
}
