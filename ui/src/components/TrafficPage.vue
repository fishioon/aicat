<script setup lang="ts">
import {
  computed,
  ref,
  watch,
  onMounted,
  onUnmounted,
  onUpdated,
  onBeforeUpdate,
  nextTick,
} from "vue";
import {
  shell,
  state,
  busy,
  navigate,
  run,
  confirmDestructive,
  proxyAddress,
  popup,
} from "../state/desktop";
import {
  records,
  filteredIds,
  recordCount,
  detail,
  detailError,
  loadDetail,
  traffic,
  metrics,
  remember,
  choose,
  clearTraffic,
  clearing,
  rowMenu,
  rowURL,
  copied,
  copy,
  startTraffic,
} from "../state/traffic";
import { dot, status, type, duration, size, reasons } from "../state/format";
import { host } from "../host";
import { useFollowLatest } from "../state/follow-latest";
import { t } from "../i18n";
import PageEmpty from "./PageEmpty.vue";
import SearchField from "./SearchField.vue";
import MainHeader from "./MainHeader.vue";
import IconButton from "./IconButton.vue";
import Icon from "./Icon.vue";
import Inspector from "./Inspector.vue";
import Splitter from "./Splitter.vue";
import TrafficSidebar from "./TrafficSidebar.vue";
import TunnelView from "./TunnelView.vue";

const searchShortcut = /Mac/i.test(navigator.platform) ? "⌘K" : "Ctrl+K";
const ROW = 28;
const recordingAction = computed(() =>
  state.value?.recording
    ? "暂停采集"
    : state.value?.captureStarted
      ? "继续采集"
      : "开始采集",
);
const viewport = ref<HTMLElement>();
const viewportHeight = ref(340);
const filtered = computed(() =>
  shell.route === "traffic" ? filteredIds.value : [],
);
const follow = useFollowLatest(viewport, filtered, () => {
  traffic.scrollTop = viewport.value?.scrollTop ?? 0;
  viewportHeight.value = viewport.value?.clientHeight ?? 0;
});
const listHeight = ref(45);
const requestWidth = ref(50);
const first = computed(() =>
  Math.max(0, Math.floor(traffic.scrollTop / ROW) - 6),
);
const visible = computed(() =>
  filtered.value
    .slice(
      first.value,
      Math.ceil((traffic.scrollTop + viewportHeight.value) / ROW) + 6,
    )
    .map((id) => {
      const row = records.get(id)!;
      return {
        row,
        url: urlParts(row.url, rowURL(row)),
        indicator: dot(row),
        response: status(row),
      };
    }),
);
watch(
  () => [shell.route, shell.query, shell.trafficFilter],
  () => {
    follow.resetPosition();
    traffic.scrollTop = 0;
  },
);
let stop: () => void;
onMounted(() => (stop = startTraffic()));
onUnmounted(() => stop?.());
const sampling = metrics;
if (sampling) {
  let started = performance.now();
  onBeforeUpdate(() => (started = performance.now()));
  onUpdated(() => {
    sampling.rowsRendered++;
    sampling.maxRowsInDOM = Math.max(
      sampling.maxRowsInDOM,
      visible.value.length,
    );
    remember(sampling.renderMs, performance.now() - started);
  });
}

function urlParts(url: string, parsed: URL | null | undefined) {
  if (!parsed) return { host: url, path: "" };
  const origin = parsed.protocol + "//" + parsed.host;
  return parsed.username || parsed.password || !url.startsWith(origin)
    ? { host: url, path: "" }
    : { host: parsed.host, path: url.slice(origin.length) };
}
const filteredOut = computed(() => !!(shell.query || shell.trafficFilter));
const cannotClear = computed(
  () => clearing.value || (!recordCount.value && !filteredOut.value),
);
const clearLabel = computed(() =>
  filteredOut.value
    ? recordCount.value
      ? t("清空全部 {n} 条…", { n: recordCount.value })
      : t("重置筛选")
    : t("清空"),
);
const exportLabel = computed(() =>
  filteredOut.value
    ? t("导出 {n} 条", { n: filtered.value.length })
    : t("导出为 JSON"),
);
function requestClear() {
  if (!filteredOut.value) return clearTraffic();
  if (!recordCount.value) {
    shell.query = "";
    shell.trafficFilter = null;
    return;
  }
  confirmDestructive(
    t("清空全部 {n} 条请求？", { n: recordCount.value }),
    t("当前显示 {n} 条。清空会删除全部采集记录和正文，包括筛选隐藏的请求。", {
      n: filtered.value.length,
    }),
    clearTraffic,
    t("清空全部"),
  );
}
function exportRecords() {
  if (filtered.value.length)
    return run(() => host.exportTraffic(filtered.value));
}
function showTrafficActions(event: MouseEvent) {
  popup(event.currentTarget as Element, [
    { label: clearLabel.value, disabled: cannotClear.value, run: requestClear },
    {
      label: exportLabel.value,
      disabled: !filtered.value.length,
      requiresIdle: true,
      run: exportRecords,
    },
  ]);
}
const curl = computed(
  () => `curl --proxy http://${proxyAddress()} https://example.com`,
);
const open = computed(() => !!shell.selected);
const summary = computed(() =>
  detail.value?.id === shell.selected ? detail.value : null,
);
const summaryMeta = computed(() => {
  const s = summary.value;
  return s
    ? [
        s.clientApp?.name,
        type(s),
        duration(s),
        s.tunnel ? "" : size(s.responseBytes),
      ]
        .filter(Boolean)
        .join("　")
    : "";
});

