import { computed } from "vue";
import { sidebarRows, appKey, failed, rowURL } from "./traffic";
import { shell, state, type TrafficFilter } from "./desktop";
import { t } from "../i18n";

interface FilterItem {
  key: string;
  label: string;
  count: number;
  errors: number;
}
interface FilterGroup {
  key: NonNullable<TrafficFilter>["group"];
  title: string;
  items: FilterItem[];
}
function tally(
  items: Map<string, FilterItem>,
  key: string,
  label: string,
  error: boolean,
) {
  const item = items.get(key);
  if (item) {
    item.count++;
    if (error) item.errors++;
  } else items.set(key, { key, label, count: 1, errors: Number(error) });
}
const sorted = (items: Map<string, FilterItem>) =>
  [...items.values()].sort((a, b) => a.label.localeCompare(b.label));

export const groups = computed<FilterGroup[]>((previous) => {
  if (shell.route !== "traffic") return previous ?? [];
  const hosts = new Map<string, FilterItem>();
  const apps = new Map<string, FilterItem>();
  for (const row of sidebarRows.value.values()) {
    const host = rowURL(row)?.host;
    const error = failed(row);
    if (host) tally(hosts, host, host, error);
    tally(apps, appKey(row), row.clientApp?.name ?? t("未知应用"), error);
  }
  const pins = (state.value?.pinnedDomains ?? []).map(
    (key) => hosts.get(key) ?? { key, label: key, count: 0, errors: 0 },
  );
  return [
    { key: "pins", title: "固定", items: pins },
    { key: "domains", title: "域名", items: sorted(hosts) },
    { key: "apps", title: "应用", items: sorted(apps) },
  ];
});
