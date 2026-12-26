<script setup lang="ts">
import { computed, ref, watchPostEffect } from "vue";
import { Bot } from "@lucide/vue";
import { isDirectRoom } from "../state/format";
import { host } from "../host";
import { useList } from "../state/list";
import { useRoomActions } from "../state/room-actions";
import { extensionOf, state } from "../state/desktop";
import { copy } from "../state/traffic";
import { t } from "../i18n";
import {
  installedAgents as agents,
  defaultAgent,
  defaultModelLabel,
  openAgent,
} from "../state/room-models";
import ToggleSwitch from "./ToggleSwitch.vue";
import IconButton from "./IconButton.vue";
import Icon from "./Icon.vue";
import type {
  RoomPatch,
  RoomSettings,
  RoomSummary,
  View,
} from "../generated/mygo";

const props = defineProps<{
  room: RoomSummary;
  schedules: View[];
  selfId?: string;
}>();

const { saving, updateSettings, toggleSchedule, removeSchedule } =
  useRoomActions();
const activeAgent = computed(() => extensionOf(props.room.settings.agent));
const needsSetup = computed(
  () => activeAgent.value?.agentStatus === "setup" && !props.room.modelOverride,
);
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
let originalRules: RoomSettings["trigger"];
const draftRules = ref<Pick<RoomSettings["trigger"], "regex" | "self">>();
const draftPrompt = ref("");
const draftContext = ref("{}");

const settings = computed(() => props.room.settings);
const triggers = computed(() => {
  const direct = isDirectRoom(props.room);
  const chat = {
    key: "chat",
    label: direct ? t("收到私聊消息") : t("私聊或 @我"),
    help: direct ? "" : t("收到私聊消息，或在群里被 @ 时触发。"),
  } as const;
  if (direct) return [chat];
  return [
    chat,
    {
      key: "proactive",
      label: t("群聊主动参与"),
      help: t(
        "即使没被 @，Agent 也会阅读群消息，判断是否回复或执行明确交给它的任务。",
      ),
    } as const,
  ];
});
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
const {
  items: models,
  loading: modelsLoading,
  error: modelError,
  reload: loadModels,
} = useList(
  () => host.listRoomModels(props.room.id),
  () =>
    activeAgent.value?.modelApi ? state.value?.providersRevision : undefined,
  () =>
    settings.value.automatic &&
    activeAgent.value?.installed &&
    !needsSetup.value
      ? [
          props.room.id,
          settings.value.agent,
          activeAgent.value.useAccount,
        ].join(":")
      : undefined,
);
const modelMissing = computed(
  () =>
    props.room.modelOverride &&
    settings.value.model &&
    !models.value.some((m) => m.model === settings.value.model),
);
const modelField = ref<HTMLSelectElement>();
const focusPending = ref(false);
defineExpose({ focusModel: () => (focusPending.value = true) });
watchPostEffect(() => {
  if (!focusPending.value || modelsLoading.value || saving.value) return;
  focusPending.value = false;
  modelField.value?.scrollIntoView({ block: "center" });
  modelField.value?.focus({ preventScroll: true });
});
const ruleSummary = computed(() => {
  const { regex, self } = settings.value.trigger;
  const parts = [
    regex.enabled && (regex.pattern || t("已开启")),
    self.enabled &&
      t("自己: {pattern}", { pattern: self.pattern || t("已开启") }),
  ].filter(Boolean);
  return parts.length ? parts.join(" · ") : t("未开启");
});
const contextCount = computed(
  () => Object.keys(settings.value.context ?? {}).length,
);
const modalTitle = computed(() =>
  modal.value === "rules"
    ? t("正则匹配")
    : modal.value === "prompt"
      ? "Room prompt"
      : modal.value === "context"
        ? t("会话上下文")
        : modalSchedule.value?.schedule.name || t("定时规则"),
);

const memberInitial = (name: string) =>
  name.startsWith("ai.") && name.length > 3
    ? name.slice(3, 5).toUpperCase()
    : name.slice(0, 1) || "?";

const scheduleSpec = ({ schedule: s }: View) =>
  s.cron ? (s.timezone ? `${s.cron} · ${s.timezone}` : s.cron) : s.at || "";

const patchSettings = (patch: RoomPatch, message: string) =>
  updateSettings(props.room.id, patch, message);

function toggleTrigger(
  key: "automatic" | "chat" | "proactive",
  enabled: boolean,
  name: string,
) {
  void patchSettings(
    key === "automatic"
      ? { automatic: enabled }
      : { trigger: { [key]: { enabled } } },
    t(enabled ? "已启用 {name}" : "已停用 {name}", { name }),
  );
}

function changeAgent(event: Event) {
  if (event.target instanceof HTMLSelectElement)
    void patchSettings({ agent: event.target.value }, t("Agent 设置已保存"));
}

function changeModel(event: Event) {
  void patchSettings(
    { model: (event.target as HTMLSelectElement).value },
    t("模型设置已保存"),
  );
}

