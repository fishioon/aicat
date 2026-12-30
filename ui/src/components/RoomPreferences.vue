<script setup lang="ts">
import RoomModal from "./RoomModal.vue";
import { uiOf } from "../extensions";
import { computed, ref, watchPostEffect } from "vue";
import { Bot } from "@lucide/vue";
import { t } from "../i18n";
import ToggleSwitch from "./ToggleSwitch.vue";
import Icon from "./Icon.vue";
import { host } from "../host";
import { useList } from "../state/list";
import {
  confirmDestructive,
  extensionOf,
  roomExtensionId,
  state,
} from "../state/desktop";
import {
  installedAgents as agents,
  defaultAgent,
  defaultModelLabel,
  openAgent,
} from "../state/room-models";
import type {
  RoomPatch,
  RoomSettings,
  RoomSummary,
  AccountRoomSettings,
} from "../generated/mygo";
const props = defineProps<{
  source: RoomSummary | AccountRoomSettings;
  prefix: string;
  accountId?: string;
  title?: string;
  direct: boolean;
  saving: boolean;
  save: (patch: RoomPatch, message: string) => Promise<boolean>;
}>();

const room = computed(() =>
  "room" in props.source ? props.source : undefined,
);
const settings = computed<RoomSettings>(() =>
  "settings" in props.source ? props.source.settings : props.source,
);
const replyAccess = computed(() => {
  const id = room.value ? roomExtensionId(room.value) : props.accountId;
  return id && uiOf(extensionOf(id)).ReplyAccess;
});
const requesting = ref(false);
function toggleAutomatic(enabled: boolean) {
  if (enabled && replyAccess.value) requesting.value = true;
  else toggleTrigger("automatic", enabled, "Agent");
}
function granted() {
  if (!requesting.value) return;
  requesting.value = false;
  toggleTrigger("automatic", true, "Agent");
}
const activeAgent = computed(() => extensionOf(settings.value.agent));
const accountDefaults = computed(() =>
  room.value
    ? state.value?.messageChannels[roomExtensionId(room.value)]
        ?.triggerDefaults?.[room.value.room.type]
    : undefined,
);
const inheritedAgentLabel = computed(() => {
  const account = accountDefaults.value;
  if (account?.agentOverride)
    return t("跟随账号 · {agent}", {
      agent: extensionOf(account.agent)?.name ?? account.agent,
    });
  if (!state.value?.roomDefaultAgent) return t("未设置默认 Agent");
  return t("跟随全局 · {agent}", {
    agent: defaultAgent.value?.name ?? state.value.roomDefaultAgent,
  });
});
const modelDefault = computed(() => {
  const account = accountDefaults.value;
  if (account?.agent === settings.value.agent)
    return defaultModelLabel(
      models.value,
      account.model,
      account.modelOverride,
    );
  return defaultModelLabel(models.value, activeAgent.value?.defaultModel);
});
const catalog = computed(() =>
  !room.value &&
  activeAgent.value?.installed &&
  (activeAgent.value.modelApi || activeAgent.value.models?.length)
    ? (activeAgent.value.models ?? [])
    : undefined,
);
const {
  items: fetchedModels,
  loading: modelsLoading,
  error: modelError,
  reload: loadModels,
} = useList(
  () =>
    room.value
      ? host.listRoomModels(room.value.id)
      : host.listAgentModels(settings.value.agent),
  () =>
    activeAgent.value?.modelApi ? state.value?.providersRevision : undefined,
  () =>
    settings.value.automatic && activeAgent.value?.installed && !catalog.value
      ? [
          room.value?.id,
          settings.value.agent,
          activeAgent.value.defaultModel,
          JSON.stringify(activeAgent.value.models),
        ].join(":")
      : undefined,
);
const models = computed(() => catalog.value ?? fetchedModels.value);
const selectedModel = computed(() =>
  models.value.find((m) => m.model === settings.value.model),
);
const modelField = ref<HTMLSelectElement>();
const focusPending = ref(false);
defineExpose({ focusModel: () => (focusPending.value = true) });
watchPostEffect(() => {
  if (!focusPending.value || modelsLoading.value || props.saving) return;
  focusPending.value = false;
  modelField.value?.scrollIntoView({ block: "center" });
  modelField.value?.focus({ preventScroll: true });
});
const contextCount = computed(
  () => Object.keys(settings.value.context ?? {}).length,
);

