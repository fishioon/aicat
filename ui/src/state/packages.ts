import { computed, reactive, shallowRef } from "vue";
import {
  busy,
  run,
  extensionOf,
  state,
  problem,
  refresh,
  say,
} from "./desktop";
import { host } from "../host";
import { t } from "../i18n";
import type { ExtensionState, SourceRequest } from "../generated/mygo";

// A source has no package ID until the host resolves its descriptor.
const pending = reactive(new Set<string>());
export const pendingSource = shallowRef<SourceRequest>();
export function isInstalling(x?: ExtensionState) {
  const operation = x ? x.operation : state.value?.extensionInstallation;
  return (
    (x ? pending.has(x.id) : !!pendingSource.value) ||
    operation?.status === "running"
  );
}

export const registryLocked = computed(
  () =>
    busy.value ||
    isInstalling() ||
    state.value?.extensions.some((x) => isInstalling(x)),
);

export function setNpmRegistry(name: string) {
  if (!registryLocked.value && name !== state.value?.npmRegistry)
    void run(() => host.setNPMRegistry(name));
}

// Display hint only. The host owns package resolution and trust decisions.
export function isNpmSpec(source: string) {
  return (
    /^(?:@[a-z0-9_.-]+\/)?[a-z0-9][a-z0-9_.-]*(?:@[^/:\\#]+)?$/i.test(source) &&
    !/\.(tgz|tar\.gz|zip)$/i.test(source)
  );
}

function packageSuccess(x: ExtensionState | undefined, updated: boolean) {
  if (updated && x?.operation.unchanged) return t("已是最新版本");
  return t(updated ? "插件已更新" : "插件已安装");
}
export async function installPackage(
  target: ExtensionState | SourceRequest,
  update = false,
) {
  const item = "id" in target ? target : undefined;
  if (isInstalling(item)) return;

  try {
    let id: string;
    if ("id" in target) {
      id = target.id;
      pending.add(id);
      await (update ? host.updateExtension(id) : host.installExtension(id));
    } else {
      pendingSource.value = target;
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
    if (item) pending.delete(item.id);
    else pendingSource.value = undefined;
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
