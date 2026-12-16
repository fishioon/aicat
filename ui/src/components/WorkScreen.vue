<script setup lang="ts">
import { onMounted, onUnmounted, ref } from "vue";
import type { WorkScreen } from "../generated/mygo";
import { host } from "../host";
import { t } from "../i18n";
import { errorMessage } from "../state/desktop";
import ToggleSwitch from "./ToggleSwitch.vue";

const screen = ref<WorkScreen>();
const selected = ref("");
const pending = ref(false);
const failure = ref("");

async function update(operation?: "start" | "stop" | "move") {
  if (pending.value) return;
  pending.value = true;
  failure.value = "";
  try {
    if (operation) await host.changeWorkScreen(operation, selected.value);
  } catch (error) {
    failure.value = errorMessage(error);
  }
  try {
    const next = await host.workScreen();
    screen.value = next;
    if (next.session) selected.value = next.selected.bundleID;
    else if (!next.apps.some((app) => app.bundleID === selected.value))
      selected.value = "";
  } catch (error) {
    failure.value = errorMessage(error);
  } finally {
    pending.value = false;
  }
}

const refresh = () => update();
onMounted(() => {
  refresh();
  window.addEventListener("focus", refresh);
});
onUnmounted(() => window.removeEventListener("focus", refresh));
</script>
<template>
  <div
    v-if="screen?.supported || screen?.session || failure"
    id="work-screen"
    class="row"
  >
    <div>
      <h2>{{ t("虚拟工作屏") }}</h2>
      <p v-if="screen && !screen.accessibility">
        {{
          t("请在系统设置的「隐私与安全性 → 辅助功能」中允许 aicat 控制窗口。")
        }}
      </p>
      <p v-else-if="screen?.session" role="status">
        {{
          t("{app} · 工作屏上有 {count} 个窗口", {
            app: screen.selected.name,
            count: screen.windows,
          })
        }}
      </p>
      <p v-else>
        {{
          t("将所选应用的普通窗口移到虚拟副屏。关闭工作屏或退出 aicat 时移回。")
        }}
      </p>
    </div>
    <div class="ctl">
      <select
        v-if="screen && !screen.session"
        id="work-screen-app"
        v-model="selected"
        class="field"
        :disabled="pending"
        :aria-label="t('选择运行中的应用')"
      >
        <option value="" disabled>{{ t("选择运行中的应用") }}</option>
        <option
          v-for="app in screen.apps"
          :key="app.bundleID"
          :value="app.bundleID"
          :title="app.bundleID"
        >
          {{ app.name }}
        </option>
      </select>
      <button
        v-if="screen?.session"
        class="btn"
        id="work-screen-move"
        :disabled="pending || !screen.ready || !screen.accessibility"
        @click="update('move')"
      >
        {{ t("重新移入窗口") }}
      </button>
      <button v-else class="btn" :disabled="pending" @click="refresh">
        {{ t("重新检测") }}
      </button>
      <ToggleSwitch
        v-if="screen"
        id="work-screen-toggle"
        :checked="screen.session"
        :label="t('虚拟工作屏')"
        :disabled="
          pending || (!screen.session && (!screen.accessibility || !selected))
        "
        @change="update($event ? 'start' : 'stop')"
      />
    </div>
    <p v-if="failure || screen?.problem" class="wide error" role="alert">
      {{ failure || (screen?.problem && t(screen.problem)) }}
    </p>
    <p v-else-if="screen?.session" class="wide">
      {{ t("虚拟屏仍共享剪贴板、键鼠与前台焦点，仅用于隔离窗口显示。") }}
    </p>
  </div>
</template>
<style scoped>
select {
  max-width: 190px;
  text-overflow: ellipsis;
}
</style>
