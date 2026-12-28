import type { ExtensionUI } from "../types";
// https://api-docs.deepseek.com/img/favicon.svg
import whale from "./assets/dsh.svg?raw";

const ui: ExtensionUI = {
  iconImage: `data:image/svg+xml,${encodeURIComponent(whale)}`,
};
export default ui;