type Modal = "rules" | "prompt" | "context";
const modal = ref<Modal | "">("");
const modalError = ref("");
const draftPrompt = ref("");
const draftContext = ref("{}");
const promptTitle = computed(() =>
  room.value ? t("会话指令") : t("默认指令"),
);
const modalTitle = computed(() =>
  modal.value === "rules"
    ? t("正则匹配")
    : modal.value === "prompt"
      ? promptTitle.value
      : t("会话上下文"),
);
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
const triggers = computed(() => {
  const direct = props.direct;
  const chat = {
    key: "chat",
    label: direct ? t("收到私聊消息") : t("群里被 @ 时"),
    help: "",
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
const ruleSummary = computed(() => {
  const { regex, self } = settings.value.trigger;
  const parts = [
    regex.enabled && (regex.pattern || t("已开启")),
    self.enabled &&
      t("自己: {pattern}", { pattern: self.pattern || t("已开启") }),
  ].filter(Boolean);
  return parts.length ? parts.join(" · ") : t("未开启");
});
function toggleTrigger(
  key: "automatic" | "chat" | "proactive",
  enabled: boolean,
  name: string,
) {
  void props.save(
    key === "automatic"
      ? { automatic: enabled }
      : { trigger: { [key]: { enabled } } },
    t(enabled ? "已启用 {name}" : "已停用 {name}", { name }),
  );
}

function changeAgent(event: Event) {
  if (event.target instanceof HTMLSelectElement)
    void props.save({ agent: event.target.value }, t("Agent 设置已保存"));
}

function changeModel(event: Event) {
  void props.save(
    { model: (event.target as HTMLSelectElement).value },
    t("模型设置已保存"),
  );
}

let initialDraft = "";
function currentDraft() {
  if (modal.value === "rules") return JSON.stringify(draftRules.value);
  return modal.value === "prompt" ? draftPrompt.value : draftContext.value;
}
function dismissModal() {
  if (props.saving) return;
  if (initialDraft === currentDraft()) return closeModal();
  confirmDestructive(
    t("放弃修改？"),
    t("关闭后，未保存的修改将丢失。"),
    closeModal,
  );
}

function openModal(kind: Modal) {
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
  modalError.value = "";
  modal.value = kind;
  initialDraft = currentDraft();
}
function closeModal() {
  modal.value = "";
  draftRules.value = undefined;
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
      (await props.save({ trigger }, t("匹配规则已保存")));
  } else if (modal.value === "prompt") {
    ok = await props.save(
      { prompt: draftPrompt.value },
      room.value ? t("会话指令已保存") : t("默认指令已保存"),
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
      ok = await props.save(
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
  <section class="room-drawer-section">
    <label class="room-agent-master fx between" :for="prefix + '-automatic'">
      <span class="fx g8">
        <span class="room-agent-icon"
          ><Bot :size="18" aria-hidden="true"
        /></span>
        {{ title || t("启用 Agent") }}
      </span>
      <ToggleSwitch
        :id="prefix + '-automatic'"
        :label="title || t('启用 Agent')"
        :checked="settings.automatic"
        :disabled="saving || requesting"
        @change="toggleAutomatic"
      />
    </label>
    <component
      v-if="replyAccess && (settings.automatic || requesting)"
      :is="replyAccess"
      :request="requesting"
      @granted="granted"
      @cancel="requesting = false"
    />
    <p
      v-if="!settings.automatic && !title && !requesting"
      class="room-agent-paused ink2"
      role="status"
    >
      {{
        t(
          "原有设置保留，消息仍会接收和保存。Agent 停用期间不处理新消息，定时任务到点跳过，重新启用后不会补跑。",
        )
      }}
    </p>
    <div v-if="settings.automatic" class="room-agent-selection">
      <div class="room-drawer-row fx between">
        <label :for="prefix + '-agent'">Agent</label>
        <select
          :id="prefix + '-agent'"
          class="room-drawer-select"
          :value="source.agentOverride ? settings.agent : ''"
          :disabled="saving"
          @change="changeAgent"
        >
          <option value="">
            {{ inheritedAgentLabel }}
          </option>
          <option
            v-if="source.agentOverride && !activeAgent?.installed"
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
      <div v-if="!activeAgent?.installed" class="room-drawer-row fx between">
        <span class="t11 ink3">{{
          settings.agent ? t("Agent 未安装") : t("未设置默认 Agent")
        }}</span>
        <button
          class="btn"
          :id="prefix + '-agent-settings'"
          @click="openAgent(settings.agent)"
        >
          {{ t("查看扩展") }}
        </button>
      </div>
      <div v-else class="room-drawer-row fx between">
        <label :for="prefix + '-model'">{{ t("模型") }}</label>
        <select
          :id="prefix + '-model'"
          ref="modelField"
          class="room-drawer-select room-model-select"
          :value="!modelsLoading && source.modelOverride ? settings.model : ''"
          :title="
            source.modelOverride ? selectedModel?.displayName : modelDefault
          "
          :aria-busy="modelsLoading"
          :disabled="saving || modelsLoading || !!modelError"
          @change="changeModel"
        >
          <option value="">
            {{ modelsLoading ? t("正在读取…") : modelDefault }}
          </option>
          <option
            v-if="
              !modelsLoading &&
              source.modelOverride &&
              settings.model &&
              !selectedModel
            "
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
        <button class="btn" type="button" @click="loadModels">
          {{ t("重试") }}
        </button>
      </div>
      <p
        v-else-if="
          !modelsLoading &&
          activeAgent?.installed &&
          activeAgent.modelApi &&
          !models.length
        "
        class="t11 ink3"
        role="status"
      >
        {{ t("请先在主页接入供应商并启用模型。") }}
      </p>
    </div>
  </section>

  <section v-if="settings.automatic" class="room-drawer-section">
    <h2 class="room-drawer-heading t11 ink2">{{ t("触发条件") }}</h2>
    <label
      v-for="tr in triggers"
      :key="tr.key"
      :for="prefix + '-trigger-' + tr.key"
      class="room-switch-row fx between"
    >
      <span class="min0">
        {{ tr.label }}
        <span v-if="tr.help" class="room-trigger-help t12 ink2 mt2">{{
          tr.help
        }}</span>
      </span>
      <ToggleSwitch
        :id="prefix + '-trigger-' + tr.key"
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

  <slot v-if="settings.automatic" />
  <section v-if="settings.automatic" class="room-drawer-section">
    <button
      type="button"
      class="room-drawer-block"
      @click="openModal('prompt')"
    >
      <span class="room-drawer-block-head fx between">
        <span>{{ promptTitle }}</span>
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
  <RoomModal v-if="modal" :title="modalTitle" @dismiss="dismissModal">
    <p v-if="modalError" class="room-error" role="alert">
      {{ modalError }}
    </p>
    <template v-if="modal === 'rules' && draftRules">
      <template v-for="rule in rules" :key="rule.key">
        <label class="room-check-row fx between t12">
          <span>{{ t(rule.label) }}</span>
          <input
            :id="prefix + '-trigger-' + rule.key"
            type="checkbox"
            v-model="draftRules[rule.key].enabled"
          />
        </label>
        <p class="t11 ink3">{{ t(rule.help) }}</p>
        <input
          :id="prefix + '-' + rule.key + '-pattern'"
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
      :id="prefix + '-prompt'"
      class="field"
      rows="9"
      v-model="draftPrompt"
    ></textarea>
    <template v-else-if="modal === 'context'">
      <textarea
        :id="prefix + '-context'"
        class="field code"
        rows="8"
        v-model="draftContext"
      ></textarea>
      <p class="t11 ink3">
        {{ t("上下文必须是键值均为文本的 JSON 对象") }}
      </p>
    </template>
    <template #actions>
      <button type="button" class="btn" :disabled="saving" @click="closeModal">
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
  </RoomModal>
</template>
