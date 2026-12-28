<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { host } from "../host";
import {
  activity,
  extensionOf,
  state,
  channelName,
  navigate,
  newReading,
  shell,
  roomExtensionId,
} from "../state/desktop";
import { copy } from "../state/traffic";
import {
  messageTypeLabel,
  shortDateTime,
  roomMode,
  roomModeText,
} from "../state/format";
import { t } from "../i18n";
import { useList } from "../state/list";
import {
  defaultAgent,
  openAgent,
  agentProviderAction,
  roomList,
  roomsNeedingModel,
  suggestDefaultModel,
} from "../state/room-models";
import type { Message, MessageType } from "../generated/mygo";
import PageEmpty from "./PageEmpty.vue";
import SearchField from "./SearchField.vue";
import MainHeader from "./MainHeader.vue";
import RoomSidebar from "./RoomSidebar.vue";
import IconButton from "./IconButton.vue";
import Icon from "./Icon.vue";
import RoomSettings from "./RoomSettings.vue";
import ScheduleList from "./ScheduleList.vue";

const channels = computed(() => {
  const desktop = state.value;
  if (!desktop) return [];
  return desktop.extensions.flatMap((x) => {
    const info = desktop.messageChannels[x.id];
    if (!info || !(info.configured || x.enabled || x.enabling || info.error))
      return [];
    const phase = x.enabling
      ? "connecting"
      : info.error
        ? "error"
        : !x.enabled
          ? "disabled"
          : info.phase;
    return [{ id: x.id, name: x.name, phase }];
  });
});
const connected = computed(() =>
  channels.value.filter((x) => x.phase === "connected"),
);
const attention = computed(
  () =>
    channels.value.find((x) => x.phase === "error") ??
    channels.value.find((x) => x.phase !== "connected"),
);

const emptyInbox = computed(() => {
  if (!channels.value.length)
    return {
      title: t("还没有接入消息渠道"),
      description: t("接入后，收到的消息会按会话显示在这里。"),
    };
  if (connected.value.length)
    return {
      title: t("正在等待第一条消息"),
      description: t("{name} 已连接，收到新消息后会显示在这里。", {
        name: connected.value.map((x) => x.name).join(" · "),
      }),
    };
  return { title: t("消息渠道尚未连接") };
});

function openChannel(id = "") {
  shell.customInstallOpen = shell.httpChannelAddOpen = false;
  navigate("extensions", {
    extensionQuery: "",
    extensionCategory: "channel",
    extensionSource: "all",
    extension: id,
  });
}
const reading = computed(() => shell.reading);
const stream = ref<HTMLElement>();
const {
  items: rooms,
  loading,
  error: roomsError,
  reload: reloadRooms,
} = roomList;
const {
  items: schedules,
  loading: schedulesLoading,
  error: schedulesError,
  reload: reloadSchedules,
} = useList(host.listSchedules, () => activity.schedules);
const error = computed(() => roomsError.value || schedulesError.value);
const scheduleCount = computed(() =>
  schedulesError.value || (schedulesLoading.value && !schedules.value.length)
    ? undefined
    : schedules.value.length,
);
const room = computed(() => rooms.value.find((item) => item.id === shell.room));
const settingsDrawer = ref<InstanceType<typeof RoomSettings>>();
const modelWarning = computed(() => {
  const current = room.value;
  if (
    !current ||
    shell.schedulesOpen ||
    !roomsNeedingModel.value.includes(current)
  )
    return;
  const extension = extensionOf(current.settings.agent);
  if (!extension?.installed)
    return {
      text: current.settings.agent ? t("Agent 未安装") : t("未设置默认 Agent"),
      label: t("查看扩展"),
      run: () => openAgent(current.settings.agent),
    };
  if (!extension.modelApi) return;
  if (
    !extension.models?.length ||
    (!current.modelOverride && extension.agentStatus === "account")
  )
    return {
      text: t("没有可用的对话模型，Agent 无法自动处理新消息。"),
      ...agentProviderAction(extension),
    };
  return {
    text: current.settings.model
      ? t("此会话的模型已不可用，Agent 无法自动处理新消息。")
      : t("此会话未选择模型，Agent 无法自动处理新消息。"),
    label: current.settings.model ? t("重新选择模型") : t("选择模型"),
    run: async () => {
      shell.roomDrawerOpen = true;
      await nextTick();
      settingsDrawer.value?.focusModel();
    },
  };
});

