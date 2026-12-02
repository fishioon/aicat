<script setup lang="ts">
import { ref } from "vue";
import { host } from "../host";
import { confirmDestructive, problem, say, state } from "../state/desktop";
import { locale, t } from "../i18n";
import Icon from "./Icon.vue";
import type { RoomSummary, View } from "../generated/mygo";

const props = defineProps<{
  items: View[];
  rooms?: RoomSummary[];
  room?: RoomSummary;
  showRoom?: boolean;
}>();
const emit = defineEmits<{
  changed: [];
  openRoom: [id: string];
}>();

const busyKey = ref("");

function keyOf(item: View) {
  return `${item.room_id}/${item.id}`;
}

function resolveRoom(roomId: string) {
  if (props.room?.id === roomId) return props.room;
  return props.rooms?.find((item) => item.id === roomId);
}

function roomLabel(roomId: string) {
  const target = resolveRoom(roomId);
  if (!target) return roomId;
  return (
    target.settings.name || target.presentation.name || target.conversation
  );
}

function channelName(id: string) {
  return state.value?.extensions.find((item) => item.id === id)?.name ?? id;
}

function skipWarning(item: View) {
  if (!item.schedule.enabled) return "";
  const target = resolveRoom(item.room_id);
  if (!target) return t("所属 Room 不存在，到点将跳过。");
  const ext = state.value?.extensions.find((x) => x.id === target.channel);
  if (ext && !ext.enabled) return t("消息渠道未启用，到点将跳过。");
  if (!target.settings.automatic) return t("Room 未开启自动处理，到点将跳过。");
  return "";
}

function formatTime(value: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString(locale.value, {
    month: "numeric",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

function preview(text: string) {
  const single = text.replace(/\s+/g, " ").trim();
  return single.length > 72 ? `${single.slice(0, 72)}…` : single;
}

async function toggle(item: View, event: Event) {
  const input = event.target as HTMLInputElement;
  const enabled = input.checked;
  const k = keyOf(item);
  if (busyKey.value) {
    input.checked = item.schedule.enabled;
    return;
  }
  busyKey.value = k;
  try {
    await host.setScheduleEnabled(item.room_id, item.id, enabled);
    say(enabled ? t("定时规则已启用") : t("定时规则已停用"));
    emit("changed");
  } catch (e) {
    input.checked = item.schedule.enabled;
    problem(e);
  } finally {
    busyKey.value = "";
  }
}

function remove(item: View) {
  if (busyKey.value) return;
  confirmDestructive(
    t("删除定时规则"),
    t("确定删除「{name}」吗？已触发的任务会继续完成。", {
      name: item.schedule.name,
    }),
    async () => {
      const k = keyOf(item);
      busyKey.value = k;
      try {
        await host.deleteSchedule(item.room_id, item.id);
        say(t("定时规则已删除"));
        emit("changed");
      } catch (e) {
        problem(e);
      } finally {
        busyKey.value = "";
      }
    },
  );
}
</script>

<template>
  <div class="room-schedule-list" @input.stop @change.stop>
    <article
      v-for="item in items"
      :key="keyOf(item)"
      class="room-schedule-item"
      :data-schedule-id="item.id"
    >
      <div class="room-schedule-head">
        <div class="room-schedule-title">
          <strong>{{ item.schedule.name }}</strong>
          <button
            v-if="showRoom && resolveRoom(item.room_id)"
            class="link room-schedule-room"
            type="button"
            @click="emit('openRoom', item.room_id)"
          >
            {{ roomLabel(item.room_id) }} ·
            {{ channelName(resolveRoom(item.room_id)!.channel) }}
          </button>
          <span v-else-if="showRoom" class="room-schedule-room">
            {{ item.room_id }}
          </span>
        </div>
        <div class="room-schedule-actions">
          <input
            type="checkbox"
            :checked="item.schedule.enabled"
            :disabled="busyKey === keyOf(item)"
            :aria-label="
              item.schedule.enabled ? t('停用定时规则') : t('启用定时规则')
            "
            @change="toggle(item, $event)"
          />
          <button
            class="icon-btn"
            type="button"
            :disabled="busyKey === keyOf(item)"
            :aria-label="t('删除定时规则')"
            :title="t('删除定时规则')"
            @click="remove(item)"
          >
            <Icon name="x" />
          </button>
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
          {{ t("单次 {time}", { time: formatTime(item.schedule.at) }) }}
        </template>
        <template v-if="item.schedule.enabled && item.next_run">
          · {{ t("下次 {time}", { time: formatTime(item.next_run) }) }}
        </template>
        <template v-else-if="!item.schedule.enabled">
          · {{ t("已停用") }}
        </template>
      </p>
      <p v-if="skipWarning(item)" class="room-schedule-warn">
        {{ skipWarning(item) }}
      </p>
      <details class="room-schedule-detail">
        <summary>{{ preview(item.schedule.prompt) }}</summary>
        <p class="room-schedule-prompt">{{ item.schedule.prompt }}</p>
        <p class="room-schedule-id">
          ID <code>{{ item.id }}</code>
        </p>
      </details>
    </article>
    <p
      v-if="!items.length"
      :class="showRoom ? 'room-empty-state' : 'room-help'"
    >
      {{ t("暂无定时规则。") }}
    </p>
  </div>
</template>
