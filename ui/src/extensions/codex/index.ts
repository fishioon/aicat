import { darkTheme } from "../../state/desktop";
import type { ExtensionUI } from "../types";
// Codex app (com.openai.codex 26.1218.51550), Contents/Resources.
import light from "./assets/icon-codex-light.png";
import dark from "./assets/icon-codex-dark-color.png";

const ui: ExtensionUI = {
  iconLayout: "macos",
  get iconImage() {
    return darkTheme.value ? dark : light;
  },
};
export default ui;