async function openDefaultModel() {
  openAgent(state.value!.roomDefaultAgent);
  await nextTick();
  document.querySelector<HTMLElement>("#agent-default-model")?.focus();
}
const {
  items: messages,
  loading: messagesLoading,
  error: messagesError,
  reload: reloadMessages,
} = useList(
  (id) => host.listRoomMessages(id, 200),
  () => room.value?.messageBytes,
  () => (shell.schedulesOpen ? undefined : room.value?.id),
);
const roomSchedules = computed(() =>
  room.value ? schedules.value.filter((i) => i.room_id === room.value!.id) : [],
);
const enabledScheduleCount = computed(
  () => schedules.value.filter((i) => i.schedule.enabled).length,
);
const members = computed(() => {
  const map: Record<
    string,
    { id: string; name?: string; avatar?: string; remark?: string }
  > = {};
  for (const m of room.value?.room.members ?? []) {
    if (m.id) map[m.id] = m;
  }
  return map;
});
const memberCount = computed(() => Object.keys(members.value).length);
const selfID = computed(() => room.value?.accountId ?? "");
const isSelf = (msg: Message) =>
  Boolean(selfID.value && msg.from === selfID.value);

const messageKey = (msg: Message, index: number) =>
  msg.msgid || `${msg.msgtime ?? 0}-${index}`;

const senderDisplayName = (msg: Message) => {
  if (msg.relay) {
    const reqId = msg.relay.message.from ?? "";
    return members.value[reqId]?.name || reqId || t("内部转交");
  }
  const from = msg.from ?? "";
  if (!from) return room.value?.displayName || "—";
  return (
    members.value[from]?.name || members.value[from]?.remark || from || "—"
  );
};

type DisplayMessage = Pick<Message, "msgtype" | MessageType>;
type TypedContent = {
  [K in MessageType]: { msgtype: K } & Required<Pick<Message, K>>;
}[MessageType];

function hasContent(msg: DisplayMessage): msg is TypedContent {
  return msg[msg.msgtype] != null;
}

function messageText(msg: DisplayMessage, preview = false): string {
  const label = preview ? "" : messageTypeLabel(msg.msgtype);
  if (!hasContent(msg)) return label;
  switch (msg.msgtype) {
    case "relay":
      return messageText(msg.relay.message, preview);
    case "mixed":
      return msg.mixed.item
        .map((item) => messageText(item, preview))
        .join("\n");
    case "chatrecord":
      return [
        msg.chatrecord.title,
        ...msg.chatrecord.item.map((item) => messageText(item, preview)),
      ]
        .filter(Boolean)
        .join("\n");
    case "text":
      return msg.text.content || label;
    case "link":
      return (
        [msg.link.title, msg.link.link_url].filter(Boolean).join(" ") || label
      );
    case "file":
      return msg.file.filename || label;
    case "news":
      return msg.news.item?.[0]?.title || msg.news.item?.[0]?.url || label;
    case "location":
      return msg.location.title || msg.location.address || label;
    case "weapp":
      return msg.weapp.title || msg.weapp.displayname || label;
    case "card":
      return msg.card.corpname || msg.card.userid || label;
    case "sphfeed":
      return msg.sphfeed.feed_desc || msg.sphfeed.sph_name || label;
    case "voip":
      return msg.voip.description || label;
    case "unknown":
      return msg.unknown.description || label;
    case "system":
      return msg.system.title || msg.system.description || label;
    case "event":
      return msg.event.description || msg.event.event || label;
    default:
      return label;
  }
}

function messageSummary(msg: Message) {
  const text = messageText(msg, true).replace(/\s+/g, " ").trim();
  if (!text) return messageTypeLabel(msg.msgtype);
  const chars = Array.from(text);
  return chars.length > 160 ? chars.slice(0, 160).join("") + "…" : text;
}

