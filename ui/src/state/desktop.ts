import { computed, reactive, shallowRef, watch } from "vue";
import type { DesktopState, StateChange, RoomSummary } from "../generated/mygo";
import { host } from "../host";
import { language, t } from "../i18n";

export const settingsSections = [
  { route: "general", icon: "settings", label: "通用" },
  { route: "proxy", icon: "proxy", label: "代理" },
  { route: "mcp", icon: "server", label: "外部 MCP 服务" },
] as const;

type Route =
  | "messages"
  | "overview"
  | "provider"
  | "traffic"
  | (typeof settingsSections)[number]["route"]
  | "extensions";
export type TrafficFilter = {
  group: "pins" | "domains" | "apps";
  key: string;
} | null;
type ExtensionCategory = "agent" | "all" | "core" | "channel";
export type ExtensionSourceFilter =
  "all" | "builtin" | "recommended" | "custom";

export const newReading = () => ({ query: "", expanded: "", top: 0 });
interface Location {
  reading: ReturnType<typeof newReading>;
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
  reading: newReading(),
  roomDrawerOpen: false,
  schedulesOpen: false,
  extensionQuery: "",
  extensionCategory: "all" as ExtensionCategory,
  extensionSource: "all" as ExtensionSourceFilter,
  extension: "",
  extensionAddView: "" as "" | "http" | "acp" | "custom",
  customInstallSource: "",
  provider: "",
  sidebarHidden: false,
  sidebarWidth: sidebarMinWidth,
  historyAt: -1,
  history: [] as Location[],
});
export const roomExtensionId = ({ channel, accountId }: RoomSummary) =>
  state.value?.extensions.find(
    (x) =>
      x.channelId === channel &&
      state.value?.messageChannels[x.id]?.accountId === accountId,
  )?.id ?? channel;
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
  noticeTimer = setTimeout(() => (notice.value = ""), ms);
}
export const errorMessage = (error: unknown) =>
  error instanceof Error ? error.message : String(error);
export const problem = (error: unknown) =>
  show(errorMessage(error), "bad", 5000);
export const say = (text: string) => show(text, "", 2600);

function snapshot(): Location {
  const {
    route,
    trafficFilter,
    query,
    extensionQuery,
    extensionCategory,
    extensionSource,
    selected,
    extension,
    provider,
    room,
    reading,
    schedulesOpen,
  } = shell;
  return {
    route,
    trafficFilter,
    query,
    extensionQuery,
    extensionCategory,
    extensionSource,
    selected,
    extension,
    provider,
    room,
    reading,
    schedulesOpen,
  };
}
export const providerDirty = shallowRef(false);
function leavesProvider(route: Route, provider = shell.provider) {
  return (
    providerDirty.value && (route !== "provider" || provider !== shell.provider)
  );
}
function confirmLeave(leave: () => void) {
  confirmDestructive(
    "放弃未保存的供应商设置？",
    "离开后，未保存的名称、接口地址和 API Key 将被清除。",
    () => {
      providerDirty.value = false;
      leave();
    },
    "放弃更改",
  );
}
export function navigate(
  route: Route,
  filter: Partial<Location> = {},
  record = true,
) {
  if (!state.value) return;
  if (leavesProvider(route, filter.provider))
    return confirmLeave(() => navigate(route, filter, record));
  if (route === "traffic" && !state.value.trafficEnabled) route = "extensions";
  if (record) {
    const current = snapshot();
    if (shell.historyAt >= 0) shell.history[shell.historyAt] = current;
    shell.history.splice(shell.historyAt + 1);
    shell.history.push({
      ...current,
      route,
      trafficFilter: null,
      reading: newReading(),
      ...filter,
    });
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
  if (leavesProvider(shell.history[next].route, shell.history[next].provider))
    return confirmLeave(() => travel(delta));
  shell.history[shell.historyAt] = snapshot();
  shell.historyAt = next;
  navigate(shell.history[next].route, shell.history[next], false);
}
export const activity = reactive({
  rooms: 0,
  schedules: 0,
});
function updateActivity(change: StateChange) {
  activity.rooms = Math.max(activity.rooms, change.roomsRevision);
  activity.schedules = Math.max(activity.schedules, change.schedulesRevision);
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
export const darkTheme = shallowRef(false);
function applyTheme() {
  const pref = state.value?.preferences.theme ?? "system";
  darkTheme.value = pref === "dark" || (pref === "system" && dark.matches);
  document.documentElement.dataset.theme = darkTheme.value ? "dark" : "light";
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
interface DialogAction {
  label: string;
  tone?: "primary" | "danger";
  run: () => unknown;
}
export const modal = shallowRef<{
  title: string;
  message?: string;
  details?: string[];
  input?: string;
  inputId?: string;
  placeholder?: string;
  actions: DialogAction[];
} | null>(null);
export const proxyAddress = (addr = state.value?.gateway.addr ?? "") =>
  addr.replace(/^(0\.0\.0\.0|\[::\])(?=:)/, "127.0.0.1");
export function decryptionRule(domain: string) {
  const name = domain.toLowerCase().replace(/\.$/, "");
  return state.value?.domains.find((entry) =>
    entry.startsWith("*.")
      ? name.endsWith(entry.slice(1)) && name.length > entry.length - 1
      : entry === name,
  );
}
export const closeDialog = () => (modal.value = null);
export function showCertificateRecovery(): boolean {
  const cert = state.value?.certificate;
  if (!cert?.pendingDeletion && !cert?.expired) return false;
  modal.value = {
    title: cert.pendingDeletion ? "根证书删除未完成" : "根证书已过期",
    message: t(
      cert.pendingDeletion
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
  confirmLabel = "确定",
  details?: string[],
) {
  modal.value = {
    title,
    message: t(message),
    details,
    actions: [
      { label: "取消", run: closeDialog },
      {
        label: confirmLabel,
        tone: "danger",
        run: () => {
          closeDialog();
          return action();
        },
      },
    ],
  };
}
export function toggleSystemProxy(enabled = !state.value?.proxy.enabled) {
  if (!state.value?.proxy || state.value.proxy.ownedElsewhere) return;
  void run(async () => {
    try {
      await host.setSystemProxy(enabled);
    } catch {
      throw new Error(t("无法更改系统代理，请在代理设置中检查当前状态。"));
    }
  });
}
