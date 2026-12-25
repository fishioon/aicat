import { t } from "../i18n";

export function regexError(value: string) {
  if (value.length > 256) return t("正则表达式不能超过 256 个字符");
  try {
    new RegExp(value.trim());
    return "";
  } catch {
    return t("正则表达式无效，请检查后再保存");
  }
}
