<script setup lang="ts">
import { computed } from "vue";
import { channelName, extensionOf } from "../state/desktop";
import { useScheduleActions } from "../state/schedules";
import { shortDateTime } from "../state/format";
import { t } from "../i18n";
import IconButton from "./IconButton.vue";
import type { RoomSummary, View } from "../generated/mygo";

const props = defineProps<{
  items: View[];
  rooms: RoomSummary[];
}>();
const emit = defineEmits<{
  changed: [];
  openRoom: [id: string];
}>();

const { saving, toggleSchedule, removeSchedule } = useScheduleActions(() =>
  emit("changed"),
);

function keyOf(item: View) {
  return `${item.room_id}/${item.id}`;
}

const roomsByID = computed(
  () => new Map(props.rooms.map((room) => [room.id, room])),
);

function skipWarning(item: View, target?: RoomSummary) {
  if (!item.schedule.enabled) return "";
  if (!target) return t("所属 Room 不存在，到点将跳过。");
  const ext = extensionOf(target.channel);
  if (ext && !ext.enabled) return t("消息渠道未启用，到点将跳过。");
  if (!target.settings.automatic) return t("Room 未开启自动处理，到点将跳过。");
  return "";
}

const entries = computed(() =>
  props.items.map((item) => {
    const room = roomsByID.value.get(item.room_id);
    return { item, room, warning: skipWarning(item, room) };
  }),
);

function preview(text: string) {
  const single = text.replace(/\s+/g, " ").trim();
  return single.length > 72 ? `${single.slice(0, 72)}…` : single;
}

async function toggle(item: View, event: Event) {
  const input = event.target as HTMLInputElement;
  if (!(await toggleSchedule(item, input.checked)))
    input.checked = item.schedule.enabled;
}

function remove(item: View) {
  removeSchedule(
    item,
    t("确定删除「{name}」吗？已触发的任务会继续完成。", {
      name: item.schedule.name,
    }),
  );
}
</script>

<template>
  <div class="room-schedule-list" @input.stop @change.stop>
    <article
      v-for="{ item, room, warning } in entries"
      :key="keyOf(item)"
      class="room-schedule-item"
      :data-schedule-id="item.id"
    >
      <div class="room-schedule-head">
        <div class="room-schedule-title">
          <strong>{{ item.schedule.name }}</strong>
          <button
            v-if="room"
            class="link room-schedule-room"
            type="button"
            @click="emit('openRoom', item.room_id)"
          >
            {{ room.displayName }} ·
            {{ channelName(room.channel) }}
          </button>
          <span v-else class="room-schedule-room">
            {{ item.room_id }}
          </span>
        </div>
        <div class="room-schedule-actions">
          <input
            type="checkbox"
            :checked="item.schedule.enabled"
            :disabled="saving"
            :aria-label="
              item.schedule.enabled ? t('停用定时规则') : t('启用定时规则')
            "
            @change="toggle(item, $event)"
          />
          <IconButton
            :disabled="saving"
            icon="x"
            :label="t('删除定时规则')"
            @click="remove(item)"
          />
        </div>
      </div>
      <p class="room-schedule-meta">
        <template v-if="item.schedule.cron">
          <code>{{ item.schedule.cron }}</code>
          <span v-if="item.schedule.timezone">
            · {{ item.schedule.timezone }}
          </span>
        </template>
        <template v-else-if="item.schedule.at">
          {{ t("单次 {time}", { time: shortDateTime(item.schedule.at) }) }}
        </template>
        <template v-if="item.schedule.enabled && item.next_run">
          · {{ t("下次 {time}", { time: shortDateTime(item.next_run) }) }}
        </template>
        <template v-else-if="!item.schedule.enabled">
          · {{ t("已停用") }}
        </template>
      </p>
      <p v-if="warning" class="room-schedule-warn">
        {{ warning }}
      </p>
      <details class="room-schedule-detail">
        <summary>{{ preview(item.schedule.prompt) }}</summary>
        <p class="room-schedule-prompt">{{ item.schedule.prompt }}</p>
        <p class="room-schedule-id">
          ID <code>{{ item.id }}</code>
        </p>
      </details>
    </article>
    <p v-if="!items.length" class="room-empty-state">
      {{ t("暂无定时规则。") }}
    </p>
  </div>
</template>
