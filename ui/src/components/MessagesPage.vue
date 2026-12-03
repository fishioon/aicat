<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { host } from "../host";
import { navigate, shell, state } from "../state/desktop";
import { locale, t } from "../i18n";
import Icon from "./Icon.vue";
import RoomSettings from "./RoomSettings.vue";
import ScheduleList from "./ScheduleList.vue";
import type { Message, RoomSummary, View } from "../generated/mygo";

const rooms = ref<RoomSummary[]>([]);
const schedules = ref<View[]>([]);
const messages = ref<Message[]>([]);
const query = ref("");
const expanded = ref("");
const error = ref("");
const messagesError = ref("");
const loading = ref(false);
const messagesLoading = ref(false);
let active = true;
let generation = 0;
let messagesGeneration = 0;
let loadedRoom = "";
let pending = false;
let refreshing = false;

const channelName = (id: string) =>
  state.value?.extensions.find((x) => x.id === id)?.name ?? id;
const roomName = (item: RoomSummary) =>
  item.settings.name || item.presentation.name || item.conversation;
const roomMode = (item: RoomSummary): "proactive" | "automatic" | "paused" => {
  if (!item.settings.automatic) return "paused";
  return item.settings.trigger.proactive.enabled ? "proactive" : "automatic";
};
const roomModeText = (item: RoomSummary) => {
  const mode = roomMode(item);
  if (mode === "proactive") return t("主动模式");
  if (mode === "paused") return t("未自动处理");
  return "";
};

const filteredRooms = computed(() => {
  const search = query.value.trim().toLocaleLowerCase();
  return rooms.value.filter((item) =>
    [
      roomName(item),
      item.conversation,
      item.id,
      channelName(item.channel),
    ].some((text) => text.toLocaleLowerCase().includes(search)),
  );
});
const room = computed(() => rooms.value.find((item) => item.id === shell.room));
const roomSchedules = computed(() =>
  room.value
    ? schedules.value.filter((item) => item.room_id === room.value!.id)
    : [],
);
const enabledScheduleCount = computed(
  () => schedules.value.filter((item) => item.schedule.enabled).length,
);
const members = computed(() => room.value?.presentation.members ?? {});
const memberCount = computed(() => Object.keys(members.value).length);
const selfID = computed(
  () => messages.value.find((item) => item.self && item.from)?.from ?? "",
);

const messageKey = (msg: Message, index: number) =>
  msg.msgid || msg.local_id || `${msg.msgtime ?? 0}-${index}`;

const senderDisplayName = (msg: Message) => {
  const from = msg.from ?? "";
  return members.value[from]?.name || msg.sender_remark || from || "—";
};

const messageText = (msg: Message) => {
  const content = msg.text?.content;
  if (content && content.trim()) return content;
  const link = msg.link as { link_url?: string; title?: string } | undefined;
  if (link?.link_url) {
    return link.title ? `${link.title} ${link.link_url}` : link.link_url;
  }
  if (msg.summary && msg.summary.trim()) return msg.summary;
  const labels: Record<string, string> = {
    image: t("[图片]"),
    voice: t("[语音]"),
    video: t("[视频]"),
    file: t("[文件]"),
    emotion: t("[表情]"),
    link: t("[链接]"),
    card: t("[名片]"),
    location: t("[位置]"),
    weapp: t("[小程序]"),
    mixed: t("[混合消息]"),
    revoke: t("[撤回消息]"),
  };
  return labels[msg.msgtype] ?? `[${msg.msgtype || "message"}]`;
};

const messageSummary = (msg: Message) =>
  messageText(msg).replace(/\s+/g, " ").trim();

const orderedMessages = computed(() => [...messages.value].reverse());

const filteredMessages = computed(() => {
  const search = shell.roomSearch.trim().toLocaleLowerCase();
  if (!search) return orderedMessages.value;
  return orderedMessages.value.filter((msg) => {
    const hay = [
      senderDisplayName(msg),
      msg.from ?? "",
      msg.sender_remark ?? "",
      msg.sender_identity?.authority ?? "",
      msg.sender_identity?.subject ?? "",
      messageText(msg),
      msg.msgid ?? "",
    ]
      .join(" ")
      .toLocaleLowerCase();
    return hay.includes(search);
  });
});

