<script setup lang="ts">
import { computed, ref, watch } from "vue";
import {
  roomExtensionId,
  channelName,
  navigate,
  shell,
} from "../state/desktop";
import { messageTypeLabel, roomMode, roomModeText } from "../state/format";
import { locale, t } from "../i18n";
import type { RoomSummary } from "../generated/mygo";
import SidebarPanel from "./SidebarPanel.vue";
import IconButton from "./IconButton.vue";
import Icon from "./Icon.vue";
import RoomChannelFilter from "./RoomChannelFilter.vue";
import RoomChannelIcon from "./RoomChannelIcon.vue";

const props = defineProps<{ rooms: RoomSummary[]; scheduleCount: number }>();
defineEmits<{ choose: [id: string]; schedules: [] }>();
const panel = ref<InstanceType<typeof SidebarPanel>>();
const query = ref("");
const selected = ref<string[]>([]);
watch([query, selected], () => panel.value?.scrollToTop());

const searched = computed(() => {
  const term = query.value.trim().toLocaleLowerCase();
  if (!term) return props.rooms;
  return props.rooms.filter((item) =>
    [item.displayName, item.conversation, item.id].some((value) =>
      value.toLocaleLowerCase().includes(term),
    ),
  );
});
const channels = computed(() => {
  const counts = new Map<string, number>();
  for (const item of props.rooms) counts.set(roomExtensionId(item), 0);
  for (const item of searched.value)
    counts.set(roomExtensionId(item), counts.get(roomExtensionId(item))! + 1);
  return Array.from(counts, ([id, count]) => ({
    id,
    count,
    name: channelName(id),
  })).sort((a, b) => a.name.localeCompare(b.name));
});
const filteredRooms = computed(() =>
  selected.value.length
    ? searched.value.filter((item) =>
        selected.value.includes(roomExtensionId(item)),
      )
    : searched.value,
);

const tooltipTime = computed(
  () =>
    new Intl.DateTimeFormat(locale.value, {
      dateStyle: "medium",
      timeStyle: "short",
    }),
);

function roomPreview(item: RoomSummary) {
  return (
    item.lastMessage.trim() ||
    (item.lastMessageType ? messageTypeLabel(item.lastMessageType) : "—")
  );
}

function roomTime(value: string) {
  const date = new Date(value);
  const today = new Date();
  if (date.toDateString() === today.toDateString())
    return date.toTimeString().slice(0, 5);
  today.setDate(today.getDate() - 1);
  if (date.toDateString() === today.toDateString()) return t("昨天");
  return [date.getMonth() + 1, date.getDate()]
    .map((n) => String(n).padStart(2, "0"))
    .join("/");
}

function addChannel() {
  shell.customInstallOpen = false;
  shell.httpChannelAddOpen = false;
  navigate("extensions", {
    extensionQuery: "",
    extensionCategory: "channel",
    extensionSource: "all",
    extension: "",
  });
}
</script>
<template>
  <SidebarPanel
    ref="panel"
    v-model:query="query"
    :search="{ id: 'room-search', label: t('搜索 Room') }"
    :heading="t('消息')"
    class="room-sidebar"
    id="module-sidebar"
    :aria-label="t('Room 列表')"
  >
    <template #actions>
      <IconButton
        id="room-add-channel"
        icon="plus"
        :label="t('添加消息渠道')"
        @click="addChannel"
      />
    </template>

    <template v-if="rooms.length" #filters>
      <RoomChannelFilter
        v-model="selected"
        :channels="channels"
        :total="searched.length"
      />
    </template>

    <button
      v-for="item in filteredRooms"
      :key="item.id"
      type="button"
      class="side-item room-item"
      :data-room-id="item.id"
      :aria-current="
        !shell.schedulesOpen && shell.room === item.id ? 'true' : undefined
      "
      :title="
        [
          item.displayName,
          channelName(roomExtensionId(item)),
          tooltipTime.format(new Date(item.updatedAt)),
          roomPreview(item),
        ].join('\n')
      "
      @click="$emit('choose', item.id)"
    >
      <span class="room-line">
        <span class="room-name">{{ item.displayName }}</span>
        <i
          v-if="roomMode(item) !== 'automatic'"
          class="side-dot"
          :class="{ proactive: roomMode(item) === 'proactive' }"
          :title="roomModeText(item)"
          :aria-label="roomModeText(item)"
          role="img"
        ></i>
        <time :datetime="item.updatedAt">{{ roomTime(item.updatedAt) }}</time>
      </span>
      <span class="room-line room-preview">
        <RoomChannelIcon
          v-if="selected.length !== 1"
          :channel="roomExtensionId(item)"
        />
        <span class="room-summary">{{ roomPreview(item) }}</span>
      </span>
    </button>
    <p v-if="!filteredRooms.length" class="room-empty-list">
      {{
        rooms.length
          ? t("没有匹配的 Room")
          : t("渠道收到消息后，Room 会显示在这里。")
      }}
      <button
        v-if="!rooms.length"
        class="btn primary"
        id="room-empty-add-channel"
        @click="addChannel"
      >
        {{ t("添加消息渠道") }}
      </button>
      <button v-else-if="searched.length" class="link" @click="selected = []">
        {{ t("查看全部渠道（{n}）", { n: searched.length }) }}
      </button>
      <button v-else class="link" @click="query = ''">
        {{ t("清空搜索") }}
      </button>
    </p>

    <template #footer>
      <span aria-live="polite">{{
        t("{n} 个 Room", { n: filteredRooms.length })
      }}</span>
      <button
        class="btn ghost"
        id="room-schedules-entry"
        type="button"
        :aria-current="shell.schedulesOpen ? 'true' : undefined"
        @click="$emit('schedules')"
      >
        <Icon name="schedule" />
        <span>{{ t("定时规则") }}</span>
        <span class="room-schedules-count">{{ scheduleCount }}</span>
      </button>
    </template>
  </SidebarPanel>
</template>
<style scoped>
.room-item {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 3px;
  height: auto;
  padding: 8px 9px 9px;
  color: var(--ink);
}
.room-line {
  display: flex;
  align-items: center;
  gap: 6px;
  height: 20px;
}
.room-name,
.room-summary {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.room-name {
  font-weight: 500;
}
.room-item[aria-current] .room-name {
  font-weight: 600;
}
.room-preview,
time {
  color: var(--ink-2);
  font-weight: 400;
}
.room-preview {
  height: 17px;
  font-size: var(--t12);
}
time {
  flex: none;
  margin-left: auto;
  font-size: var(--t11);
  font-variant-numeric: tabular-nums;
}
.room-empty-list .link {
  display: block;
  margin-top: 8px;
}
.room-item:focus-visible {
  outline-offset: -2px;
}
</style>