const filteredMessages = computed(() => {
  const ordered = [...messages.value].reverse();
  const q = reading.value.query.trim().toLocaleLowerCase();
  if (!q) return ordered;
  return ordered.filter((msg) =>
    [
      senderDisplayName(msg),
      msg.from ?? "",
      members.value[msg.from ?? ""]?.remark ?? "",
      msg.sender_identity?.authority ?? "",
      msg.sender_identity?.subject ?? "",
      messageText(msg),
      msg.msgid ?? "",
    ]
      .join(" ")
      .toLocaleLowerCase()
      .includes(q),
  );
});

const pad2 = (n: number) => String(n).padStart(2, "0");
function formatMessageTime(ms?: number) {
  if (!ms) return "—";
  const d = new Date(ms);
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
}
const mentionsSelf = (msg: Message) =>
  Boolean(selfID.value && msg.mention_ids?.includes(selfID.value));

function messageDetails(msg: Message) {
  const fields: {
    label: string;
    value: string;
    style?: "num" | "code";
    copyKey?: string;
  }[] = [
    { label: t("时间"), value: formatMessageTime(msg.msgtime), style: "num" },
    { label: t("发送者"), value: senderDisplayName(msg) },
  ];
  const code = (label: string, value: string, copyKey?: string) =>
    fields.push({ label, value, style: "code", copyKey });
  code("from", msg.from ?? "", "message-from");
  const remark = members.value[msg.from ?? ""]?.remark;
  if (remark?.trim()) fields.push({ label: t("备注"), value: remark });
  if (msg.sender_identity?.subject)
    code(
      t("已验证身份"),
      msg.sender_identity.authority + "/" + msg.sender_identity.subject,
    );
  code(t("类型"), msg.msgtype);
  code(t("消息 ID"), msg.msgid || "", "message-id");
  if (msg.mention_ids?.length)
    fields.push({
      label: t("提及"),
      value: msg.mention_ids
        .map((id) => `@${members.value[id]?.name || id} (${id})`)
        .join(", "),
    });
  if (msg.reply_to?.trim()) code(t("回复对象"), msg.reply_to, "message-reply");
  if (msg.relay) {
    code(t("来源消息"), msg.relay.message.msgid, "message-relay-source");
  }
  return fields;
}

function closeSearch(event: KeyboardEvent) {
  reading.value.query = "";
  (event.target as HTMLInputElement).blur();
}

function choose(id: string) {
  if (!shell.schedulesOpen && shell.room === id) return;
  shell.roomDrawerOpen = false;
  navigate("messages", { room: id, schedulesOpen: false });
}

function openSchedules() {
  if (shell.schedulesOpen) return;
  shell.roomDrawerOpen = false;
  navigate("messages", { schedulesOpen: true });
}

watch(
  rooms,
  (list) => {
    if (!shell.schedulesOpen && !room.value && list.length)
      navigate(
        "messages",
        { room: list[0].id, schedulesOpen: false, reading: newReading() },
        false,
      );
  },
  { immediate: true },
);
watch(
  [stream, messages],
  () => {
    if (stream.value && messages.value.length)
      stream.value.scrollTop = reading.value.top;
  },
  { flush: "post" },
);
watch(
  () => shell.schedulesOpen || !room.value,
  (hidden) => {
    if (hidden) shell.roomDrawerOpen = false;
  },
);
onBeforeUnmount(() => {
  shell.roomDrawerOpen = false;
});
</script>

