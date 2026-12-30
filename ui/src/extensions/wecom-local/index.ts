import type { ExtensionUI } from "../types";
import iconImage from "../wecom/assets/wecom.png";
import FileAccess from "./FileAccess.vue";
import ReplyAccess from "./ReplyAccess.vue";

const ui: ExtensionUI = {
  ReplyAccess,
  iconImage,
  recovery(error, messages) {
    if (!navigator.platform.startsWith("Mac")) return;
    for (const code of ["LOCAL_PROFILE_EPERM", "LOCAL_PROFILE_EACCES"]) {
      if (error === code || error === messages?.["zh-Hans"]?.[code])
        return FileAccess;
    }
  },
};
export default ui;
