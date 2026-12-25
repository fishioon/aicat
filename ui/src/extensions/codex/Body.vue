<script setup lang="ts">
import { computed } from "vue";
import { navigate, proxyAddress } from "../../state/desktop";
import { copy } from "../../state/traffic";
import { t } from "../../i18n";
import Icon from "../../components/Icon.vue";

const baseURL = computed(
  () => `openai_base_url = "http://${proxyAddress()}/backend-api/codex"`,
);
</script>
<template>
  <div class="fx between">
    <h2>{{ t("供应商模型") }}</h2>
    <button class="btn" @click="navigate('provider')">
      {{ t("接入供应商") }}
    </button>
  </div>
  <div class="section fx between g8">
    <div>
      <h2>{{ t("系统代理") }}</h2>
      <p>{{ t("启用系统代理后，重启 Codex。") }}</p>
    </div>
    <button class="btn" @click="navigate('proxy')">{{ t("代理设置") }}</button>
  </div>
  <div class="section">
    <h2>{{ t("手动配置") }}</h2>
    <p>
      {{
        t(
          "不使用系统代理时，将以下配置加入 ~/.codex/config.toml，然后重启 Codex。",
        )
      }}
    </p>
    <div class="snippet">
      <header>
        <span>~/.codex/config.toml</span
        ><button
          id="codex-copy"
          class="btn"
          @click="copy('codex-snippet', baseURL)"
        >
          <Icon name="copy" />{{ t("复制") }}
        </button>
      </header>
      <pre id="codex-snippet">{{ baseURL }}</pre>
    </div>
    <p>{{ t("停用后，移除上述配置并重启 Codex。") }}</p>
  </div>
</template>
<style scoped>
.section {
  border-top: 1px solid var(--line);
  margin-top: 16px;
  padding-top: 16px;
}
.extension-panel h2:first-child {
  margin: 0;
}
.btn {
  flex: none;
}
</style>
