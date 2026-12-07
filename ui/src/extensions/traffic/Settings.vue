<script setup lang="ts">
import { onBeforeUnmount, ref } from "vue";
import {
  state,
  shell,
  run,
  busy,
  say,
  problem,
  refresh,
} from "../../state/desktop";
import { host } from "../../host";
import { t } from "../../i18n";
import Icon from "../../components/Icon.vue";

let active = true;
onBeforeUnmount(() => {
  active = false;
});

const newDomain = ref("");
const domainError = ref("");
const addingDomain = ref(false);

async function addDomain() {
  if (addingDomain.value || busy.value) return;
  const draft = newDomain.value;
  const domain = draft.trim().toLowerCase();
  domainError.value = "";
  if (!domain) return;
  if (state.value!.domains.includes(domain)) {
    domainError.value = t("{domain} 已在列表里", { domain });
    return;
  }
  addingDomain.value = true;
  try {
    await host.setDecryptionDomain(domain, true);
    await refresh();
    if (active && newDomain.value === draft) newDomain.value = "";
    say(t("已添加 {domain}", { domain }));
  } catch (error) {
    if (
      active &&
      shell.route === "extensions" &&
      shell.extension === "traffic" &&
      newDomain.value === draft
    )
      domainError.value =
        error instanceof Error ? error.message : String(error);
    else problem(error);
  } finally {
    addingDomain.value = false;
  }
}

async function removeDomain(domain: string) {
  if (await run(() => host.setDecryptionDomain(domain, false)))
    say(t("已移除 {domain}", { domain }));
}
</script>

<template>
  <div class="set-list" v-if="state">
    <div class="row">
      <div>
        <h2>{{ t("解密域名") }}</h2>
        <p>{{ t("只解密列表中的域名，改动对新连接生效。") }}</p>
        <details>
          <summary>{{ t("通配域名") }}</summary>
          <p>
            <code>*.example.com</code>
            {{ t("匹配所有层级的子域名，不含 example.com 本身。") }}
          </p>
        </details>
      </div>
      <div class="wide">
        <input
          id="decryption-domain-input"
          v-model="newDomain"
          class="field"
          style="flex: 1; min-width: 160px"
          :aria-label="t('要解密的域名')"
          :aria-invalid="!!domainError"
          :aria-describedby="
            domainError ? 'decryption-domain-error' : undefined
          "
          :placeholder="t('例如 api.example.com 或 *.example.com')"
          autocomplete="off"
          spellcheck="false"
          @keydown.enter="addDomain"
          @input="domainError = ''"
        />
        <button
          id="add-decryption-domain"
          class="btn"
          :disabled="busy || addingDomain || !newDomain.trim()"
          @click="addDomain"
        >
          {{ t(addingDomain ? "添加中…" : "添加域名") }}
        </button>
      </div>
      <p v-if="domainError" id="decryption-domain-error" class="wide error">
        {{ domainError }}
      </p>
      <ul class="hosts" v-if="state.domains.length">
        <li v-for="domain in state.domains" :key="domain">
          <code>{{ domain }}</code><button
            :id="'remove-decryption-' + domain"
            :disabled="addingDomain || busy"
            class="icon-btn"
            :aria-label="t('移除 {domain}', { domain })"
            :title="t('移除 {domain}', { domain })"
            @click="removeDomain(domain)"
          >
            <Icon name="x" />
          </button>
        </li>
      </ul>
    </div>
  </div>
</template>
