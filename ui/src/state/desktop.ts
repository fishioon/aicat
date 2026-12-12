import { computed, reactive, shallowRef, watch } from "vue";
import type { DesktopState, StateChange } from "../generated/mygo";
import { host } from "../host";
import { language, t } from "../i18n";

export type Route =
  | "messages"
  | "overview"
  | "connect"
  | "provider"
  | "traffic"
  | "proxy"
  | "general"
  | "extension-diagnostics"
  | "extensions";
export type TrafficFilter = {
  group: "pins" | "domains" | "apps";
  key: string;
} | null;

export type ExtensionCategory = "all" | "core" | "channel";
export type ExtensionSourceFilter =
  "all" | "builtin" | "recommended" | "custom";

export interface Location {
  route: Route;
  trafficFilter: TrafficFilter;
  query: string;
  extensionQuery: string;
  extensionCategory: ExtensionCategory;
  extensionSource: ExtensionSourceFilter;
  selected: number;
  room: string;
  schedulesOpen: boolean;
  extension: string;
  provider: string;
}
export const state = shallowRef<DesktopState | null>(null);
export const isWindows = navigator.platform.startsWith("Win");
export const railWidth = 52;
export const sidebarMinWidth = 290 - railWidth;
export const shell = reactive({
  route: "overview" as Route,
  trafficFilter: null as TrafficFilter,
  query: "",
  selected: 0,
  room: "",
  roomDrawerOpen: false,
  schedulesOpen: false,
  extensionQuery: "",
  extensionCategory: "all" as ExtensionCategory,
  extensionSource: "all" as ExtensionSourceFilter,
  extension: "",
  customInstallOpen: false,
  customInstallSource: "",
  customInstallVersion: "",
  provider: "",
  sidebarHidden: false,
  sidebarWidth: sidebarMinWidth,
  historyAt: -1,
  history: [] as Location[],
});
export const extensionOf = (id: string) =>
  state.value?.extensions.find((item) => item.id === id);
export const currentExtension = computed(() => extensionOf(shell.extension));
export const channelName = (id: string) => extensionOf(id)?.name ?? id;

export const sidebarId = computed(() =>
  shell.route === "traffic" ? "traffic-sidebar" : "module-sidebar",
);
export const busy = shallowRef(false);
export const notice = shallowRef("");
export const noticeKind = shallowRef<"bad" | "">("");
let noticeTimer: ReturnType<typeof setTimeout>;
function show(text: string, kind: "bad" | "", ms: number) {
  notice.value = text;
  noticeKind.value = kind;
  clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => {
    notice.value = "";
  }, ms);
}
export function errorMessage(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}
export function problem(error: unknown) {
  show(errorMessage(error), "bad", 5000);
}
// say shows a short confirmation; text is already translated.
export function say(text: string) {
  show(text, "", 2600);
}
function snapshot(): Location {
  return {
    route: shell.route,
    trafficFilter: shell.trafficFilter,
    query: shell.query,
    extensionQuery: shell.extensionQuery,
    extensionCategory: shell.extensionCategory,
    extensionSource: shell.extensionSource,
    selected: shell.selected,
    extension: shell.extension,
    provider: shell.provider,
    room: shell.room,
    schedulesOpen: shell.schedulesOpen,
  };
}
export function navigate(
  route: Route,
  filter: Partial<Location> = {},
  record = true,
) {
  if (!state.value) return;
  if (route === "traffic" && !state.value.trafficEnabled) route = "extensions";
  if (record) {
    const current = snapshot();
    if (shell.historyAt >= 0) shell.history[shell.historyAt] = current;
    shell.history.splice(shell.historyAt + 1);
    shell.history.push({ ...current, route, trafficFilter: null, ...filter });
    shell.historyAt++;
  }
  Object.assign(shell, record ? shell.history[shell.historyAt] : filter, {
    route,
  });
}
export function travel(delta: number) {
  let next = shell.historyAt + delta;
  while (
    next >= 0 &&
    next < shell.history.length &&
    shell.history[next].route === "traffic" &&
    !state.value?.trafficEnabled
  )
    next += delta;
  if (next < 0 || next >= shell.history.length) return;
  shell.history[shell.historyAt] = snapshot();
  shell.historyAt = next;
  navigate(shell.history[next].route, shell.history[next], false);
}
// Late state responses must not undo newer list notifications.
export const activity = reactive({
  rooms: 0,
  schedules: 0,
  records: {} as Record<string, number>,
});
function updateActivity(change: StateChange) {
  activity.rooms = Math.max(activity.rooms, change.roomsRevision);
  activity.schedules = Math.max(activity.schedules, change.schedulesRevision);
  for (const [id, revision] of Object.entries(change.recordsRevision))
    activity.records[id] = Math.max(activity.records[id] ?? 0, revision);
}
let refreshTask: Promise<void> | undefined;
let dirty = false;
export async function refresh() {
  dirty = true;
  if (refreshTask) return refreshTask;
  refreshTask = (async () => {
    while (dirty) {
      dirty = false;
      const next = await host.state();
      updateActivity(next);
      state.value = next;
      language(next.language);
      if (!next.trafficEnabled && shell.route === "traffic")
        navigate("extensions");
    }
  })();
  try {
    await refreshTask;
  } finally {
    refreshTask = undefined;
  }
}
export async function run(
  operation: () => Promise<unknown>,
  scope: "desktop" | "activity" = "desktop",
): Promise<boolean> {
  if (busy.value) return false;
  busy.value = true;
  try {
    await operation();
    if (scope === "desktop") await refresh();
    return true;
  } catch (error) {
    if (scope === "desktop") await refresh().catch(() => {});
    problem(error);
    return false;
  } finally {
    busy.value = false;
  }
}
const dark = matchMedia("(prefers-color-scheme: dark)");
function applyTheme() {
  const preference = state.value?.preferences.theme ?? "system";
  document.documentElement.dataset.theme =
    preference === "dark" || (preference === "system" && dark.matches)
      ? "dark"
      : "light";
}
watch(state, applyTheme);
dark.addEventListener("change", applyTheme);
watch(busy, (value) => document.body.classList.toggle("busy", value));
export async function startDesktop() {
  const off = host.onStateChanged((change) => {
    updateActivity(change);
    if (change.revision > (state.value?.revision ?? -1))
      void refresh().catch(problem);
  });
  const initial = refresh().then(() => {
    if (shell.historyAt < 0) navigate("overview");
  });
  const offIntent = host.onDesktopIntent(({ route, problem: message }) => {
    if (message) problem(message);
    if (route)
      void initial
        .then(() => {
          navigate(route === "toggle-proxy" ? "proxy" : route);
          if (route === "toggle-proxy") toggleSystemProxy();
        })
        .catch(problem);
  });
  window.addEventListener(
    "pagehide",
    () => {
      off();
      offIntent();
    },
    { once: true },
  );
  await initial;
}