function activity(value: string) {
  return new Date(value).toLocaleString(locale.value, {
    month: "numeric",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

function pad2(n: number) {
  return String(n).padStart(2, "0");
}

function formatMessageTime(ms?: number) {
  if (!ms) return "—";
  const d = new Date(ms);
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
}

function mentionsSelf(msg: Message) {
  return Boolean(selfID.value && msg.mention_ids?.includes(selfID.value));
}

function mentionNames(msg: Message) {
  return (msg.mention_ids ?? [])
    .map((id) => `@${members.value[id]?.name || id} (${id})`)
    .join(", ");
}

function syncToolbar() {
  if (!room.value || shell.schedulesOpen) {
    shell.roomTitle = "";
    shell.roomConversation = "";
    shell.roomMode = "";
    shell.roomDrawerOpen = false;
    return;
  }
  shell.roomTitle = roomName(room.value);
  shell.roomConversation = room.value.conversation;
  shell.roomMode = roomMode(room.value);
}

function choose(id: string) {
  if (!shell.schedulesOpen && shell.room === id) return;
  shell.roomDrawerOpen = false;
  shell.roomSearch = "";
  expanded.value = "";
  navigate("messages", { room: id, schedulesOpen: false });
}

function openSchedules() {
  if (shell.schedulesOpen) return;
  shell.roomDrawerOpen = false;
  navigate("messages", { schedulesOpen: true });
}

function addChannel() {
  const channels =
    state.value?.extensions.filter((item) =>
      item.categories.includes("消息渠道"),
    ) ?? [];
  const target = channels.find((item) => !item.enabled) ?? channels[0];
  navigate("extensions", {
    extensionQuery: "tag:channel",
    extension: target?.id ?? "",
  });
}

async function loadMessages(roomID: string) {
  const req = ++messagesGeneration;
  if (roomID !== loadedRoom) {
    loadedRoom = roomID;
    messages.value = [];
    messagesError.value = "";
  }
  if (!messages.value.length) messagesLoading.value = true;
  try {
    const list = await host.listRoomMessages(roomID, 200);
    if (!active || req !== messagesGeneration) return;
    messages.value = list;
    messagesError.value = "";
  } catch (e) {
    if (active && req === messagesGeneration) messagesError.value = String(e);
  } finally {
    if (active && req === messagesGeneration) messagesLoading.value = false;
  }
}

async function reload() {
  pending = true;
  if (refreshing) return;
  refreshing = true;
  loading.value = !rooms.value.length;
  let request = generation;
  try {
    while (pending && active) {
      pending = false;
      request = ++generation;
      const [list, scheduleList] = await Promise.all([
        host.listRooms(),
        host.listSchedules(),
      ]);
      if (!active || request !== generation) continue;
      rooms.value = list;
      schedules.value = scheduleList;
      error.value = "";
      if (
        !shell.schedulesOpen &&
        !list.some((item) => item.id === shell.room) &&
        list.length
      )
        navigate("messages", { room: list[0].id, schedulesOpen: false }, false);
      if (!shell.schedulesOpen && shell.room) void loadMessages(shell.room);
    }
  } catch (e) {
    if (active && request === generation) error.value = String(e);
  } finally {
    refreshing = false;
    loading.value = false;
  }
}

watch([room, () => shell.schedulesOpen], () => {
  syncToolbar();
  if (room.value && !shell.schedulesOpen) {
    void loadMessages(room.value.id);
  } else {
    loadedRoom = "";
    messages.value = [];
  }
});

watch(state, () => void reload());
onMounted(() => void reload());
onBeforeUnmount(() => {
  active = false;
  generation++;
  messagesGeneration++;
  shell.roomTitle = "";
  shell.roomConversation = "";
  shell.roomMode = "";
  shell.roomSearch = "";
  shell.roomDrawerOpen = false;
});
</script>

<template>
  <div class="split" id="messages-page">
    <aside
      class="side room-sidebar"
      id="module-sidebar"
      :aria-label="t('Room 列表')"
    >
      <div class="room-list-tools">
        <div class="room-search-row">
          <label class="search"
            ><Icon name="search" /><input
              id="room-search"
              class="field"
              v-model="query"
              :placeholder="t('搜索 Room')"
              :aria-label="t('搜索 Room')"
          /></label>
          <button
            class="icon-btn"
            id="room-add-channel"
            :aria-label="t('添加消息渠道')"
            :title="t('添加消息渠道')"
            @click="addChannel"
          >
            <Icon name="plus" />
          </button>
        </div>
      </div>
      <div class="room-list">
        <button
          v-for="item in filteredRooms"
          :key="item.id"
          class="room-item"
          :data-room-id="item.id"
          :aria-current="
            !shell.schedulesOpen && shell.room === item.id ? 'true' : undefined
          "
          :title="roomName(item)"
          @click="choose(item.id)"
        >
          <span class="room-item-heading"
            ><strong>{{ roomName(item) }}</strong
            ><time :datetime="item.updatedAt">{{
              activity(item.updatedAt)
            }}</time></span
          >
          <span class="room-source"
            ><span>{{ channelName(item.channel) }}</span
            ><span
              v-if="roomModeText(item)"
              :class="{ proactive: roomMode(item) === 'proactive' }"
              >{{ roomModeText(item) }}</span
            ></span
          >
        </button>
        <p v-if="!filteredRooms.length" class="room-empty-list">
          {{
            rooms.length
              ? t("没有匹配的 Room")
              : t("渠道收到消息后，Room 会显示在这里。")
          }}
          <button
            v-if="!rooms.length"
            class="btn primary"
            id="room-empty-add-channel"
            @click="addChannel"
          >
            {{ t("添加消息渠道") }}
          </button>
        </p>
      </div>
      <footer class="room-list-footer">
        <span>{{ t("{n} 个 Room", { n: filteredRooms.length }) }}</span>
        <button
          class="room-schedules-entry"
          id="room-schedules-entry"
          type="button"
          :aria-current="shell.schedulesOpen ? 'true' : undefined"
          @click="openSchedules"
        >
          <Icon name="schedule" />
          <span>{{ t("定时规则") }}</span>
          <span class="room-schedules-count">{{ schedules.length }}</span>
        </button>
      </footer>
    </aside>

    <section class="main room-main" :aria-label="t('消息流水')">
      <p v-if="error" class="room-page-error" role="alert">
        {{ error }}
        <button class="link" @click="reload">{{ t("重新加载") }}</button>
      </p>

      <template v-if="shell.schedulesOpen">
        <header class="room-header">
          <h1>{{ t("定时规则") }}</h1>
          <p>
            {{
              t("{enabled} 条已启用，共 {total} 条", {
                enabled: enabledScheduleCount,
                total: schedules.length,
              })
            }}
          </p>
        </header>
        <div class="room-panel-body">
          <ScheduleList
            :items="schedules"
            :rooms="rooms"
            show-room
            @changed="reload"
            @open-room="choose"
          />
        </div>
      </template>

      <template v-else-if="room">
        <p v-if="messagesError" class="room-page-error" role="alert">
          {{ messagesError }}
          <button class="link" @click="loadMessages(room.id)">
            {{ t("重新加载") }}
          </button>
        </p>

        <div class="room-stream-list" id="room-stream-list">
          <p v-if="messagesLoading && !messages.length" class="room-empty">
            {{ t("正在加载消息") }}
          </p>
          <p v-else-if="!filteredMessages.length" class="room-empty">
            {{
              messages.length ? t("没有匹配的消息") : t("这个会话还没有消息。")
            }}
          </p>
          <div
            v-for="(msg, index) in filteredMessages"
            :key="messageKey(msg, index)"
            class="room-stream-item"
            :class="{
              self: msg.self,
              open: expanded === messageKey(msg, index),
            }"
          >
            <button
              type="button"
              class="room-stream-row"
              @click="
                expanded =
                  expanded === messageKey(msg, index)
                    ? ''
                    : messageKey(msg, index)
              "
            >
              <time class="room-stream-time num">{{
                formatMessageTime(msg.msgtime)
              }}</time>
              <span class="room-stream-sender">
                <strong class="room-stream-name">{{
                  senderDisplayName(msg)
                }}</strong>
                <span v-if="msg.self" class="room-pill primary">{{
                  t("自己")
                }}</span>
                <span
                  v-else-if="msg.sender_identity"
                  class="room-pill verified code"
                  :title="`${msg.sender_identity.authority}/${msg.sender_identity.subject}`"
                  >✓ {{ msg.sender_identity.subject }}</span
                >
                <span v-else-if="msg.sender_remark" class="room-pill">{{
                  t("备注")
                }}</span>
              </span>
              <span
                class="room-stream-text"
                :class="{ muted: msg.msgtype !== 'text' }"
                >{{ messageSummary(msg) }}</span
              >
              <span v-if="msg.msgtype !== 'text'" class="room-pill">{{
                msg.msgtype
              }}</span>
              <span v-if="mentionsSelf(msg)" class="room-pill verified"
                >@{{ members[selfID]?.name || t("自己") }}</span
              >
              <Icon
                name="chev"
                class="room-stream-chev"
                :class="{ open: expanded === messageKey(msg, index) }"
              />
            </button>

            <div
              v-if="expanded === messageKey(msg, index)"
              class="room-stream-detail"
            >
              <div class="room-stream-card">
                <div class="room-stream-body">{{ messageText(msg) }}</div>
                <dl class="room-stream-meta">
                  <div>
                    <dt>{{ t("发送者") }}</dt>
                    <dd>{{ senderDisplayName(msg) }}</dd>
                  </div>
                  <div>
                    <dt>from</dt>
                    <dd class="code">{{ msg.from || "—" }}</dd>
                  </div>
                  <div>
                    <dt>sender_remark</dt>
                    <dd class="code">{{ msg.sender_remark || "—" }}</dd>
                  </div>
                  <div>
                    <dt>sender_identity</dt>
                    <dd class="code">
                      {{
                        msg.sender_identity
                          ? `${msg.sender_identity.authority}/${msg.sender_identity.subject}`
                          : t("未提供")
                      }}
                    </dd>
                  </div>
                  <div>
                    <dt>msgtype</dt>
                    <dd class="code">
                      {{ msg.msgtype
                      }}{{ msg.media_status ? ` (${msg.media_status})` : "" }}
                    </dd>
                  </div>
                  <div>
                    <dt>msgid</dt>
                    <dd class="code">{{ msg.msgid || "—" }}</dd>
                  </div>
                  <div v-if="msg.mention_ids?.length" class="wide">
                    <dt>mention_ids</dt>
                    <dd class="code">{{ mentionNames(msg) }}</dd>
                  </div>
                  <div v-if="msg.reply_to" class="wide">
                    <dt>reply_to</dt>
                    <dd class="code">{{ msg.reply_to }}</dd>
                  </div>
                </dl>
              </div>
            </div>
          </div>
        </div>

        <footer class="room-stream-footer">
          <span>{{
            shell.roomSearch.trim()
              ? t("匹配 {n} / {total} 条消息", {
                  n: filteredMessages.length,
                  total: messages.length,
                })
              : t("共 {n} 条消息", { n: messages.length })
          }}</span>
          <span>
            {{ channelName(room.channel)
            }}<template v-if="memberCount">
              · {{ t("{n} 位成员", { n: memberCount }) }}</template
            >
            · {{ t("最近活动 {time}", { time: activity(room.updatedAt) }) }}
          </span>
        </footer>

        <div
          v-if="shell.roomDrawerOpen"
          class="room-drawer-backdrop"
          @click="shell.roomDrawerOpen = false"
        ></div>
        <RoomSettings
          v-if="shell.roomDrawerOpen"
          :key="room.id"
          :room="room"
          :schedules="roomSchedules"
          :self-id="selfID"
          @saved="reload"
          @schedules-changed="reload"
        />
      </template>

      <div v-else class="room-empty">
        <p v-if="loading">{{ t("正在加载 Room") }}</p>
        <p v-else>{{ t("还没有 Room") }}</p>
      </div>
    </section>
  </div>
</template>
