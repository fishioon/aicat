import {
  computed,
  reactive,
  shallowReactive,
  shallowRef,
  triggerRef,
  watch,
  watchEffect,
} from "vue";
import type { Summary, TrafficRecord, BodySnapshot } from "../generated/mygo";
import { host } from "../host";
import { shell, state, navigate, popup, problem, run, say } from "./desktop";
import { t } from "../i18n";

// IDs arrive in increasing order. Replacing a summary preserves its position
// and only invalidates consumers of that ID, not the list of keys.
const rows = new Map<number, Summary>();
export const records = shallowReactive(rows);
export const sidebarRows = shallowRef<ReadonlyMap<number, Summary>>(rows);
export const recordCount = computed(() =>
  shell.route === "traffic" ? records.size : 0,
);
export const detail = shallowRef<TrafficRecord | null>(null);
export const detailError = shallowRef("");
export const traffic = reactive({ connected: false, scrollTop: 0 });
export const metrics =
  import.meta.env.MODE === "e2e"
    ? {
        batches: 0,
        rowsRendered: 0,
        renderMs: [] as number[],
        filterMs: [] as number[],
        deliveryMs: [] as number[],
        errors: [] as unknown[],
        maxRowsInDOM: 0,
      }
    : undefined;
export function remember<T>(array: T[], value: T) {
  array.push(value);
  if (array.length > 600) array.shift();
}
export function appKey(row: Summary): string {
  const app = row.clientApp;
  return app?.bundleId
    ? "bundle:" + app.bundleId.toLowerCase()
    : app?.name
      ? "process:" + app.name.toLowerCase()
      : "";
}
const clean = (value: string) =>
  value.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "");
const cleanedUrls = new WeakMap<Summary, string>();
function cleanRowURL(row: Summary): string {
  let text = cleanedUrls.get(row);
  if (text === undefined) {
    text = clean(row.url);
    cleanedUrls.set(row, text);
  }
  return text;
}
const terms = computed(() => clean(shell.query).split(/\s+/u).filter(Boolean));

function matches(row: Summary): boolean {
  if (!terms.value.length) return true;
  const text = cleanRowURL(row);
  return terms.value.every((term) => {
    let position = 0;
    for (const char of term) {
      const found = text.indexOf(char, position);
      if (found < 0) return false;
      position = found + char.length;
    }
    return true;
  });
}
export const failed = (row: Summary) =>
  row.state === "failed" || row.state === "canceled" || row.statusCode >= 400;
export const running = (row: Summary) =>
  row.state === "request" || row.state === "response";
const urls = new WeakMap<Summary, URL | null>();
export function rowURL(row: Summary) {
  if (!urls.has(row)) {
    try {
      urls.set(row, new URL(row.url));
    } catch {
      urls.set(row, null);
    }
  }
  return urls.get(row);
}
function included(row: Summary) {
  const filter = shell.trafficFilter;
  if (
    filter &&
    (filter.group === "apps" ? appKey(row) : rowURL(row)?.host) !== filter.key
  )
    return false;
  return matches(row);
}
export const filteredIds = computed(() => {
  const started = metrics ? performance.now() : 0;
  const ids = [...records.keys()];
  const result =
    shell.trafficFilter || terms.value.length
      ? ids.filter((id) => included(records.get(id)!))
      : ids;
  if (metrics) remember(metrics.filterMs, performance.now() - started);
  return result;
});
const bodyCache = new Map<string, Promise<BodySnapshot>>();
export function body(
  snapshot: {
    id: string;
    captured: number;
    state: string;
  },
  reload = false,
): Promise<BodySnapshot> {
  const key = `${snapshot.id}:${snapshot.captured}:${snapshot.state}`;
  if (reload) bodyCache.delete(key);
  if (!bodyCache.has(key)) {
    if (bodyCache.size >= 200) {
      const oldest = bodyCache.keys().next().value;
      if (oldest !== undefined) bodyCache.delete(oldest);
    }
    const req = host.body(snapshot.id).catch((err) => {
      if (bodyCache.get(key) === req) bodyCache.delete(key);
      throw err;
    });
    bodyCache.set(key, req);
  }
  return bodyCache.get(key)!;
}
let selectionGeneration = 0;
export function clearSelection() {
  shell.selected = 0;
  detail.value = null;
  detailError.value = "";
  selectionGeneration++;
  bodyCache.clear();
}
export async function loadDetail() {
  const id = shell.selected;
  const generation = ++selectionGeneration;
  detail.value = null;
  detailError.value = "";
  bodyCache.clear();
  if (!id) return;
  try {
    const record = await host.record(id);
    if (generation === selectionGeneration && records.has(id))
      detail.value = record;
  } catch (error) {
    if (generation === selectionGeneration)
      detailError.value =
        error instanceof Error ? error.message : String(error);
  }
}
watch(
  () => shell.selected,
  () => {
    void loadDetail();
  },
);
watchEffect(() => {
  if (!shell.selected) return;
  const row = records.get(shell.selected);
  if (!row || !included(row)) clearSelection();
});
watch(
  () => state.value?.trafficEnabled,
  (enabled) => {
    if (enabled === false) clearSelection();
  },
);
export function choose(id: number) {
  navigate("traffic", {
    trafficFilter: shell.trafficFilter,
    selected: id,
  });
}
export const clearing = shallowRef(false);
export async function clearTraffic() {
  if (clearing.value) return;
  const { trafficFilter, query, selected } = shell;
  clearing.value = true;
  try {
    await host.clearTraffic();
    if (shell.trafficFilter === trafficFilter && shell.query === query) {
      shell.trafficFilter = null;
      shell.query = "";
    }
    if (shell.selected === selected) clearSelection();
  } catch (error) {
    problem(error);
  } finally {
    clearing.value = false;
  }
}
export const copied = reactive(new Set<string>());
export async function copy(key: string, text: string) {
  try {
    await host.copyText(text);
    say(t("已复制"));
    copied.add(key);
    setTimeout(() => copied.delete(key), 2200);
  } catch (error) {
    problem(error);
  }
}
export function pinDomain(domain: string) {
  const pins = state.value?.pinnedDomains ?? [];
  return run(() =>
    host.setDomainPins(
      pins.includes(domain)
        ? pins.filter((pin) => pin !== domain)
        : [...pins, domain],
    ),
  );
}
export async function rowMenu(event: MouseEvent, row: Summary) {
  event.preventDefault();
  choose(row.id);
  let record: TrafficRecord;
  try {
    record = await host.record(row.id);
  } catch (error) {
    problem(error);
    return;
  }
  if (shell.selected !== row.id || shell.route !== "traffic") return;
  const domain = rowURL(row)?.host ?? "";
  popup({ x: event.clientX, y: event.clientY }, [
    { label: "复制 URL", run: () => copy("row:" + row.id, row.url) },
    {
      label: "复制 cURL",
      disabled:
        record.tunnel || record.requestReceived.body.state !== "complete",
      run: async () => {
        try {
          await copy("row:" + row.id, await host.requestCURL(row.id));
        } catch (error) {
          problem(error);
        }
      },
    },
    ...(domain
      ? [
          {
            label: state.value?.pinnedDomains.includes(domain)
              ? "取消固定域名"
              : "固定域名",
            requiresIdle: true,
            run: () => pinDomain(domain),
          },
        ]
      : []),
  ]);
}

