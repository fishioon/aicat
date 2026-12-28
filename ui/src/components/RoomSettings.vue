<script setup lang="ts">
import RoomModal from "./RoomModal.vue";
import { computed, ref } from "vue";
import RoomPreferences from "./RoomPreferences.vue";
import { isDirectRoom, scheduleLabel } from "../state/format";
import { useRoomActions } from "../state/room-actions";
import { copy } from "../state/traffic";
import { t } from "../i18n";
import ToggleSwitch from "./ToggleSwitch.vue";
import Icon from "./Icon.vue";
import IconButton from "./IconButton.vue";
import type { RoomPatch, RoomSummary, View } from "../generated/mygo";

const props = defineProps<{
  room: RoomSummary;
  schedules: View[];
  loadingSchedules: boolean;
  schedulesError: string;
  selfId?: string;
}>();

defineEmits<{ retry: [] }>();
const { saving, updateSettings, toggleSchedule, removeSchedule } =
  useRoomActions();

const preferences = ref<InstanceType<typeof RoomPreferences>>();
defineExpose({ focusModel: () => preferences.value?.focusModel() });
const modalSchedule = ref<View | null>(null);
function closeModal() {
  modalSchedule.value = null;
}
const membersExpanded = ref(false);
const selectedMember = ref("");
const memberEntries = computed(() =>
  (props.room.room.members ?? [])
    .filter((m) => m.id)
    .map((m) => [m.id, m] as const)
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
);
const visibleMembers = computed(() =>
  membersExpanded.value ? memberEntries.value : memberEntries.value.slice(0, 8),
);
const selectedMemberPerson = computed(() =>
  selectedMember.value
    ? (props.room.room.members ?? []).find((m) => m.id === selectedMember.value)
    : undefined,
);
const memberInitial = (name: string) =>
  name.startsWith("ai.") && name.length > 3
    ? name.slice(3, 5).toUpperCase()
    : name.slice(0, 1) || "?";

const scheduleSpec = ({ schedule: s }: View) =>
  s.cron ? (s.timezone ? `${s.cron} · ${s.timezone}` : s.cron) : s.at || "";

const patchSettings = (patch: RoomPatch, message: string) =>
  updateSettings(props.room.id, patch, message);
</script>
<template>
  <aside id="room-settings" class="room-drawer col" :aria-label="t('会话设置')">
    <div class="scroll">
      <section v-if="memberEntries.length" class="room-drawer-section">
        <div class="room-member-grid">
          <button
            v-for="[id, person] in visibleMembers"
            :key="id"
            type="button"
            class="room-member-tile col"
            :class="{ selected: selectedMember === id, self: id === selfId }"
            :title="person.name || id"
            @click="selectedMember = selectedMember === id ? '' : id"
          >
            <span class="room-member-avatar">{{
              memberInitial(person.name || id)
            }}</span>
            <span class="room-member-name trunc t11 ink3">{{
              person.name || id
            }}</span>
          </button>
        </div>
        <div v-if="selectedMemberPerson" class="room-member-card fx between">
          <div class="room-member-card-info col min0">
            <strong class="fx g6">
              {{ selectedMemberPerson.name || selectedMember }}
              <span
                v-if="selectedMember === selfId"
                class="room-pill primary"
                >{{ t("自己") }}</span
              >
            </strong>
            <button
              type="button"
              class="room-member-id code trunc t11 ink3"
              :title="t('点击复制')"
              @click="copy('member-id', selectedMember)"
            >
              from: {{ selectedMember }}
            </button>
          </div>
          <IconButton
            icon="x"
            hide-title
            :label="t('关闭')"
            @click="selectedMember = ''"
          />
        </div>
        <button
          v-if="memberEntries.length > 8"
          type="button"
          class="room-drawer-more t11 ink3"
          @click="membersExpanded = !membersExpanded"
        >
          {{
            membersExpanded
              ? t("收起成员列表")
              : t("查看全部 {n} 位成员", { n: memberEntries.length })
          }}
        </button>
      </section>

      <RoomPreferences
        ref="preferences"
        :source="room"
        :direct="isDirectRoom(room)"
        prefix="room"
        :saving="saving"
        :save="patchSettings"
      >
        <section
          v-if="schedules.length || schedulesError || loadingSchedules"
          id="room-schedules"
          class="room-drawer-section"
        >
          <div class="room-drawer-heading-row fx between">
            <h2 class="room-drawer-heading t11 ink2">{{ t("定时规则") }}</h2>
            <span v-if="schedules.length" class="t11 ink3 num">{{
              t("{n} 条", { n: schedules.length })
            }}</span>
          </div>
          <p v-if="schedulesError" class="room-error wrap" role="alert">
            {{ schedulesError }}
            <button class="link" @click="$emit('retry')">
              {{ t("重新加载") }}
            </button>
          </p>
          <div v-if="schedules.length" class="col g8">
            <div
              v-for="item in schedules"
              :key="item.id"
              class="room-drawer-schedule-card fx between"
            >
              <button
                type="button"
                class="room-drawer-schedule-info flex-1 min0"
                @click="modalSchedule = item"
              >
                <strong class="trunc">{{ item.schedule.name }}</strong>
                <span class="code trunc t11 ink3 mt2">{{
                  scheduleLabel(item.schedule)
                }}</span>
              </button>
              <ToggleSwitch
                :label="item.schedule.name"
                :checked="item.schedule.enabled"
                :disabled="saving"
                @change="toggleSchedule(item, $event)"
              />
            </div>
          </div>
          <p v-else-if="loadingSchedules" class="t11 ink3">
            {{ t("正在加载…") }}
          </p>
        </section>
      </RoomPreferences>
      <section v-if="room.conversation" class="room-drawer-section">
        <h2 class="room-drawer-heading t11 ink2">{{ t("会话 ID") }}</h2>
        <button
          id="room-conversation-copy"
          type="button"
          class="room-member-id code wrap t11 ink2"
          :title="t('点击复制会话标识')"
          @click="copy('room-conversation', room.conversation)"
        >
          {{ room.conversation }} <Icon name="copy" />
        </button>
      </section>
    </div>
    <RoomModal
      v-if="modalSchedule"
      :title="modalSchedule.schedule.name || t('定时规则')"
      @dismiss="closeModal"
    >
      <p class="t11 ink3 code wrap">
        {{ scheduleSpec(modalSchedule) }} · ID {{ modalSchedule.id }}
      </p>
      <div class="room-modal-prompt sel-text">
        {{ modalSchedule.schedule.prompt }}
      </div>
      <template #actions>
        <button
          type="button"
          class="btn danger"
          :disabled="saving"
          @click="
            removeSchedule(
              modalSchedule,
              t('确定删除「{name}」吗？已触发的任务会继续完成。', {
                name: modalSchedule.schedule.name,
              }),
              closeModal,
            )
          "
        >
          {{ t("删除") }}
        </button>
        <button type="button" class="btn" @click="closeModal">
          {{ t("关闭") }}
        </button>
      </template>
    </RoomModal>
  </aside>
</template>