function openModal(kind: Modal, item?: View) {
  const { trigger, prompt, context } = settings.value;
  if (kind === "rules") {
    originalRules = trigger;
    draftRules.value = {
      regex: { ...trigger.regex },
      self: { ...trigger.self },
    };
  }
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
  if (modal.value === "rules" && draftRules.value) {
    const trigger: NonNullable<RoomPatch["trigger"]> = {};
    for (const { key } of rules) {
      const before = originalRules[key],
        after = draftRules.value[key];
      if (after.enabled !== before.enabled || after.pattern !== before.pattern)
        trigger[key] = after;
    }
    ok =
      !Object.keys(trigger).length ||
      (await patchSettings({ trigger }, t("匹配规则已保存")));
  } else if (modal.value === "prompt") {
    ok = await patchSettings(
      { prompt: draftPrompt.value },
      t("Room prompt 已保存"),
    );
  } else if (modal.value === "context") {
    try {
      const values = JSON.parse(draftContext.value);
      if (
        !values ||
        Array.isArray(values) ||
        typeof values !== "object" ||
        Object.values(values).some((v) => typeof v !== "string")
      )
        throw Error(t("上下文必须是键值均为文本的 JSON 对象"));
      ok = await patchSettings(
        { context: values as Record<string, string> },
        t("会话上下文已保存"),
      );
    } catch (e) {
      modalError.value = e instanceof Error ? e.message : String(e);
      return;
    }
  }
  if (ok) closeModal();
}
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

      <section class="room-drawer-section">
        <label class="room-agent-master fx between" for="room-automatic">
          <span class="fx g8">
            <span class="room-agent-icon"
              ><Bot :size="18" aria-hidden="true"
            /></span>
            {{ t("启用 Agent") }}
          </span>
          <ToggleSwitch
            id="room-automatic"
            :label="t('启用 Agent')"
            :checked="settings.automatic"
            :disabled="saving"
            @change="toggleTrigger('automatic', $event, 'Agent')"
          />
        </label>
        <p
          v-if="!settings.automatic"
          class="room-agent-paused ink2"
          role="status"
        >
          {{
            t(
              "原有设置保留，消息仍会接收和保存。Agent 停用期间不处理新消息，定时任务到点跳过，重新启用后不会补跑。",
            )
          }}
        </p>
      </section>

      <section v-if="settings.automatic" class="room-drawer-section">
        <h2 class="room-drawer-heading t11 ink2">{{ t("触发条件") }}</h2>
        <label
          v-for="tr in triggers"
          :key="tr.key"
          :for="'room-trigger-' + tr.key"
          class="room-switch-row fx between"
        >
          <span class="min0">
            {{ tr.label }}
            <span v-if="tr.help" class="room-trigger-help t12 ink2 mt2">{{
              tr.help
            }}</span>
          </span>
          <ToggleSwitch
            :id="'room-trigger-' + tr.key"
            :label="tr.label"
            :checked="settings.trigger[tr.key].enabled"
            :disabled="saving"
            @change="toggleTrigger(tr.key, $event, tr.label)"
          />
        </label>
        <button
          type="button"
          class="room-drawer-entry divider fx between"
          @click="openModal('rules')"
        >
          <span>{{ t("正则匹配") }}</span>
          <span class="room-drawer-entry-val t11 ink3">
            <span class="code trunc">{{ ruleSummary }}</span>
            <Icon name="chev" />
          </span>
        </button>
      </section>

      <section
        v-if="settings.automatic"
        id="room-schedules"
        class="room-drawer-section"
      >
        <div class="room-drawer-heading-row fx between">
          <h2 class="room-drawer-heading t11 ink2">{{ t("定时规则") }}</h2>
          <span class="t11 ink3 num">{{
            t("{n} 条", { n: schedules.length })
          }}</span>
        </div>
        <div v-if="schedules.length" class="col g8">
          <div
            v-for="item in schedules"
            :key="item.id"
            class="room-drawer-schedule-card fx between"
          >
            <button
              type="button"
              class="room-drawer-schedule-info flex-1 min0"
              @click="openModal('schedule', item)"
            >
              <strong class="trunc">{{ item.schedule.name }}</strong>
              <span class="code trunc t11 ink3 mt2">{{
                scheduleSpec(item)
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
        <p v-else class="t11 ink3">{{ t("暂无定时规则。") }}</p>
      </section>

      <section v-if="settings.automatic" class="room-drawer-section">
        <h2 class="room-drawer-heading t11 ink2">{{ t("高级配置") }}</h2>
        <div class="room-drawer-row fx between">
          <label for="room-agent">Agent</label>
          <select
            id="room-agent"
            class="room-drawer-select"
            :value="room.agentOverride ? settings.agent : ''"
            :disabled="saving"
            @change="changeAgent"
          >
            <option value="">
              {{
                t("跟随全局 · {agent}", {
                  agent: defaultAgent?.name ?? state?.roomDefaultAgent ?? "",
                })
              }}
            </option>
            <option
              v-if="room.agentOverride && !activeAgent?.installed"
              :value="settings.agent"
              disabled
            >
              {{ t("{model}（不可用）", { model: settings.agent }) }}
            </option>
            <option v-for="agent in agents" :key="agent.id" :value="agent.id">
              {{ agent.name }}
            </option>
          </select>
        </div>
        <div
          v-if="!activeAgent?.installed || needsSetup"
          class="room-drawer-row fx between"
        >
          <span class="t11 ink3">{{
            needsSetup ? t("待配置") : t("Agent 未安装")
          }}</span>
          <button
            class="btn"
            id="room-agent-settings"
            @click="openAgent(settings.agent)"
          >
            {{ t("查看扩展") }}
          </button>
        </div>
        <div v-else class="room-drawer-row fx between">
          <label for="room-model">{{ t("模型") }}</label>
          <select
            id="room-model"
            ref="modelField"
            class="room-drawer-select"
            :value="!modelsLoading && room.modelOverride ? settings.model : ''"
            :title="
              room.modelOverride
                ? models.find((m) => m.model === settings.model)?.displayName
                : defaultModelLabel(models, activeAgent.defaultModel)
            "
            :aria-busy="modelsLoading"
            :disabled="saving || modelsLoading || !!modelError"
            @change="changeModel"
          >
            <option value="">
              {{
                modelsLoading
                  ? t("正在读取…")
                  : defaultModelLabel(models, activeAgent.defaultModel)
              }}
            </option>
            <option
              v-if="!modelsLoading && modelMissing"
              :value="settings.model"
              disabled
            >
              {{ t("{model}（不可用）", { model: settings.model }) }}
            </option>
            <option
              v-for="model in models"
              :key="model.model"
              :value="model.model"
            >
              {{ model.displayName }}
            </option>
          </select>
        </div>
        <div
          v-if="!modelsLoading && modelError"
          class="room-drawer-row fx between"
        >
          <span class="room-error" role="alert">{{ modelError }}</span>
          <button
            v-if="activeAgent?.useAccount"
            class="btn"
            type="button"
            @click="openAgent(settings.agent)"
          >
            {{ t("查看扩展") }}
          </button>
          <button v-else class="btn" type="button" @click="loadModels">
            {{ t("重试") }}
          </button>
        </div>
        <p
          v-else-if="
            !modelsLoading &&
            activeAgent?.installed &&
            !needsSetup &&
            activeAgent.modelApi &&
            !models.length
          "
          class="t11 ink3"
          role="status"
        >
          {{ t("请先在主页接入供应商并启用模型。") }}
        </p>
        <button
          type="button"
          class="room-drawer-block"
          @click="openModal('prompt')"
        >
          <span class="room-drawer-block-head fx between">
            <span>Room prompt</span>
            <span class="room-drawer-entry-val t11 ink3">
              <span v-if="!settings.prompt">{{ t("未设置") }}</span>
              <Icon name="chev" />
            </span>
          </span>
          <p v-if="settings.prompt" class="room-drawer-preview t11 ink3">
            {{ settings.prompt }}
          </p>
        </button>
        <button
          type="button"
          class="room-drawer-entry fx between"
          @click="openModal('context')"
        >
          <span>{{ t("会话上下文") }}</span>
          <span class="room-drawer-entry-val t11 ink3">
            <span class="trunc">{{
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
      <div class="room-modal-box col">
        <header class="room-modal-head fx between">
          <h3>{{ modalTitle }}</h3>
          <IconButton
            icon="x"
            hide-title
            :label="t('关闭')"
            @click="closeModal"
          />
        </header>
        <div class="room-modal-body col scroll">
          <p v-if="modalError" class="room-error" role="alert">
            {{ modalError }}
          </p>
          <template v-if="modal === 'rules' && draftRules">
            <template v-for="rule in rules" :key="rule.key">
              <label class="room-check-row fx between t12">
                <span>{{ t(rule.label) }}</span>
                <input
                  :id="'room-trigger-' + rule.key"
                  type="checkbox"
                  v-model="draftRules[rule.key].enabled"
                />
              </label>
              <p class="t11 ink3">{{ t(rule.help) }}</p>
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
          <textarea
            v-else-if="modal === 'prompt'"
            id="room-prompt"
            class="field"
            rows="9"
            v-model="draftPrompt"
          ></textarea>
          <template v-else-if="modal === 'context'">
            <textarea
              id="room-context"
              class="field code"
              rows="8"
              v-model="draftContext"
            ></textarea>
            <p class="t11 ink3">
              {{ t("上下文必须是键值均为文本的 JSON 对象") }}
            </p>
          </template>
          <template v-else-if="modal === 'schedule' && modalSchedule">
            <p class="t11 ink3 code">{{ scheduleSpec(modalSchedule) }}</p>
            <div class="room-modal-prompt sel-text">
              {{ modalSchedule.schedule.prompt }}
            </div>
          </template>
        </div>
        <footer class="room-modal-foot fx g8">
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
