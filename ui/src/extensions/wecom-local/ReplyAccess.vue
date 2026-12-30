<script setup lang="ts">
import { ref, watch } from "vue";
import { host } from "../../host";
import { t } from "../../i18n";
import { problem } from "../../state/desktop";

const props = defineProps<{ request: boolean }>();
const emit = defineEmits<{ granted: []; cancel: [] }>();
const denied = ref(false);

watch(
  () => props.request,
  (request, _, onCleanup) => {
    let sequence = 0;
    async function check(prompt: boolean) {
      const current = ++sequence;
      try {
        const allowed = await host.postEventAccess(
          "com.tencent.WeWorkMac",
          prompt,
        );
        if (current !== sequence) return;
        denied.value = !allowed;
        if (request && allowed) emit("granted");
      } catch (error) {
        if (current !== sequence) return;
        emit("cancel");
        problem(error);
      }
    }
    const recheck = () => void check(false);
    window.addEventListener("focus", recheck);
    onCleanup(() => {
      sequence++;
      window.removeEventListener("focus", recheck);
    });
    void check(request);
  },
  { immediate: true },
);
</script>

<template>
  <div v-if="denied" class="room-agent-paused col g8" role="alert">
    <strong>{{ t("自动回复需要控制企业微信") }}</strong>
    <p class="ink2">
      {{
        t(
          "aicat 需要模拟按键来发送回复。请在系统设置中允许 aicat 控制企业微信。",
        )
      }}
      {{
        t(
          request
            ? "授权后返回此页，会自动启用 Agent。"
            : "返回此页时会重新检查权限。",
        )
      }}
    </p>
    <div class="fx g8">
      <button
        type="button"
        class="btn primary"
        @click="host.openAccessibility().catch(problem)"
      >
        {{ t("打开系统设置") }}
      </button>
      <button v-if="request" type="button" class="btn" @click="emit('cancel')">
        {{ t("取消") }}
      </button>
    </div>
    <details class="ink2">
      <summary>{{ t("列表里没有 aicat？") }}</summary>
      <p>
        {{
          t(
            "点击加号，从「最近请求」中选择 aicat，再选择「企业微信」。如果没有最近请求，手动选择正在使用的 aicat.app。",
          )
        }}
      </p>
    </details>
  </div>
</template>
