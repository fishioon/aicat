<script setup lang="ts">
import { computed } from "vue";
import { ArrowUpRight } from "@lucide/vue";
import { host } from "../host";
import { t } from "../i18n";
import { problem } from "../state/desktop";

const props = defineProps<{
  name: string;
  repository?: string;
  website?: string;
}>();

function httpsLink(value?: string) {
  if (!value || !/^https:\/\//i.test(value) || /[\\\s]/.test(value)) return;
  try {
    const url = new URL(value);
    if (!url.username && !url.password) return url;
  } catch {
    // Invalid optional metadata must not prevent installation.
  }
}

const link = computed(() => {
  const repo = httpsLink(props.repository);
  const url = repo ?? httpsLink(props.website);
  if (!url) return;
  const label = !repo
    ? t("官网")
    : url.hostname === "github.com"
      ? "GitHub"
      : t("项目仓库");
  return { href: url.href, label };
});
</script>

<template>
  <a
    v-if="link"
    :href="link.href"
    :title="link.href"
    :aria-label="name + ' · ' + link.label"
    @click.prevent="host.openLink(link.href).catch(problem)"
  >
    {{ link.label }}<ArrowUpRight :size="14" aria-hidden="true" />
  </a>
</template>

<style scoped>
a {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  min-height: 24px;
  font-size: var(--t12);
  color: var(--brand-ink);
  text-decoration: none;
  white-space: nowrap;
}
a:hover,
a:focus-visible {
  text-decoration: underline;
  text-underline-offset: 3px;
}
</style>
