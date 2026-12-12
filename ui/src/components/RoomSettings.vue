<script setup lang="ts">
import ToggleSwitch from "./ToggleSwitch.vue";
import { computed, onMounted, ref, watch } from "vue";
import { host } from "../host";
import { useScheduleActions } from "../state/schedules";
import { problem, say } from "../state/desktop";
import { copy } from "../state/traffic";
import { t } from "../i18n";
import IconButton from "./IconButton.vue";
import Icon from "./Icon.vue";
import type { RoomSettings, RoomSummary, View } from "../generated/mygo";

const props = defineProps<{
  room: RoomSummary;
  schedules: View[];
  selfId?: string;
}>();
const emit = defineEmits<{ saved: [] }>();

const saving = ref(false);
const modelsLoading = ref(false);
const modelError = ref("");
const models = ref<Awaited<ReturnType<typeof host.listRoomModels>>>([]);
const agents = ref<Awaited<ReturnType<typeof host.listRoomAgents>>>([]);
const membersExpanded = ref(false);
const selectedMember = ref("");
type Modal = "rules" | "prompt" | "context" | "schedule";
const modal = ref<Modal | "">("");
const modalSchedule = ref<View | null>(null);
const modalError = ref("");

const rules = [
  { key: "regex", label: "规则匹配", help: "正则匹配别人发送的消息。" },
  {
    key: "self",
    label: "自己发送的消息",
    help: "正则匹配当前账号发出的消息。Agent 的回复也属于自己发送的消息，请确保回复不会匹配。",
  },
] as const;
const draftRules = ref<Pick<RoomSettings["trigger"], "regex" | "self">>();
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
    const { settings: next } = await host.readRoomByID(props.room.id);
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

function toggleTrigger(
  key: "automatic" | "chat" | "proactive",
  enabled: boolean,
) {
  const messages = {
    automatic: enabled
      ? t("已开启 Agent 自动处理")
      : t("已关闭 Agent 自动处理"),
    chat: enabled ? t("已开启 Chat 模式") : t("已关闭 Chat 模式"),
    proactive: enabled ? t("已开启主动模式") : t("已关闭主动模式"),
  };
  void patchSettings((s) => {
    if (key === "automatic") s.automatic = enabled;
    else s.trigger[key].enabled = enabled;
  }, messages[key]);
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

const { toggleSchedule, removeSchedule } = useScheduleActions(
  () => emit("saved"),
  saving,
);

function openModal(kind: Modal, item?: View) {
  const { trigger, prompt, context } = settings.value;
  if (kind === "rules")
    draftRules.value = {
      regex: { ...trigger.regex },
      self: { ...trigger.self },
    };
  if (kind === "prompt") draftPrompt.value = prompt;
  if (kind === "context")
    draftContext.value = JSON.stringify(context ?? {}, null, 2);
  modalSchedule.value = item ?? null;
  modalError.value = "";
  modal.value = kind;
}

function closeModal() {
  modal.value = "";
  modalSchedule.value = null;
  modalError.value = "";
}

async function saveModal() {
  modalError.value = "";
  let ok = false;
  if (modal.value === "rules") {
    ok = await patchSettings(
      (s) => Object.assign(s.trigger, draftRules.value),
      t("匹配规则已保存"),
    );
  } else if (modal.value === "prompt") {
    ok = await patchSettings((s) => {
      s.prompt = draftPrompt.value;
    }, t("Room prompt 已保存"));
  } else if (modal.value === "context") {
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
    ok = await patchSettings((s) => {
      s.context = values as Record<string, string>;
    }, t("会话上下文已保存"));
  }
  if (ok) closeModal();
}

onMounted(async () => {
  try {
    agents.value = await host.listRoomAgents();
  } catch (e) {
    problem(e);
  }
});
watch(() => settings.value.agent, loadModels, { immediate: true });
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
            @change="toggleTrigger('automatic', $event)"
          />
        </div>
        <div class="room-switch-row" :class="{ muted: !settings.automatic }">
          <span>{{ t("Chat 模式") }}</span>
          <ToggleSwitch
            :label="t('Chat 模式')"
            id="room-trigger-chat"
            :checked="settings.trigger.chat.enabled"
            :disabled="saving"
            @change="toggleTrigger('chat', $event)"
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
            @change="toggleTrigger('proactive', $event)"
          />
        </div>
        <button
          type="button"
          class="room-drawer-entry divider"
          :class="{ muted: !settings.automatic }"
          @click="openModal('rules')"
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
              @click="openModal('schedule', item)"
            >
              <strong>{{ item.schedule.name }}</strong>
              <span class="code">{{ scheduleSpec(item) }}</span>
            </button>
            <ToggleSwitch
              :label="item.schedule.name"
              :checked="item.schedule.enabled"
              :disabled="saving"
              @change="toggleSchedule(item, $event)"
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
          @click="openModal('prompt')"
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
          @click="openModal('context')"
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
          <IconButton
            icon="x"
            hide-title
            :label="t('关闭')"
            @click="closeModal"
          />
        </header>

        <div class="room-modal-body">
          <p v-if="modalError" class="room-error" role="alert">
            {{ modalError }}
          </p>

          <template v-if="modal === 'rules' && draftRules">
            <template v-for="rule in rules" :key="rule.key">
              <label class="room-check-row">
                <span>{{ t(rule.label) }}</span>
                <input
                  :id="'room-trigger-' + rule.key"
                  type="checkbox"
                  v-model="draftRules[rule.key].enabled"
                />
              </label>
              <p class="room-help">{{ t(rule.help) }}</p>
              <input
                :id="'room-' + rule.key + '-pattern'"
                class="field code"
                v-model="draftRules[rule.key].pattern"
                :placeholder="t('正则表达式')"
                autocomplete="off"
                spellcheck="false"
              />
            </template>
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
              @click="
                removeSchedule(
                  modalSchedule,
                  t('删除后将不再按该规则定时触发。'),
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
          <template v-else>
            <button type="button" class="btn" @click="closeModal">
              {{ t("取消") }}
            </button>
            <button
              type="button"
              class="btn primary"
              :disabled="saving"
              @click="saveModal"
            >
              {{ t("保存") }}
            </button>
          </template>
        </footer>
      </div>
    </dialog>
  </aside>
</template>
