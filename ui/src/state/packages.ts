import { reactive } from "vue";
import { extensionOf, state, problem, refresh, say } from "./desktop";
import { host } from "../host";
import { uiOf } from "../extensions";
import { t } from "../i18n";
import type { ExtensionState, SourceRequest } from "../generated/mygo";

// A source has no package ID until the host resolves its descriptor.
const pending = reactive(new Set<string>());
export function isInstalling(x?: ExtensionState) {
  const operation = x ? x.operation : state.value?.extensionInstallation;
  return pending.has(x?.id ?? "") || operation?.status === "running";
}

export function packageSuccess(
  x: ExtensionState | undefined,
  updated: boolean,
) {
  if (updated && x?.operation.unchanged) return t("已是最新版本");
  if (x?.automaticSetup && !uiOf(x).Settings)
    return t(updated ? "插件已更新" : "插件已安装");
  return t(
    updated
      ? "插件已更新，请重新验证账号后启用"
      : "插件已安装，请配置并验证账号",
  );
}
export async function installPackage(
  target: ExtensionState | SourceRequest,
  update = false,
) {
  const item = "id" in target ? target : undefined;
  if (isInstalling(item)) return;
  const key = item?.id ?? "";
  pending.add(key);
  try {
    let id: string;
    if ("id" in target) {
      id = target.id;
      await (update ? host.updateExtension(id) : host.installExtension(id));
    } else {
      id = await host.installExtensionSource(target);
    }
    await refresh();
    say(packageSuccess(extensionOf(id), update));
    return id;
  } catch (error) {
    await refresh().catch(problem);
    if (!item) {
      if (state.value?.extensionInstallation.status !== "cancelled")
        throw error;
    } else {
      const op = extensionOf(item.id)?.operation;
      if (op?.status !== "failed" && op?.status !== "cancelled") problem(error);
    }
  } finally {
    pending.delete(key);
  }
}

export async function cancelInstall(id?: string) {
  try {
    if (id) await host.cancelExtensionInstallation(id);
    else await host.cancelExtensionSourceInstallation();
    await refresh();
  } catch (error) {
    problem(error);
  }
}
