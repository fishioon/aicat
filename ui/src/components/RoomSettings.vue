<script setup lang="ts">
import ToggleSwitch from "./ToggleSwitch.vue";
import { computed, onMounted, ref, watch } from "vue";
import { host } from "../host";
import { confirmDestructive, problem, say } from "../state/desktop";
import { copy } from "../state/traffic";
import { t } from "../i18n";
import Icon from "./Icon.vue";
import type { RoomSettings, RoomSummary, View } from "../generated/mygo";

const props = defineProps<{
  room: RoomSummary;
  schedules: View[];
  selfId?: string;
}>();
const emit = defineEmits<{ saved: []; schedulesChanged: [] }>();

const saving = ref(false);
const modelsLoading = ref(false);
const modelError = ref("");
const models = ref<Awaited<ReturnType<typeof host.listRoomModels>>>([]);
const agents = ref<Awaited<ReturnType<typeof host.listRoomAgents>>>([]);
const membersExpanded = ref(false);
const selectedMember = ref("");
const modal = ref<"" | "rules" | "prompt" | "context" | "schedule">("");
const modalSchedule = ref<View | null>(null);
const modalError = ref("");

const draftRegexEnabled = ref(false);
const draftRegexPattern = ref("");
const draftSelfEnabled = ref(false);
const draftSelfPattern = ref("");
const draftPrompt = ref("");
const draftContext = ref("{}");

const settings = computed(() => props.room.settings);
const memberEntries = computed(() =>
  Object.entries(props.room.presentation.members ?? {}).sort(([a], [b]) =>
    a < b ? -1 : a > b ? 1 : 0,
  ),
);
const visibleMembers = computed(() =>
  membersExpanded.value ? memberEntries.value : memberEntries.value.slice(0, 8),
);
const selectedMemberPerson = computed(() =>
  selectedMember.value
    ? props.room.presentation.members?.[selectedMember.value]
    : undefined,
);
const modelMissing = computed(
  () =>
    settings.value.model &&
    !models.value.some((m) => m.model === settings.value.model),
);
const ruleSummary = computed(() => {
  const parts: string[] = [];
  if (settings.value.trigger.regex.enabled)
    parts.push(settings.value.trigger.regex.pattern || t("已开启"));
  if (settings.value.trigger.self.enabled)
    parts.push(
      t("自己: {pattern}", {
        pattern: settings.value.trigger.self.pattern || t("已开启"),
      }),
    );
  return parts.length ? parts.join(" · ") : t("未开启");
});
const contextCount = computed(
  () => Object.keys(settings.value.context ?? {}).length,
);

function memberInitial(name: string) {
  if (name.startsWith("ai.") && name.length > 3)
    return name.slice(3, 5).toUpperCase();
  return name.slice(0, 1) || "?";
}

function scheduleSpec(item: View) {
  if (item.schedule.cron) {
    return item.schedule.timezone
      ? `${item.schedule.cron} · ${item.schedule.timezone}`
      : item.schedule.cron;
  }
  return item.schedule.at || "";
}

let modelRequest = 0;
async function loadModels() {
  const room = props.room.id;
  const request = ++modelRequest;
  const current = () => request === modelRequest;
  modelsLoading.value = true;
  models.value = [];
  modelError.value = "";
  try {
    const result = await host.listRoomModels(room);
    if (current()) models.value = result;
  } catch (e) {
    if (current()) modelError.value = String(e);
  } finally {
    if (current()) modelsLoading.value = false;
  }
}

async function patchSettings(
  mutate: (next: RoomSettings) => void,
  message: string,
) {
  if (saving.value) return false;
  saving.value = true;
  try {
    const current = (await host.readRoomByID(props.room.id)).settings;
    const next: RoomSettings = JSON.parse(JSON.stringify(current));
    mutate(next);
    await host.updateRoomSettings(props.room.id, next);
    say(message);
    emit("saved");
    return true;
  } catch (e) {
    problem(e);
    return false;
  } finally {
    saving.value = false;
  }
}

function toggleAutomatic() {
  const nextVal = !settings.value.automatic;
  void patchSettings(
    (s) => {
      s.automatic = nextVal;
    },
    nextVal ? t("已开启 Agent 自动处理") : t("已关闭 Agent 自动处理"),
  );
}

function toggleChat() {
  const nextVal = !settings.value.trigger.chat.enabled;
  void patchSettings(
    (s) => {
      s.trigger.chat.enabled = nextVal;
    },
    nextVal ? t("已开启 Chat 模式") : t("已关闭 Chat 模式"),
  );
}

function toggleProactive() {
  const nextVal = !settings.value.trigger.proactive.enabled;
  void patchSettings(
    (s) => {
      s.trigger.proactive.enabled = nextVal;
    },
    nextVal ? t("已开启主动模式") : t("已关闭主动模式"),
  );
}