export interface MenuEntry {
  label: string;
  id?: string;
  disabled?: boolean;
  requiresIdle?: boolean;
  run?: () => unknown;
}
export const menu = shallowRef<{
  x: number;
  y: number;
  entries: MenuEntry[];
} | null>(null);
export function popup(
  anchor: Element | { x: number; y: number },
  entries: MenuEntry[],
) {
  const point =
    anchor instanceof Element
      ? (({ left, bottom }) => ({ x: left, y: bottom + 4 }))(
          anchor.getBoundingClientRect(),
        )
      : anchor;
  menu.value = {
    x: Math.min(point.x, innerWidth - 190),
    y: Math.min(point.y, innerHeight - entries.length * 30 - 16),
    entries,
  };
}
export interface DialogAction {
  label: string;
  tone?: "primary" | "danger";
  run: () => unknown;
}
export const modal = shallowRef<{
  title: string;
  message?: string;
  input?: string;
  inputId?: string;
  placeholder?: string;
  actions: DialogAction[];
} | null>(null);
// proxyAddress is the address clients use to reach the gateway; a wildcard
// listener is reached through loopback.
export function proxyAddress(addr = state.value?.gateway.addr ?? "") {
  return addr.replace(/^(0\.0\.0\.0|\[::\])(?=:)/, "127.0.0.1");
}
// 返回覆盖该域名的解密条目：精确条目，或 *.example.com 这类通配条目。
// 通配条目匹配任意层级的子域名，不含 example.com 本身。
export function decryptionRule(domain: string) {
  const name = domain.toLowerCase().replace(/\.$/, "");
  return state.value?.domains.find((entry) =>
    entry.startsWith("*.")
      ? name.endsWith(entry.slice(1)) && name.length > entry.length - 1
      : entry === name,
  );
}
export function closeDialog() {
  modal.value = null;
}
export function showCertificateRecovery(): boolean {
  const certificate = state.value?.certificate;
  if (!certificate?.pendingDeletion && !certificate?.expired) return false;
  modal.value = {
    title: certificate.pendingDeletion ? "根证书删除未完成" : "根证书已过期",
    message: t(
      certificate.pendingDeletion
        ? "请先在代理设置中完成删除，再安装根证书。"
        : "请先在代理设置中更换过期证书。",
    ),
    actions: [
      { label: "取消", run: closeDialog },
      {
        label: "代理设置",
        tone: "primary",
        run: () => {
          closeDialog();
          navigate("proxy");
        },
      },
    ],
  };
  return true;
}
export function confirmDestructive(
  title: string,
  message: string,
  action: () => unknown,
) {
  modal.value = {
    title,
    message: t(message),
    actions: [
      { label: "取消", run: closeDialog },
      {
        label: "确定",
        tone: "danger",
        run: () => {
          closeDialog();
          return action();
        },
      },
    ],
  };
}

export function toggleSystemProxy() {
  const proxy = state.value?.proxy;
  if (!proxy || proxy.ownedElsewhere) return;
  void run(() => host.setSystemProxy(!proxy.enabled));
}
