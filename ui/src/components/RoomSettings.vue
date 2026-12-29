<script setup lang="ts">
import RoomModal from "./RoomModal.vue";
import { computed, nextTick, ref } from "vue";
import RoomPreferences from "./RoomPreferences.vue";
import { isDirectRoom } from "../state/format";
import ScheduleTiming from "./ScheduleTiming.vue";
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

defineEmits<{ retry: []; dismiss: [] }>();
const { saving, updateSettings, toggleSchedule, removeSchedule } =
  useRoomActions();

const preferences = ref<InstanceType<typeof RoomPreferences>>();
defineExpose({ focusModel: () => preferences.value?.focusModel() });
const modalSchedule = ref<View | null>(null);
function closeModal() {
  modalSchedule.value = null;
}
async function afterScheduleRemoved() {
  closeModal();
  await nextTick();
  document
    .querySelector<HTMLElement>("#room-settings .room-drawer-block")
    ?.focus();
}
const membersExpanded = ref(false);
const selectedMember = ref("");
const memberEntries = computed(() =>
  (props.room.room.members ?? [])
    .filter((m) => m.id)
    .map((m) => [m.id, m] as const)
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
);
const memberGrid = ref<HTMLElement>();
async function toggleMembers() {
  membersExpanded.value = !membersExpanded.value;
  selectedMember.value = "";
  if (membersExpanded.value) {
    await nextTick();
    memberGrid.value?.firstElementChild?.scrollIntoView({ block: "nearest" });
  }
}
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
    <header class="room-drawer-header fx between">
      <h2>{{ t("会话设置") }}</h2>
      <IconButton
        icon="x"
        :label="t('关闭会话设置')"
        @click="$emit('dismiss')"
      />
    </header>
    <div class="scroll">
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
                <ScheduleTiming :item="item" :room="room" />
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
      <section
        v-if="memberEntries.length || room.conversation"
        class="room-drawer-section room-drawer-footer"
      >
        <button
          v-if="memberEntries.length"
          id="room-members-toggle"
          type="button"
          class="room-drawer-entry fx between"
          :aria-expanded="membersExpanded"
          aria-controls="room-members"
          @click="toggleMembers"
        >
          <span>{{ t("会话成员") }}</span>
          <span class="room-drawer-entry-val t12 ink2">
            {{ t("{n} 人", { n: memberEntries.length }) }}
            <Icon name="chev" />
          </span>
        </button>
        <div
          v-if="memberEntries.length"
          id="room-members"
          v-show="membersExpanded"
        >
          <template v-if="membersExpanded">
            <div ref="memberGrid" class="room-member-grid">
              <button
                v-for="[id, person] in memberEntries"
                :key="id"
                type="button"
                class="room-member-tile col"
                :class="{
                  selected: selectedMember === id,
                  self: id === selfId,
                }"
                :title="person.name || id"
                :aria-pressed="selectedMember === id"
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
            <div
              v-if="selectedMemberPerson"
              class="room-member-card fx between"
            >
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
          </template>
        </div>
        <button
          v-if="room.conversation"
          id="room-conversation-copy"
          type="button"
          class="room-drawer-entry fx between t12"
          :title="t('点击复制会话标识')"
          @click="copy('room-conversation', room.conversation)"
        >
          <span class="fx g4">{{ t("复制会话 ID") }} <Icon name="copy" /></span>
          <span class="code t11 ink3">{{ room.conversation }}</span>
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
              afterScheduleRemoved,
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
