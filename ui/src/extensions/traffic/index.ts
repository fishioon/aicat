import { state, navigate } from "../../state/desktop";
import type { ExtensionUI } from "../types";
import Settings from "./Settings.vue";

const ui: ExtensionUI = {
  Settings,
  workArea: () =>
    state.value?.trafficEnabled
      ? { label: "打开流量", icon: "traffic", run: () => navigate("traffic") }
      : undefined,
  menu: () => [
    {
      label: "打开流量",
      id: "extension-open-traffic",
      disabled: !state.value?.trafficEnabled,
      run: () => navigate("traffic"),
    },
    {
      label: "代理设置",
      id: "extension-proxy-settings",
      run: () => navigate("proxy"),
    },
  ],
};
export default ui;