async function key(event: KeyboardEvent) {
  const rows = filtered.value;
  if (!rows.length) return;
  const i = rows.indexOf(shell.selected);
  const target = {
    ArrowDown: i < 0 ? 0 : Math.min(i + 1, rows.length - 1),
    ArrowUp: i < 0 ? 0 : Math.max(i - 1, 0),
    Home: 0,
    End: rows.length - 1,
  }[event.key];
  if (target === undefined) return;
  event.preventDefault();
  if (i < 0) choose(rows[target]);
  else shell.selected = rows[target];
  await nextTick();
  const box = viewport.value!,
    top = target * ROW,
    bottom = top + ROW;
  if (top < box.scrollTop) box.scrollTop = top;
  else if (bottom > box.scrollTop + box.clientHeight)
    box.scrollTop = bottom - box.clientHeight;
}
</script>
<template>
  <div class="split">
    <TrafficSidebar />
    <section id="traffic-page" class="main tr" :class="{ open }">
      <MainHeader class="tools toolbar">
        <template #leading
          ><SearchField
            id="search"
            v-model="shell.query"
            class="traffic-header-search"
            :label="t('搜索 URL')"
            :shortcut="searchShortcut"
        /></template>
        <template #actions>
          <button
            id="recording"
            :aria-label="t(recordingAction)"
            :title="t(recordingAction)"
            class="btn"
            :disabled="busy || !state?.trafficEnabled"
            @click="run(() => host.setRecording(!state?.recording))"
          >
            <Icon :name="state?.recording ? 'pause' : 'play'" /><span
              id="recording-label"
              >{{ t(recordingAction) }}</span
            >
          </button>
          <button
            id="export"
            type="button"
            :class="filteredOut ? 'btn' : 'icon-btn'"
            :disabled="busy || !filtered.length"
            :title="t('导出为 JSON')"
            :aria-label="exportLabel"
            @click="exportRecords"
          >
            <Icon name="down" /><span v-if="filteredOut">{{
              exportLabel
            }}</span>
          </button>
          <button
            id="clear"
            type="button"
            class="btn"
            :disabled="cannotClear"
            :aria-busy="clearing"
            @click="requestClear"
          >
            {{ clearLabel }}
          </button>
          <IconButton
            id="traffic-actions"
            icon="more"
            aria-haspopup="menu"
            :label="t('更多操作')"
            @click="showTrafficActions"
          />
        </template>
      </MainHeader>
      <div class="tr-body">
        <section
          class="listwrap table-area"
          :style="open ? { height: listHeight + '%' } : {}"
        >
          <div class="cols thead table-head" aria-hidden="true">
            <span></span><span>#</span><span>URL</span
            ><span class="opt">{{ t("应用", {}, "column") }}</span
            ><span>{{ t("方法") }}</span
            ><span>{{ t("状态") }}</span
            ><span class="opt">{{ t("类型") }}</span
            ><span class="opt r">{{ t("耗时") }}</span
            ><span class="opt r">{{ t("大小") }}</span>
          </div>
          <div
            id="rows-viewport"
            ref="viewport"
            tabindex="0"
            role="grid"
            :aria-label="t('流量列表')"
            @scroll.passive="follow.scroll"
            @keydown="key"
          >
            <div
              id="rows-space"
              :style="{ height: filtered.length * ROW + 'px' }"
            >
              <div
                id="rows"
                :style="{ transform: `translateY(${first * ROW}px)` }"
              >
                <div
                  v-for="({ row, url, indicator, response }, index) in visible"
                  :key="row.id"
                  class="cols traffic-row"
                  :data-id="row.id"
                  :data-stripe="(first + index) % 2 === 1"
                  role="row"
                  :aria-selected="row.id === shell.selected"
                  :title="row.url"
                  @click="choose(row.id)"
                  @contextmenu="rowMenu($event, row)"
                >
                  <span aria-hidden="true"
                    ><i
                      class="sd"
                      :class="indicator === 'run' ? 'spin' : indicator"
                    ></i></span
                  ><span class="num dim id">{{ row.id }}</span
                  ><span class="url"
                    >{{ url.host }}<span class="path">{{ url.path }}</span
                    ><span v-if="copied.has('row:' + row.id)" class="copied">{{
                      t("已复制")
                    }}</span></span
                  ><span class="opt">{{ row.clientApp?.name ?? "" }}</span
                  ><span class="method">{{ row.method }}</span
                  ><span class="status" :class="response.kind"
                    ><span :class="{ num: !!row.statusCode }">{{
                      response.text
                    }}</span></span
                  ><span class="opt dim">{{ type(row) }}</span
                  ><span class="opt r num duration">{{ duration(row) }}</span
                  ><span class="opt r num size">{{
                    row.tunnel || row.state === "request"
                      ? ""
                      : size(row.responseBytes)
                  }}</span>
                </div>
              </div>
            </div>
            <template v-if="!filtered.length">
              <PageEmpty
                v-if="recordCount"
                id="list-empty"
                hide-mark
                :title="t('没有符合条件的请求')"
                :description="
                  t('共 {n} 个请求，都被当前的搜索或筛选排除了。', {
                    n: recordCount,
                  })
                "
              >
                <button
                  v-if="filteredOut"
                  id="reset-filters"
                  class="btn"
                  @click="navigate('traffic', { query: '' })"
                >
                  {{ t("清除筛选") }}
                </button>
              </PageEmpty>
              <PageEmpty
                v-else-if="!state?.recording"
                id="list-empty"
                :title="
                  t(state?.captureStarted ? '采集已暂停' : '尚未开始采集')
                "
                :description="
                  state?.captureStarted
                    ? t('代理仍在转发请求，只是不再记录。')
                    : t('开始采集后，经过代理的请求会显示在这里。')
                "
              >
                <button
                  class="btn primary"
                  :disabled="busy || !state?.trafficEnabled"
                  @click="run(() => host.setRecording(true))"
                >
                  {{ t(recordingAction) }}
                </button>
              </PageEmpty>
              <PageEmpty
                v-else
                id="list-empty"
                :title="t('还没有请求经过网关')"
                :description="
                  t(
                    '让客户端使用 AICat 的代理地址，或复制下面的命令发送测试请求。',
                  )
                "
              >
                <div class="copyline">
                  <code>{{ curl }}</code><IconButton
                    icon="copy"
                    hide-title
                    :label="t('复制命令')"
                    @click="copy('curl', curl)"
                  />
                </div>
              </PageEmpty>
            </template>
          </div>
        </section>
        <template v-if="open">
          <Splitter
            id="list-split"
            axis="y"
            container="#traffic-page .tr-body"
            v-model="listHeight"
            :label="t('调整列表和详情高度')"
          />
          <section id="details" class="insp">
            <div class="sum" id="detail-title">
              <template v-if="summary"
                ><span class="m">{{ summary.method }}</span
                ><span class="st"
                  ><i
                    class="sd"
                    :class="dot(summary) === 'run' ? 'spin' : dot(summary)"
                  ></i
                  ><span :class="status(summary).kind"
                    >{{ status(summary).text
                    }}{{
                      summary.statusCode && reasons[summary.statusCode]
                        ? " " + reasons[summary.statusCode]
                        : ""
                    }}</span
                  ></span
                ><span class="url" :title="summary.url">{{ summary.url }}</span
                ><span class="meta">{{ summaryMeta }}</span></template
              ><template v-else>
                <span class="meta">{{
                  detailError || `#${shell.selected} · ${t("正在读取…")}`
                }}</span>
                <button
                  v-if="detailError"
                  id="retry-detail"
                  class="btn"
                  @click="loadDetail"
                >
                  {{ t("重试") }}
                </button>
              </template>
            </div>
            <div class="panes inspectors">
              <Inspector
                side="request"
                :record="summary"
                :style="{ width: requestWidth + '%' }"
              /><Splitter
                id="detail-split"
                axis="x"
                container=".inspectors"
                v-model="requestWidth"
                :label="t('调整请求和响应宽度')"
              /><TunnelView v-if="summary?.tunnel" :record="summary" />
              <Inspector v-else side="response" :record="summary" />
            </div>
          </section>
        </template>
      </div>
      <footer class="foot">
        <span
          id="connection"
          class="state"
          :class="
            !traffic.connected ? 'warn' : state?.recording ? 'ok' : 'idle'
          "
          >{{
            t(
              !traffic.connected
                ? "正在重新连接…"
                : state?.recording
                  ? "正在采集"
                  : state?.captureStarted
                    ? "已暂停，代理继续转发"
                    : "未开始采集，代理继续转发",
            )
          }}</span
        >
        <span id="count"
          ><span class="num">{{ recordCount }}</span> {{ t("个请求")
          }}<template v-if="filtered.length !== recordCount"
            >{{ t("，显示") }} <span class="num">{{ filtered.length }}</span>
            {{ t("个") }}</template
          ></span
        >
        <span class="grow"></span>
        <label class="follow-latest">
          <input
            id="traffic-follow-latest"
            type="checkbox"
            :checked="follow.following.value"
            @change="follow.toggle"
          />{{ t("跟随最新") }}
        </label>
        <span id="selection">{{
          shell.selected
            ? t("Esc 取消选择")
            : filtered.length
              ? t("↑ ↓ 选择请求")
              : ""
        }}</span>
      </footer>
    </section>
  </div>
</template>
