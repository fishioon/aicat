<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useList } from "../state/list";
import { host } from "../host";
import {
  activity,
  busy,
  problem,
  run,
  shell,
  state,
  currentExtension as extension,
} from "../state/desktop";
import { t } from "../i18n";
const id = computed(() => shell.extension);
const channel = computed(() => state.value?.messageChannels[id.value]);
const { items: records, error } = useList(
  async (id) => (await host.recentMessages(id)).reverse(),
  () => activity.records[id.value],
  () => channel.value && id.value,
);
watch(error, (message) => {
  if (message) problem(message);
});
const recipient = ref("");
const text = ref("");
const request = ref<{
  id: string;
  room: string;
  text: string;
  channel: string;
}>();
const result = ref("");
const uncertain = ref(false);
const matchesRequest = computed(
  () =>
    request.value?.channel === id.value &&
    request.value.room === recipient.value.trim() &&
    request.value.text === text.value,
);
const blocked = computed(() => uncertain.value && matchesRequest.value);
watch([recipient, text], () => (result.value = ""), { flush: "sync" });
function deliveryStatus(status: string, self = false) {
  const labels: Record<string, string> = {
    pending: "开始发送",
    sent: "已发送",
    unknown: "结果不明",
    failed: "执行失败",
    saved: "本地保存",
  };
  return status ? t(labels[status] ?? status) : t(self ? "发出" : "收到");
}
function preview(value: string) {
  const text = value.replace(/\s+/g, " ").trim();
  return text.length > 80 ? text.slice(0, 80) + "…" : text;
}
async function send() {
  if (busy.value || blocked.value) return;
  const room = recipient.value.trim();
  if (!request.value || !matchesRequest.value) {
    request.value = {
      id: crypto.randomUUID(),
      room,
      text: text.value,
      channel: id.value,
    };
    uncertain.value = false;
  }
  const pending = request.value;
  await run(async () => {
    const receipt = await host.sendMessage(pending.channel, {
      specversion: "1.0",
      id: pending.id,
      source: "aicat-ui://desktop",
      type: "org.aicat.message.send.requested.v1",
      datacontenttype: "application/json",
      data: {
        roomid: pending.room,
        action: "send",
        msgtype: "text",
        text: { content: pending.text },
      },
    });
    if (id.value !== pending.channel) return;
    uncertain.value = receipt.status !== "sent";
    if (receipt.status === "sent") {
      if (
        recipient.value.trim() === pending.room &&
        text.value === pending.text
      )
        text.value = "";
      request.value = undefined;
    }
    result.value =
      receipt.status === "sent"
        ? t("已发送给 {recipient}", { recipient: pending.room })
        : t("{recipient} 发送结果不明，请勿重新发送", {
            recipient: pending.room,
          });
  }, "activity");
}
</script>
<template>
  <div id="wecom-diagnostics">
    <template v-if="extension?.canSend">
      <h2>{{ t("测试发送") }}</h2>
      <p>{{ t("此操作会向已授权外发的 Room 发送真实消息。") }}</p>
      <form class="form" id="wecom-send-form" @submit.prevent="send">
        <label for="wecom-recipient">{{ t("目标会话 ID") }}</label>
        <input
          id="wecom-recipient"
          class="field"
          v-model="recipient"
          autocomplete="off"
          required
        />
        <label for="wecom-text">{{ t("文本") }}</label>
        <textarea
          id="wecom-text"
          class="field"
          v-model="text"
          rows="3"
          required
        />
        <div class="acts">
          <button
            id="wecom-send"
            class="btn"
            :disabled="
              busy ||
              blocked ||
              !extension.enabled ||
              channel?.phase !== 'connected' ||
              !recipient.trim() ||
              !text.trim()
            "
          >
            {{ t("发送") }}
          </button>
        </div>
      </form>
      <p id="wecom-send-result" role="status">{{ result }}</p>
    </template>
    <h2>{{ t("本次运行的消息") }}</h2>
    <p>
      {{
        t(
          "平台消息保存在 Room；Agent 外发、定时触发与任务执行记录在运行日志。自动处理、model 和 prompt 在消息页的对应 Room 中设置。",
        )
      }}
    </p>
    <p>
      <button
        id="wecom-open-logs"
        :disabled="busy"
        class="btn"
        @click="run(() => host.openMessageLogs(id))"
      >
        {{ t("打开 Room 日志") }}
      </button>
    </p>
    <table class="feat" id="wecom-messages" v-if="records.length">
      <tbody>
        <tr v-for="record in records" :key="record.id">
          <th scope="row">{{ record.event.data.roomid }}</th>
          <td>
            <span class="tag">{{
              deliveryStatus(record.status ?? "", record.event.data.self)
            }}</span>
            <span v-if="record.event.data.media_status === 'metadata_only'">{{
              t("{type}（仅元数据）", { type: record.event.data.msgtype })
            }}</span>
            <details v-if="record.event.data.text?.content">
              <summary>{{ preview(record.event.data.text.content) }}</summary>
              <pre class="body">{{ record.event.data.text.content }}</pre>
            </details>
          </td>
        </tr>
      </tbody>
    </table>
    <p v-else>{{ t("尚无消息。") }}</p>
  </div>
</template>