function changeAgent(event: Event) {
  if (!(event.target instanceof HTMLSelectElement)) return;
  const agent = event.target.value;
  void patchSettings((s) => {
    s.agent = agent;
    s.model = "";
  }, t("Agent 设置已保存"));
}

function changeModel(event: Event) {
  const value = (event.target as HTMLSelectElement).value;
  void patchSettings((s) => {
    s.model = value;
  }, t("模型设置已保存"));
}

async function toggleSchedule(item: View) {
  if (saving.value) return;
  saving.value = true;
  try {
    const updated = await host.setScheduleEnabled(
      item.room_id,
      item.id,
      !item.schedule.enabled,
    );
    if (modalSchedule.value?.id === item.id) modalSchedule.value = updated;
    say(updated.schedule.enabled ? t("定时规则已启用") : t("定时规则已停用"));
    emit("schedulesChanged");
  } catch (e) {
    problem(e);
  } finally {
    saving.value = false;
  }
}

function removeSchedule(item: View) {
  confirmDestructive(
    t("删除定时规则"),
    t("删除后将不再按该规则定时触发。"),
    async () => {
      try {
        await host.deleteSchedule(item.room_id, item.id);
        modal.value = "";
        modalSchedule.value = null;
        say(t("定时规则已删除"));
        emit("schedulesChanged");
      } catch (e) {
        problem(e);
      }
    },
  );
}

function openRulesModal() {
  draftRegexEnabled.value = settings.value.trigger.regex.enabled;
  draftRegexPattern.value = settings.value.trigger.regex.pattern;
  draftSelfEnabled.value = settings.value.trigger.self.enabled;
  draftSelfPattern.value = settings.value.trigger.self.pattern;
  modalError.value = "";
  modal.value = "rules";
}

function openPromptModal() {
  draftPrompt.value = settings.value.prompt;
  modalError.value = "";
  modal.value = "prompt";
}

function openContextModal() {
  draftContext.value = JSON.stringify(settings.value.context ?? {}, null, 2);
  modalError.value = "";
  modal.value = "context";
}

function openScheduleModal(item: View) {
  modalSchedule.value = item;
  modalError.value = "";
  modal.value = "schedule";
}

function closeModal() {
  modal.value = "";
  modalSchedule.value = null;
  modalError.value = "";
}

async function saveRules() {
  modalError.value = "";
  const ok = await patchSettings((s) => {
    s.trigger.regex.enabled = draftRegexEnabled.value;
    s.trigger.regex.pattern = draftRegexPattern.value;
    s.trigger.self.enabled = draftSelfEnabled.value;
    s.trigger.self.pattern = draftSelfPattern.value;
  }, t("匹配规则已保存"));
  if (ok) closeModal();
}

async function savePrompt() {
  modalError.value = "";
  const ok = await patchSettings((s) => {
    s.prompt = draftPrompt.value;
  }, t("Room prompt 已保存"));
  if (ok) closeModal();
}

async function saveContext() {
  modalError.value = "";
  let values: unknown;
  try {
    values = JSON.parse(draftContext.value);
    if (
      !values ||
      Array.isArray(values) ||
      typeof values !== "object" ||
      Object.values(values).some((v) => typeof v !== "string")
    )
      throw Error(t("上下文必须是键值均为文本的 JSON 对象"));
  } catch (e) {
    modalError.value = e instanceof Error ? e.message : String(e);
    return;
  }
  const ok = await patchSettings((s) => {
    s.context = values as Record<string, string>;
  }, t("会话上下文已保存"));
  if (ok) closeModal();
}

onMounted(async () => {
  try {
    agents.value = await host.listRoomAgents();
  } catch (e) {
    problem(e);
  }
});
watch([() => props.room.id, () => settings.value.agent], loadModels, {
  immediate: true,
});
watch(
  () => props.room.id,
  () => {
    membersExpanded.value = false;
    selectedMember.value = "";
    closeModal();
  },
);
</script>

