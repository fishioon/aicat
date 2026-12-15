import { computed } from "vue";
import { state, navigate, extensionOf } from "../../state/desktop";
import { t } from "../../i18n";
import type { ExtensionUI } from "../types";
import Body from "./Body.vue";
import iconImage from "./assets/codex.png";

const models = computed(
  () =>
    state.value?.providers.reduce((n, p) => {
      const enabled = new Set(p.enabled);
      return (
        n +
        p.models.models.filter((m) => m.kind === "chat" && enabled.has(m.id))
          .length
      );
    }, 0) ?? 0,
);

const ui: ExtensionUI = {
  iconImage,
  menu: () => [
    {
      label: "接入供应商",
      id: "extension-codex-providers",
      run: () => navigate("provider"),
    },
    {
      label: "代理设置",
      id: "extension-proxy-settings",
      run: () => navigate("proxy"),
    },
  ],
  status: () =>
    extensionOf("codex")?.enabled
      ? {
          id: "codex-status",
          text: t("提供 {n} 个供应商模型。更改后请重启 Codex。", {
            n: models.value,
          }),
        }
      : {
          text: t(
            "已停用。重启 Codex；使用手动接入时，先删除 openai_base_url 配置。",
          ),
        },
  Body,
};
export default ui;
