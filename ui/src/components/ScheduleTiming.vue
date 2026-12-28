<script setup lang="ts">
import { computed } from "vue";
import { t } from "../i18n";
import { roomExtensionId, extensionOf } from "../state/desktop";
import { shortDateTime, scheduleLabel } from "../state/format";
import type { RoomSummary, View } from "../generated/mygo";

const props = defineProps<{ item: View; room?: RoomSummary }>();
function skipWarning(item: View, target?: RoomSummary) {
  if (!item.schedule.enabled) return "";
  if (!target) return t("所属会话不存在，到点将跳过。");
  const ext = extensionOf(roomExtensionId(target));
  if (ext && !ext.enabled) return t("消息渠道未启用，到点将跳过。");
  if (!target.settings.automatic) return t("此会话未启用 Agent，到点将跳过。");
  return "";
}

const warning = computed(() => skipWarning(props.item, props.room));
</script>
<template>
  <span class="schedule-timing t11 ink2 mt4 wrap">
    <template
      v-if="
        !warning && item.schedule.enabled && item.next_run && item.schedule.cron
      "
    >
      {{
        t("下次 {time}", {
          time: shortDateTime(item.next_run, item.schedule.timezone),
        })
      }}
      ·
    </template>
    {{ scheduleLabel(item.schedule) }}
    <template v-if="!item.schedule.enabled"> · {{ t("已停用") }}</template>
  </span>
  <span v-if="warning" class="room-schedule-warn">{{ warning }}</span>
</template>