<template>
  <div class="split" id="messages-page">
    <RoomSidebar
      :rooms="rooms"
      :schedule-count="scheduleCount"
      :show-add="!!(rooms.length || channels.length || shell.schedulesOpen)"
      @add="openChannel()"
      @choose="choose"
      @schedules="openSchedules"
    />

    <section class="main room-main col" :aria-label="t('消息流水')">
      <MainHeader
        :title="
          shell.schedulesOpen ? t('定时规则') : (room?.displayName ?? t('消息'))
        "
      >
        <template #context>
          <span
            v-if="shell.schedulesOpen && scheduleCount !== undefined"
            class="mh-sub trunc"
            >{{
              t("{enabled} 条已启用，共 {total} 条", {
                enabled: enabledScheduleCount,
                total: schedules.length,
              })
            }}</span
          >
          <template v-else-if="!shell.schedulesOpen && room">
            <span
              class="mh-sub trunc"
              :title="channelName(roomExtensionId(room))"
              >{{ channelName(roomExtensionId(room)) }}</span
            >
            <span
              v-if="roomModeText(room)"
              class="room-crumb-mode t11 ink3"
              :class="roomMode(room)"
              >{{ roomModeText(room) }}</span
            >
          </template>
        </template>
        <template v-if="!shell.schedulesOpen && room" #actions>
          <SearchField
            id="room-stream-search"
            type="search"
            v-model="reading.query"
            class="titlebar-search"
            :class="{ filled: reading.query }"
            @escape.stop.prevent="closeSearch"
            :label="t('搜索发送者、ID 或内容')"
          />
          <IconButton
            id="room-drawer-toggle"
            :class="{ active: shell.roomDrawerOpen }"
            icon="inspector"
            :label="t('会话设置')"
            :aria-expanded="shell.roomDrawerOpen"
            @click="shell.roomDrawerOpen = !shell.roomDrawerOpen"
          />
        </template>
      </MainHeader>

      <div v-if="modelWarning" id="room-model-warning" role="status">
        <Icon name="warning" />
        <span>{{ modelWarning.text }}</span>
        <button type="button" @click="modelWarning.run">
          {{ modelWarning.label }}
        </button>
      </div>

      <p v-if="error" class="room-page-error wrap" role="alert">
        {{ error }}
        <button
          class="link"
          @click="roomsError ? reloadRooms() : reloadSchedules()"
        >
          {{ t("重新加载") }}
        </button>
      </p>

      <div v-if="shell.schedulesOpen" class="room-panel-body scroll wrap">
        <p
          v-if="schedulesLoading && !schedules.length"
          class="room-empty-state"
        >
          {{ t("正在加载…") }}
        </p>
        <PageEmpty
          v-else-if="!schedules.length && !schedulesError"
          :title="t('还没有定时规则')"
          :description="
            t('在会话中请 Agent 创建定时任务，就能在这里管理规则。')
          "
        />
        <ScheduleList
          v-else-if="schedules.length"
          :items="schedules"
          :rooms="rooms"
          @open-room="choose"
        />
      </div>

      <div v-else-if="room" class="room-workspace-body">
        <div class="room-stream-column col flex-1 min0">
          <p v-if="messagesError" class="room-page-error wrap" role="alert">
            {{ messagesError }}
            <button class="link" @click="reloadMessages">
              {{ t("重新加载") }}
            </button>
          </p>

          <div
            class="room-stream-list scroll"
            id="room-stream-list"
            :key="room.id"
            ref="stream"
            @scroll="
              reading.top = ($event.currentTarget as HTMLElement).scrollTop
            "
          >
            <p v-if="messagesLoading && !messages.length" class="room-empty">
              {{ t("正在加载消息") }}
            </p>
            <PageEmpty
              v-else-if="!messages.length && !messagesError"
              :title="t('这个会话还没有消息')"
              :description="t('收到新消息后，会在这里显示。')"
            />
            <p
              v-else-if="messages.length && !filteredMessages.length"
              class="room-empty"
            >
              {{ t("没有匹配的消息") }}
            </p>
            <div v-if="filteredMessages.length" class="msg-group-card">
              <div
                v-for="(msg, index) in filteredMessages"
                :key="messageKey(msg, index)"
                class="msg-item"
                :class="{ open: reading.expanded === messageKey(msg, index) }"
              >
                <button
                  type="button"
                  class="msg-row fx"
                  :aria-expanded="reading.expanded === messageKey(msg, index)"
                  @click="
                    reading.expanded =
                      reading.expanded === messageKey(msg, index)
                        ? ''
                        : messageKey(msg, index)
                  "
                >
                  <span class="msg-main col flex-1 min0">
                    <span
                      class="msg-summary trunc"
                      :class="{ muted: msg.msgtype !== 'text' }"
                      >{{ messageSummary(msg) }}</span
                    >
                    <span class="msg-sub fx g6"
                      ><span class="sender">{{ senderDisplayName(msg) }}</span
                      ><span v-if="isSelf(msg)" class="room-pill primary">{{
                        t("自己")
                      }}</span
                      ><span v-if="msg.relay" class="room-pill">{{
                        t("内部转交")
                      }}</span
                      ><span
                        v-if="msg.sender_identity?.subject"
                        class="room-pill verified"
                        :title="msg.sender_identity.authority"
                        >✓ {{ msg.sender_identity.subject }}</span
                      ></span
                    >
                  </span>
                  <span class="fx g8 flex-none"
                    ><span v-if="mentionsSelf(msg)" class="room-pill verified"
                      >@{{ t("自己") }}</span
                    ><span v-if="msg.msgtype !== 'text'" class="room-pill">{{
                      msg.msgtype
                    }}</span
                    ><time class="msg-time num">{{
                      formatMessageTime(msg.msgtime)
                    }}</time
                    ><Icon name="chev" class="msg-chev"
                  /></span>
                </button>
                <div
                  v-if="reading.expanded === messageKey(msg, index)"
                  class="msg-detail sel-text"
                >
                  <div class="msg-body wrap">{{ messageText(msg) }}</div>
                  <dl class="kv-lines col t12">
                    <div
                      v-for="field in messageDetails(msg)"
                      :key="field.label"
                      class="kv-line"
                    >
                      <dt>{{ field.label }}</dt>
                      <dd class="wrap" :class="field.style">
                        {{ field.value
                        }}<IconButton
                          v-if="field.copyKey && field.value"
                          icon="copy"
                          hide-title
                          :label="t('复制') + ' ' + field.label"
                          @click="copy(field.copyKey, field.value)"
                        />
                      </dd>
                    </div>
                    <div class="kv-line">
                      <dt>{{ t("操作") }}</dt>
                      <dd>
                        <button
                          class="btn ghost"
                          @click="copy('message-body', messageText(msg))"
                        >
                          {{ t("复制正文") }}
                        </button>
                      </dd>
                    </div>
                  </dl>
                </div>
              </div>
            </div>
          </div>

          <footer class="room-stream-footer fx between t11 ink3">
            <span class="flex-none">{{
              reading.query.trim()
                ? t("匹配 {n} / {total} 条消息", {
                    n: filteredMessages.length,
                    total: messages.length,
                  })
                : t("共 {n} 条消息", { n: messages.length })
            }}</span>
            <span class="trunc">
              {{ channelName(roomExtensionId(room))
              }}<template v-if="memberCount">
                · {{ t("{n} 位成员", { n: memberCount }) }}</template
              >
              ·
              {{
                t("最近活动 {time}", { time: shortDateTime(room.updatedAt) })
              }}
            </span>
          </footer>
        </div>

        <div
          v-if="shell.roomDrawerOpen"
          class="room-drawer-backdrop"
          @click="shell.roomDrawerOpen = false"
        ></div>
        <RoomSettings
          v-if="shell.roomDrawerOpen"
          ref="settingsDrawer"
          :key="room.id"
          :room="room"
          :schedules="roomSchedules"
          :loading-schedules="schedulesLoading"
          :schedules-error="schedulesError"
          @retry="reloadSchedules()"
          @dismiss="shell.roomDrawerOpen = false"
          :self-id="selfID"
        />
      </div>

      <p v-else-if="!roomsError && loading" class="room-empty" role="status">
        {{ t("正在加载会话…") }}
      </p>
      <PageEmpty v-else-if="!roomsError" v-bind="emptyInbox" role="status">
        <button
          v-if="!channels.length"
          class="btn primary"
          id="room-empty-add-channel"
          @click="openChannel()"
        >
          {{ t("添加消息渠道") }}
        </button>
        <p v-else-if="attention">
          {{ attention.name }} ·
          {{
            t(
              attention.phase === "error"
                ? "未连接"
                : attention.phase === "disabled"
                  ? "已停用"
                  : attention.phase === "standby"
                    ? "等待切换"
                    : "正在连接",
            )
          }}
          <button class="link" @click="openChannel(attention.id)">
            {{ t("查看渠道") }}
          </button>
        </p>
        <p v-if="suggestDefaultModel">
          {{
            defaultAgent?.installed
              ? t("完成 {agent} 配置后即可自动处理新消息。", {
                  agent: defaultAgent.name,
                })
              : state?.roomDefaultAgent
                ? t("Agent 未安装")
                : t("未设置默认 Agent")
          }}
          <button class="link" @click="openDefaultModel">
            {{ t("查看扩展") }}
          </button>
        </p>
      </PageEmpty>
    </section>
  </div>
</template>
