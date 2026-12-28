<script setup lang="ts">
import { computed, nextTick } from "vue";
import { roomExtensionId, channelName, extensionOf } from "../state/desktop";
import { useRoomActions } from "../state/room-actions";
import { shortDateTime, scheduleLabel } from "../state/format";
import { t } from "../i18n";
import type { RoomSummary, View } from "../generated/mygo";

const props = defineProps<{ items: View[]; rooms: RoomSummary[] }>();
const emit = defineEmits<{ openRoom: [id: string] }>();
const { saving, toggleSchedule, removeSchedule } = useRoomActions();

const roomsByID = computed(
  () => new Map(props.rooms.map((room) => [room.id, room])),
);

function skipWarning(item: View, target?: RoomSummary) {
  if (!item.schedule.enabled) return "";
  if (!target) return t("所属 Room 不存在，到点将跳过。");
  const ext = extensionOf(roomExtensionId(target));
  if (ext && !ext.enabled) return t("消息渠道未启用，到点将跳过。");
  if (!target.settings.automatic) return t("此会话未启用 Agent，到点将跳过。");
  return "";
}

const entries = computed(() =>
  props.items.map((item) => {
    const room = roomsByID.value.get(item.room_id);
    return { item, room, warning: skipWarning(item, room) };
  }),
);

function preview(text: string) {
  const s = text.replace(/\s+/g, " ").trim();
  return s.length > 72 ? `${s.slice(0, 72)}…` : s;
}

async function toggle(item: View, event: Event) {
  const input = event.target as HTMLInputElement;
  if (!(await toggleSchedule(item, input.checked)))
    input.checked = item.schedule.enabled;
}

function remove(item: View, event: MouseEvent) {
  const row = (event.currentTarget as HTMLElement).closest("article");
  const adjacent = row?.nextElementSibling ?? row?.previousElementSibling;
  removeSchedule(
    item,
    t("确定删除「{name}」吗？已触发的任务会继续完成。", {
      name: item.schedule.name,
    }),
    async () => {
      await nextTick();
      (
        adjacent?.querySelector<HTMLElement>("summary") ??
        document.querySelector<HTMLElement>("#room-schedules-entry")
      )?.focus();
    },
  );
}
</script>

<template>
  <div class="room-schedule-list col" @input.stop @change.stop>
    <article
      v-for="{ item, room, warning } in entries"
      :key="`${item.room_id}/${item.id}`"
      class="room-schedule-item"
      :data-schedule-id="item.id"
    >
      <div class="room-schedule-head fx between">
        <div class="room-schedule-title">
          <strong>{{ item.schedule.name }}</strong>
          <button
            v-if="room"
            class="link room-schedule-room t11 ink3"
            type="button"
            @click="emit('openRoom', item.room_id)"
          >
            {{ room.displayName }} · {{ channelName(roomExtensionId(room)) }}
          </button>
          <span v-else class="room-schedule-room t11 ink3">{{
            item.room_id
          }}</span>
        </div>
        <div class="fx g6 flex-none">
          <input
            type="checkbox"
            :checked="item.schedule.enabled"
            :disabled="saving"
            :aria-label="
              item.schedule.enabled ? t('停用定时规则') : t('启用定时规则')
            "
            @change="toggle(item, $event)"
          />
        </div>
      </div>
      <p class="t11 ink3 mt4">
        {{ scheduleLabel(item.schedule) }}
        <template v-if="!warning && item.schedule.enabled && item.next_run">
          ·
          {{
            t("下次 {time}", {
              time: shortDateTime(item.next_run, item.schedule.timezone),
            })
          }}
        </template>
        <template v-else-if="!item.schedule.enabled">
          · {{ t("已停用") }}
        </template>
      </p>
      <p v-if="warning" class="room-schedule-warn">{{ warning }}</p>
      <details class="room-schedule-detail t12">
        <summary>{{ preview(item.schedule.prompt) }}</summary>
        <p class="room-schedule-prompt">{{ item.schedule.prompt }}</p>
        <p class="t11 ink3 mt6">
          ID <code>{{ item.id }}</code>
          <template v-if="item.schedule.cron">
            · Cron <code>{{ item.schedule.cron }}</code></template
          >
        </p>
        <button
          type="button"
          class="btn danger mt6"
          :disabled="saving"
          @click="remove(item, $event)"
        >
          {{ t("删除定时规则") }}
        </button>
      </details>
    </article>
    <p v-if="!items.length" class="room-empty-state">
      {{ t("暂无定时规则。") }}
    </p>
  </div>
</template>
