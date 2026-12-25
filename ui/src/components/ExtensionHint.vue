<script setup lang="ts">
import { computed } from "vue";
import { ArrowUpRight } from "@lucide/vue";
import { host } from "../host";
import { problem } from "../state/desktop";

const props = defineProps<{
  text: string;
  url?: string;
  loginChannel?: string;
}>();

async function openLink(href: string, named?: boolean) {
  const channel = named && props.loginChannel;
  await host.openLink(href);
  if (channel) await host.resumeHTTPLogin(channel);
}

function webLink(text: string) {
  if (!/^https?:\/\//.test(text) || text.includes("\\")) return;
  try {
    const url = new URL(text);
    if (url.username || url.password) return;
    if (
      url.protocol === "https:" ||
      ["127.0.0.1", "[::1]"].includes(url.hostname)
    )
      return url.href;
  } catch {
    return;
  }
}

const parts = computed(() =>
  props.text
    .split(
      /(\[[^\]\n]{1,80}\]\(\{url\}\)|https?:\/\/[^\s<>"'，。！？、；：（）]+)/g,
    )
    .map((text, i) => {
      if (i % 2 && text.startsWith("[")) {
        const href = webLink(props.url ?? "");
        return { text: text.slice(1, text.indexOf("]")), href, named: true };
      }
      return { text, href: i % 2 ? webLink(text) : undefined };
    }),
);
</script>

<template>
  <span class="sel-text wrap">
    <template v-for="(part, i) in parts" :key="i">
      <a
        v-if="part.href"
        :href="part.href"
        :title="part.href"
        :class="{ login: part.named && url }"
        @click.prevent="openLink(part.href, part.named).catch(problem)"
        >{{ part.text
        }}<ArrowUpRight v-if="part.named" aria-hidden="true" :size="14"
      /></a>
      <template v-else>{{ part.text }}</template>
    </template>
  </span>
</template>

<style scoped>
a {
  color: var(--brand-ink);
  font-weight: 550;
  text-decoration: underline;
  text-underline-offset: 3px;
  cursor: pointer;
  overflow-wrap: anywhere;
}
.login {
  display: inline-flex;
  gap: 4px;
  align-items: center;
  text-decoration: none;
  padding: 4px 9px;
  border-radius: var(--r2);
  background: var(--brand-soft);
}
.login:hover {
  text-decoration: underline;
}
a svg {
  vertical-align: -2px;
}
</style>
