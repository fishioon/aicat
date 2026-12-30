<script setup lang="ts">
import { onUnmounted, ref, watch } from "vue";
import { host } from "../../host";
import { t } from "../../i18n";
import { problem } from "../../state/desktop";
import Icon from "../../components/Icon.vue";

const props = defineProps<{ enabled: boolean; disabled: boolean }>();
const emit = defineEmits<{ retry: [] }>();
const returned = ref(false);
const opening = ref(false);
const onFocus = () => (returned.value = true);
const cancel = () => window.removeEventListener("focus", onFocus);
onUnmounted(cancel);

async function openSettings() {
  opening.value = true;
  if (!props.enabled) window.addEventListener("focus", onFocus, { once: true });
  try {
    await host.openFilesAndFolders();
  } catch (error) {
    cancel();
    returned.value = false;
    problem(error);
  } finally {
    opening.value = false;
  }
}

// App.vue rechecks the certificate on focus. Retry after that operation releases the UI.
watch([returned, opening, () => props.disabled], () => {
  if (!returned.value || opening.value || props.disabled) return;
  returned.value = false;
  if (!props.enabled) emit("retry");
});
</script>

<template>
  <section id="extension-enable-error" class="extension-install-status col g8">
    <strong class="fx g6" role="alert">
      <Icon name="lock" />{{ t("企业微信需要文件访问权限") }}
    </strong>
    <p class="ink2">
      {{
        t(
          "在「文件与文件夹」中，点击云朵图标的 aicat 右侧的详情按钮，打开「企业微信」或「WeCom」。找不到 aicat 时，请返回重试。",
        )
      }}
      {{ t(enabled ? "授权后会自动重连。" : "返回此页时会自动重试一次。") }}
    </p>
    <div class="fx g8">
      <button
        type="button"
        id="open-files-and-folders"
        class="btn primary"
        :disabled="opening"
        @click="openSettings"
      >
        {{ t("打开文件与文件夹") }}
      </button>
      <button
        v-if="!enabled"
        type="button"
        class="btn"
        :disabled="disabled || opening"
        @click="emit('retry')"
      >
        {{ t("重试") }}
      </button>
    </div>
    <details class="ink2 t12">
      <summary>{{ t("授权后开关又关闭了？") }}</summary>
      <p>
        {{
          t(
            "升级后旧授权可能失效。选中 aicat 下的企业微信，点减号移除这条记录。回到 AiCat 重试，等记录重新出现后，再打开企业微信权限。",
          )
        }}
      </p>
    </details>
  </section>
</template>