<template>
  <aside
    id="room-settings"
    class="room-drawer inspector-card"
    :aria-label="t('会话设置')"
  >
    <div class="room-drawer-body">
      <section v-if="memberEntries.length" class="room-drawer-section">
        <div class="room-member-grid">
          <button
            v-for="[id, person] in visibleMembers"
            :key="id"
            type="button"
            class="room-member-tile"
            :class="{ selected: selectedMember === id, self: id === selfId }"
            :title="person.name || id"
            @click="selectedMember = selectedMember === id ? '' : id"
          >
            <span class="room-member-avatar">{{
              memberInitial(person.name || id)
            }}</span>
            <span class="room-member-name">{{ person.name || id }}</span>
          </button>
        </div>

        <div v-if="selectedMemberPerson" class="room-member-card">
          <div class="room-member-card-info">
            <strong>
              {{ selectedMemberPerson.name || selectedMember }}
              <span
                v-if="selectedMember === selfId"
                class="room-pill primary"
                >{{ t("自己") }}</span
              >
            </strong>
            <button
              type="button"
              class="room-member-id code"
              :title="t('点击复制')"
              @click="copy('member-id', selectedMember)"
            >
              from: {{ selectedMember }}
            </button>
          </div>
          <button
            type="button"
            class="icon-btn"
            :aria-label="t('关闭')"
            @click="selectedMember = ''"
          >
            <Icon name="x" />
          </button>
        </div>

        <button
          v-if="memberEntries.length > 8"
          type="button"
          class="room-drawer-more"
          @click="membersExpanded = !membersExpanded"
        >
          {{
            membersExpanded
              ? t("收起成员列表")
              : t("查看全部 {n} 位成员", { n: memberEntries.length })
          }}
        </button>
      </section>

      <section class="room-drawer-section">
        <h2 class="room-drawer-heading">{{ t("触发设置") }}</h2>
        <div class="room-switch-row">
          <span>{{ t("Agent 自动处理") }}</span>
          <ToggleSwitch
            :label="t('Agent 自动处理')"
            id="room-automatic"
            :checked="settings.automatic"
            :disabled="saving"
            @change="toggleAutomatic"
          />
        </div>
        <div class="room-switch-row" :class="{ muted: !settings.automatic }">
          <span>{{ t("Chat 模式") }}</span>
          <ToggleSwitch
            :label="t('Chat 模式')"
            id="room-trigger-chat"
            :checked="settings.trigger.chat.enabled"
            :disabled="saving"
            @change="toggleChat"
          />
        </div>
        <div class="room-switch-row" :class="{ muted: !settings.automatic }">
          <div class="room-switch-label">
            <span>{{ t("主动模式") }}</span>
            <p class="room-switch-help">
              {{ t("将群成员的新消息交给 Agent，由它判断是否回复。") }}
            </p>
          </div>
          <ToggleSwitch
            :label="t('主动模式')"
            id="room-trigger-proactive"
            :checked="settings.trigger.proactive.enabled"
            :disabled="saving"
            @change="toggleProactive"
          />
        </div>
        <button
          type="button"
          class="room-drawer-entry divider"
          :class="{ muted: !settings.automatic }"
          @click="openRulesModal"
        >
          <span>{{ t("正则匹配") }}</span>
          <span class="room-drawer-entry-val">
            <span class="code">{{ ruleSummary }}</span>
            <Icon name="chev" />
          </span>
        </button>
      </section>

      <section id="room-schedules" class="room-drawer-section">
        <div class="room-drawer-heading-row">
          <h2 class="room-drawer-heading">{{ t("定时规则") }}</h2>
          <span class="room-drawer-count num">{{
            t("{n} 条", { n: schedules.length })
          }}</span>
        </div>
        <div v-if="schedules.length" class="room-drawer-schedules">
          <div
            v-for="item in schedules"
            :key="item.id"
            class="room-drawer-schedule-card"
          >
            <button
              type="button"
              class="room-drawer-schedule-info"
              @click="openScheduleModal(item)"
            >
              <strong>{{ item.schedule.name }}</strong>
              <span class="code">{{ scheduleSpec(item) }}</span>
            </button>
            <ToggleSwitch
              :label="item.schedule.name"
              :checked="item.schedule.enabled"
              :disabled="saving"
              @change="toggleSchedule(item)"
            />
          </div>
        </div>
        <p v-else class="room-drawer-empty">{{ t("暂无定时规则。") }}</p>
      </section>

      <section class="room-drawer-section">
        <h2 class="room-drawer-heading">{{ t("高级配置") }}</h2>
        <div class="room-drawer-row">
          <label for="room-agent">Agent</label>
          <select
            id="room-agent"
            class="room-drawer-select"
            :value="settings.agent"
            :disabled="saving"
            @change="changeAgent"
          >
            <option v-for="agent in agents" :key="agent.id" :value="agent.id">
              {{ agent.name }}
            </option>
          </select>
        </div>
        <div class="room-drawer-row">
          <label for="room-model">{{ t("模型") }}</label>
          <select
            id="room-model"
            class="room-drawer-select"
            :value="settings.model"
            :disabled="saving || modelsLoading"
            @change="changeModel"
          >
            <option value="">
              {{
                settings.agent === "codex"
                  ? t("请选择供应商模型")
                  : t("跟随 Agent 默认模型")
              }}
            </option>
            <option v-if="modelMissing" :value="settings.model">
              {{ settings.model }}
            </option>
            <option
              v-for="model in models"
              :key="model.model"
              :value="model.model"
            >
              {{ model.model }}
            </option>
          </select>
        </div>
        <p v-if="modelsLoading" class="room-drawer-empty" role="status">
          {{ t("正在读取…") }}
        </p>
        <div v-else-if="modelError" class="room-drawer-row">
          <span class="room-error" role="alert">{{ modelError }}</span>
          <button class="btn" type="button" @click="loadModels">
            {{ t("重试") }}
          </button>
        </div>
        <p
          v-else-if="settings.agent === 'codex' && models.length === 0"
          class="room-drawer-empty"
          role="status"
        >
          {{ t("请先在主页接入供应商并启用模型。") }}
        </p>

        <button
          type="button"
          class="room-drawer-block"
          @click="openPromptModal"
        >
          <span class="room-drawer-block-head">
            <span>Room prompt</span>
            <Icon name="chev" />
          </span>
          <p class="room-drawer-preview">
            {{ settings.prompt || t("未设置") }}
          </p>
        </button>

        <button
          type="button"
          class="room-drawer-entry"
          @click="openContextModal"
        >
          <span>{{ t("会话上下文") }}</span>
          <span class="room-drawer-entry-val">
            <span>{{
              contextCount ? t("{n} 项", { n: contextCount }) : t("空")
            }}</span>
            <Icon name="chev" />
          </span>
        </button>
      </section>
    </div>

    <dialog
      v-if="modal"
      open
      class="room-modal"
      @cancel.prevent="closeModal"
      @click.self="closeModal"
    >
      <div class="room-modal-box">
        <header class="room-modal-head">
          <h3>
            {{
              modal === "rules"
                ? t("正则匹配")
                : modal === "prompt"
                  ? "Room prompt"
                  : modal === "context"
                    ? t("会话上下文")
                    : modalSchedule?.schedule.name || t("定时规则")
            }}
          </h3>
          <button
            type="button"
            class="icon-btn"
            :aria-label="t('关闭')"
            @click="closeModal"
          >
            <Icon name="x" />
          </button>
        </header>

        <div class="room-modal-body">
          <p v-if="modalError" class="room-error" role="alert">
            {{ modalError }}
          </p>

          <template v-if="modal === 'rules'">
            <label class="room-check-row">
              <span>{{ t("规则匹配") }}</span>
              <input
                id="room-trigger-regex"
                type="checkbox"
                v-model="draftRegexEnabled"
              />
            </label>
            <p class="room-help">{{ t("正则匹配别人发送的消息。") }}</p>
            <input
              id="room-regex-pattern"
              class="field code"
              v-model="draftRegexPattern"
              :placeholder="t('正则表达式')"
              autocomplete="off"
              spellcheck="false"
            />
            <label class="room-check-row">
              <span>{{ t("自己发送的消息") }}</span>
              <input
                id="room-trigger-self"
                type="checkbox"
                v-model="draftSelfEnabled"
              />
            </label>
            <p class="room-help">
              {{
                t(
                  "正则匹配当前账号发出的消息。Agent 的回复也属于自己发送的消息，请确保回复不会匹配。",
                )
              }}
            </p>
            <input
              id="room-self-pattern"
              class="field code"
              v-model="draftSelfPattern"
              :placeholder="t('正则表达式')"
              autocomplete="off"
              spellcheck="false"
            />
          </template>

          <template v-else-if="modal === 'prompt'">
            <textarea
              id="room-prompt"
              class="field"
              rows="9"
              v-model="draftPrompt"
            ></textarea>
          </template>

          <template v-else-if="modal === 'context'">
            <textarea
              id="room-context"
              class="field code"
              rows="8"
              v-model="draftContext"
            ></textarea>
            <p class="room-help">
              {{ t("上下文必须是键值均为文本的 JSON 对象") }}
            </p>
          </template>

          <template v-else-if="modal === 'schedule' && modalSchedule">
            <p class="room-modal-spec code">
              {{ scheduleSpec(modalSchedule) }}
            </p>
            <div class="room-modal-prompt">
              {{ modalSchedule.schedule.prompt }}
            </div>
          </template>
        </div>

        <footer class="room-modal-foot">
          <template v-if="modal === 'schedule' && modalSchedule">
            <button
              type="button"
              class="btn danger"
              :disabled="saving"
              @click="removeSchedule(modalSchedule)"
            >
              {{ t("删除") }}
            </button>
            <button type="button" class="btn" @click="closeModal">
              {{ t("关闭") }}
            </button>
          </template>
          <template v-else>
            <button type="button" class="btn" @click="closeModal">
              {{ t("取消") }}
            </button>
            <button
              type="button"
              class="btn primary"
              :disabled="saving"
              @click="
                modal === 'rules'
                  ? saveRules()
                  : modal === 'prompt'
                    ? savePrompt()
                    : saveContext()
              "
            >
              {{ t("保存") }}
            </button>
          </template>
        </footer>
      </div>
    </dialog>
  </aside>
</template>
