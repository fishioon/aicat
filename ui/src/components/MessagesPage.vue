<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { host } from "../host";
import { navigate, shell, state } from "../state/desktop";
import { copy } from "../state/traffic";
import { locale, t } from "../i18n";
import SidebarPanel from "./SidebarPanel.vue";
import SidebarItem from "./SidebarItem.vue";
import SidebarGroup from "./SidebarGroup.vue";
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
const collapsedChannels = ref(new Set<string>());
const roomGroups = computed(() => {
  const groups = new Map<string, RoomSummary[]>();
  for (const item of [...filteredRooms.value].sort(
    (a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt),
  )) {
    const group = groups.get(item.channel);
    if (group) group.push(item);
    else groups.set(item.channel, [item]);
  }
  return Array.from(groups, ([channel, items]) => ({ channel, items }));
});
const channelOpen = (channel: string) =>
  Boolean(query.value.trim()) || !collapsedChannels.value.has(channel);
function toggleChannel(channel: string) {
  if (collapsedChannels.value.has(channel))
    collapsedChannels.value.delete(channel);
  else collapsedChannels.value.add(channel);
}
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

function copyRoomConversation() {
  if (room.value?.conversation)
    void copy("room-conversation", room.value.conversation);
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
    <SidebarPanel
      v-model:query="query"
      :search="{ id: 'room-search', label: t('搜索 Room 或渠道') }"
      :heading="t('消息')"
      class="room-sidebar"
      id="module-sidebar"
      :aria-label="t('Room 列表')"
    >
      <template #actions>
        <button
          class="icon-btn"
          id="room-add-channel"
          :aria-label="t('添加消息渠道')"
          :title="t('添加消息渠道')"
          @click="addChannel"
        >
          <Icon name="plus" />
        </button>
      </template>

      <SidebarGroup
        v-for="group in roomGroups"
        :key="group.channel"
        :data-channel="group.channel"
        :label="channelName(group.channel)"
        :expanded="channelOpen(group.channel)"
        :count="group.items.length"
        @toggle="toggleChannel(group.channel)"
      >
        <div class="side-group-list">
          <SidebarItem
            v-for="item in group.items"
            :key="item.id"
            class="room-item"
            :data-room-id="item.id"
            :current="!shell.schedulesOpen && shell.room === item.id"
            @click="choose(item.id)"
            :label="roomName(item)"
          >
            <template #icon>
              <Icon name="messages" />
            </template>
            <i
              v-if="roomMode(item) !== 'automatic'"
              class="side-dot"
              :class="{ proactive: roomMode(item) === 'proactive' }"
              :title="roomModeText(item)"
            ></i>
            <time class="count num" :datetime="item.updatedAt">{{
              activity(item.updatedAt)
            }}</time>
          </SidebarItem>
        </div>
      </SidebarGroup>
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

      <template #footer>
        <span>{{ t("{n} 个 Room", { n: filteredRooms.length }) }}</span>
        <button
          class="btn ghost"
          id="room-schedules-entry"
          type="button"
          :aria-current="shell.schedulesOpen ? 'true' : undefined"
          @click="openSchedules"
        >
          <Icon name="schedule" />
          <span>{{ t("定时规则") }}</span>
          <span class="room-schedules-count">{{ schedules.length }}</span>
        </button>
      </template>
    </SidebarPanel>

    <section class="main room-main" :aria-label="t('消息流水')">
      <header class="main-header">
        <template v-if="shell.schedulesOpen">
          <div
            class="mh-left"
            id="breadcrumb"
            :aria-label="t('当前位置') + ' ' + t('定时规则')"
          >
            <h1 class="mh-title">{{ t("定时规则") }}</h1>
            <span class="mh-sub">
              {{
                t("{enabled} 条已启用，共 {total} 条", {
                  enabled: enabledScheduleCount,
                  total: schedules.length,
                })
              }}
            </span>
          </div>
        </template>
        <template v-else-if="room">
          <div
            class="mh-left room-crumb"
            id="breadcrumb"
            :aria-label="t('当前位置') + ' ' + roomName(room)"
          >
            <h1 class="mh-title" :title="roomName(room)">
              {{ roomName(room) }}
            </h1>
            <span class="mh-sub">{{ channelName(room.channel) }}</span>
            <button
              v-if="room.conversation"
              id="room-conversation-copy"
              type="button"
              class="room-crumb-id"
              :title="t('点击复制会话标识')"
              @click="copyRoomConversation"
            >
              {{ room.conversation }}
            </button>
            <span
              v-if="roomModeText(room)"
              class="room-crumb-mode"
              :class="roomMode(room)"
              >{{ roomModeText(room) }}</span
            >
          </div>
          <span class="grow"></span>
          <div class="mh-right">
            <label class="search titlebar-search">
              <Icon name="search" />
              <input
                id="room-stream-search"
                class="field"
                v-model="shell.roomSearch"
                :placeholder="t('搜索发送者、ID 或内容')"
                :aria-label="t('搜索发送者、ID 或内容')"
              />
            </label>
            <button
              id="room-drawer-toggle"
              class="icon-btn"
              :class="{ active: shell.roomDrawerOpen }"
              :aria-label="t('会话设置')"
              :title="t('会话设置')"
              :aria-expanded="shell.roomDrawerOpen"
              @click="shell.roomDrawerOpen = !shell.roomDrawerOpen"
            >
              <Icon name="inspector" />
            </button>
          </div>
        </template>
        <div v-else class="mh-left" id="breadcrumb">
          <h1 class="mh-title">{{ t("消息") }}</h1>
        </div>
      </header>

      <p v-if="error" class="room-page-error" role="alert">
        {{ error }}
        <button class="link" @click="reload">{{ t("重新加载") }}</button>
      </p>

      <template v-if="shell.schedulesOpen">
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
        <div class="room-workspace-body">
          <div class="room-stream-column">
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
                  messages.length
                    ? t("没有匹配的消息")
                    : t("这个会话还没有消息。")
                }}
              </p>
              <div v-if="filteredMessages.length" class="msg-group-card">
                <div
                  v-for="(msg, index) in filteredMessages"
                  :key="messageKey(msg, index)"
                  class="msg-item"
                  :class="{ open: expanded === messageKey(msg, index) }"
                >
                  <button
                    type="button"
                    class="msg-row"
                    :aria-expanded="expanded === messageKey(msg, index)"
                    @click="
                      expanded =
                        expanded === messageKey(msg, index)
                          ? ''
                          : messageKey(msg, index)
                    "
                  >
                    <span class="msg-main">
                      <span
                        class="msg-summary"
                        :class="{ muted: msg.msgtype !== 'text' }"
                        >{{ messageSummary(msg) }}</span
                      >
                      <span class="msg-sub"
                        ><span class="sender">{{ senderDisplayName(msg) }}</span
                        ><span v-if="msg.self" class="room-pill primary">{{
                          t("自己")
                        }}</span
                        ><span
                          v-if="msg.sender_identity?.subject"
                          class="room-pill verified"
                          :title="msg.sender_identity.authority"
                          >✓ {{ msg.sender_identity.subject }}</span
                        ><span>· {{ msg.msgtype }}</span
                        ><span class="code"
                          >·
                          {{
                            (msg.msgid || msg.local_id || "").slice(0, 10)
                          }}</span
                        ></span
                      >
                    </span>
                    <span class="msg-right"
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
                    v-if="expanded === messageKey(msg, index)"
                    class="msg-detail"
                  >
                    <div class="msg-body">{{ messageText(msg) }}</div>
                    <dl class="kv-lines">
                      <div class="kv-line">
                        <dt>{{ t("时间") }}</dt>
                        <dd class="num">
                          {{ formatMessageTime(msg.msgtime) }}
                        </dd>
                      </div>
                      <div class="kv-line">
                        <dt>{{ t("发送者") }}</dt>
                        <dd>{{ senderDisplayName(msg) }}</dd>
                      </div>
                      <div class="kv-line">
                        <dt>from</dt>
                        <dd class="code">
                          {{ msg.from
                          }}<button
                            v-if="msg.from"
                            class="icon-btn"
                            :aria-label="t('复制') + ' from'"
                            @click="copy('message-from', msg.from)"
                          >
                            <Icon name="copy" />
                          </button>
                        </dd>
                      </div>
                      <div v-if="msg.sender_remark?.trim()" class="kv-line">
                        <dt>{{ t("备注") }}</dt>
                        <dd>{{ msg.sender_remark }}</dd>
                      </div>
                      <div v-if="msg.sender_identity?.subject" class="kv-line">
                        <dt>{{ t("已验证身份") }}</dt>
                        <dd class="code">
                          {{ msg.sender_identity.authority }}/{{
                            msg.sender_identity.subject
                          }}
                        </dd>
                      </div>
                      <div class="kv-line">
                        <dt>{{ t("类型") }}</dt>
                        <dd class="code">
                          {{ msg.msgtype
                          }}{{
                            msg.media_status ? ` (${msg.media_status})` : ""
                          }}
                        </dd>
                      </div>
                      <div class="kv-line">
                        <dt>{{ t("消息 ID") }}</dt>
                        <dd class="code">
                          {{ msg.msgid || msg.local_id
                          }}<button
                            v-if="msg.msgid || msg.local_id"
                            class="icon-btn"
                            :aria-label="t('复制') + ' ' + t('消息 ID')"
                            @click="
                              copy(
                                'message-id',
                                msg.msgid || msg.local_id || '',
                              )
                            "
                          >
                            <Icon name="copy" />
                          </button>
                        </dd>
                      </div>
                      <div v-if="msg.mention_ids?.length" class="kv-line">
                        <dt>{{ t("提及") }}</dt>
                        <dd>{{ mentionNames(msg) }}</dd>
                      </div>
                      <div v-if="msg.reply_to?.trim()" class="kv-line">
                        <dt>{{ t("回复对象") }}</dt>
                        <dd class="code">
                          {{ msg.reply_to
                          }}<button
                            class="icon-btn"
                            :aria-label="t('复制') + ' ' + t('回复对象')"
                            @click="copy('message-reply', msg.reply_to)"
                          >
                            <Icon name="copy" />
                          </button>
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
          </div>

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
        </div>
      </template>

      <div v-else class="room-empty">
        <p v-if="loading">{{ t("正在加载 Room") }}</p>
        <p v-else>{{ t("还没有 Room") }}</p>
      </div>
    </section>
  </div>
</template>