let controller: AbortController | undefined;
let retryTimer: ReturnType<typeof setTimeout>;
let activeSubscriptions = 0;
function disconnect() {
  clearTimeout(retryTimer);
  controller?.abort();
}
function connect() {
  disconnect();
  controller = new AbortController();
  const signal = controller.signal;
  if (metrics) activeSubscriptions++;
  void host
    .watch((batch) => {
      if (signal.aborted) return;
      traffic.connected = true;
      if (metrics) metrics.batches++;
      let regroup = batch.reset || !!batch.removed?.length;
      if (batch.reset) records.clear();
      for (const id of batch.removed ?? []) records.delete(id);
      for (const row of batch.items ?? []) {
        const old = records.get(row.id);
        if (
          !old ||
          old.url !== row.url ||
          old.clientApp?.name !== row.clientApp?.name ||
          old.clientApp?.bundleId !== row.clientApp?.bundleId ||
          failed(old) !== failed(row)
        )
          regroup = true;
        records.set(row.id, row);
      }
      if (regroup) triggerRef(sidebarRows);
      if (
        shell.selected &&
        batch.items?.some(
          (row) =>
            row.id === shell.selected &&
            row.revision > (detail.value?.revision ?? 0),
        )
      )
        void loadDetail();
      if (metrics)
        requestAnimationFrame(() =>
          remember(metrics.deliveryMs, Date.now() - batch.sentAt),
        );
    }, signal)
    .catch((error: unknown) => {
      if (!signal.aborted) {
        traffic.connected = false;
        problem(error);
      }
    })
    .finally(() => {
      if (metrics) activeSubscriptions--;
      if (!signal.aborted) {
        traffic.connected = false;
        retryTimer = setTimeout(connect, 500);
      }
    });
}
export function startTraffic() {
  connect();
  const visibility = () => {
    if (document.hidden) disconnect();
    else connect();
  };
  const focus = () => {
    if (!document.hidden && (!controller || controller.signal.aborted))
      connect();
  };
  document.addEventListener("visibilitychange", visibility);
  window.addEventListener("focus", focus);
  window.addEventListener("pagehide", disconnect, { once: true });
  return () => {
    document.removeEventListener("visibilitychange", visibility);
    window.removeEventListener("focus", focus);
    window.removeEventListener("pagehide", disconnect);
    disconnect();
  };
}
if (metrics) {
  window.addEventListener("error", (event) =>
    remember(metrics.errors, {
      message: event.message,
      file: event.filename,
      line: event.lineno,
      column: event.colno,
      stack: event.error?.stack ?? "",
    }),
  );
  window.addEventListener("unhandledrejection", (event) =>
    remember(metrics.errors, String(event.reason)),
  );
  window.trafficView = {
    metrics,
    state: () => ({
      total: records.size,
      visible: filteredIds.value.length,
      selected: shell.selected,
      ids: filteredIds.value.slice(),
      domRows: document.querySelector("#rows")?.childElementCount ?? 0,
      focused: document.activeElement?.id,
      scrollTop: traffic.scrollTop,
      detailRevision: detail.value?.revision ?? 0,
    }),
    status: () => ({ activeSubscriptions, transport: "mygo-channel" }),
  };
}
