<script setup lang="ts">
import ServiceAccess from "./ServiceAccess.vue";
import { chatModels, openAgent, providerAction } from "../state/room-models";
import PageEmpty from "./PageEmpty.vue";
import MainHeader from "./MainHeader.vue";
import { computed, ref, onMounted, onUnmounted, watch } from "vue";
import { state, navigate } from "../state/desktop";
import {
  usage as latestUsage,
  usageLoading,
  usageError,
  period,
  loadUsage,
  tokens,
  hitRate,
  count,
  cost,
  groupCost,
  seconds,
} from "../state/usage";
import { t } from "../i18n";
import Icon from "./Icon.vue";
import ProviderIcon from "./ProviderIcon.vue";
import Seg from "./Seg.vue";
import UsageChart from "./UsageChart.vue";

const guide = ref<InstanceType<typeof ServiceAccess>>();
const usage = computed(() =>
  latestUsage.value?.period === period.value ? latestUsage.value : null,
);
const loginAgent = computed(() =>
  state.value?.extensions.find(
    (x) => x.nativeAccount && !x.nativeAccount.available,
  ),
);
const gateway = computed(() => state.value!.gateway);

interface Todo {
  id: string;
  title: string;
  detail: string;
  kind: "bad" | "warn";
  action: { label: string; run: () => void };
}
const todos = computed<Todo[]>(() => {
  const s = state.value!;
  const list: Todo[] = [];
  if (s.gateway.state === "failed")
    list.push({
      id: "gateway",
      title: t("网关没有在监听"),
      detail: s.gateway.error || s.gateway.addr,
      kind: "bad",
      action: { label: "监听设置", run: () => navigate("proxy") },
    });
  if (s.certificate.pendingDeletion)
    list.push({
      id: "certificate-deletion",
      title: t("根证书删除未完成"),
      detail: t("HTTPS 已保持直通，删除完成前不会签发新证书"),
      kind: "warn",
      action: { label: "代理设置", run: () => navigate("proxy") },
    });
  else if (s.certificate.exists && s.certificate.expired)
    list.push({
      id: "certificate-expired",
      title: t("根证书已过期"),
      detail: t("解密 HTTPS 前需要重新安装证书"),
      kind: "warn",
      action: { label: "代理设置", run: () => navigate("proxy") },
    });
  if (s.proxy.recovery || s.proxy.problem)
    list.push({
      id: "system-proxy",
      title: t("系统代理需要恢复"),
      detail: t("请前往代理设置，检查并恢复原设置。"),
      kind: "bad",
      action: { label: "代理设置", run: () => navigate("proxy") },
    });
  for (const p of s.providers) {
    if (!p.models.error || p.syncing) continue;
    list.push({
      id: "provider:" + p.id,
      title: t("供应商 {name} 不可用", { name: p.name }),
      detail:
        p.models.errorKind === "auth"
          ? t("密钥无效")
          : p.models.errorKind === "network"
            ? t("连不上")
            : t("没有模型列表"),
      kind: "warn",
      action: { label: "管理", run: () => openProvider(p.id) },
    });
  }
  return list;
});
const providerHost = computed(
  () =>
    new Map(
      (state.value?.providers ?? []).map((p) => [
        p.id,
        new URL(p.baseUrl).host,
      ]),
    ),
);
function openProvider(id = "") {
  navigate("provider", { provider: id });
}
const periods = [
  ["today", "今天"],
  ["7d", "7 天"],
  ["30d", "30 天"],
] as const;
const total = computed(() => usage.value?.total);
const series = computed(() =>
  (usage.value?.models ?? [])
    .slice(0, 4)
    .map((m, index) => ({ key: m.key, name: m.name, slot: index + 1 })),
);
const slotOf = (key: string) =>
  series.value.find((s) => s.key === key)?.slot ?? 0;
const modelTop = computed(() =>
  Math.max(1, ...(usage.value?.models ?? []).map(tokens)),
);
const empty = computed(() => !total.value?.requests);
const emptyUsage = computed(() => {
  if (!state.value?.providers.length)
    return {
      title: t("还没有接入供应商"),
      description: t("接入后，本机应用就能使用供应商提供的模型。"),
    };
  if (!chatModels.value.size)
    return {
      title: t("暂无可用的对话模型"),
      description: t("在供应商设置中启用对话模型。"),
    };
  return {
    title: t(
      usage.value?.hasHistory ? "这段时间还没有模型调用" : "还没有模型调用",
    ),
    description: t(
      "通过 AICat 网关调用模型后，这里会显示 Token 用量和响应时间。",
    ),
  };
});
let timer: ReturnType<typeof setInterval> | undefined;
const onVisibility = () => {
  if (!document.hidden) void loadUsage();
};
onMounted(() => {
  void loadUsage();
  timer = setInterval(() => {
    if (!document.hidden) void loadUsage();
  }, 5000);
  document.addEventListener("visibilitychange", onVisibility);
});
onUnmounted(() => {
  clearInterval(timer);
  document.removeEventListener("visibilitychange", onVisibility);
});
watch(period, () => void loadUsage());
</script>
<template>
  <div class="main main-col" id="overview">
    <MainHeader
      title-id="gateway-state"
      :title-class="'ov-state ' + gateway.state"
      :title="
        t(
          gateway.state === 'ready'
            ? '网关运行中'
            : gateway.state === 'failed'
              ? '网关没有在监听'
              : '网关正在启动',
        )
      "
    >
      <template v-if="chatModels.size" #context>
        <span class="mh-sub">{{
          t("{n} 个可用对话模型", { n: chatModels.size })
        }}</span>
      </template>
      <template #actions>
        <button
          id="access-guide"
          class="btn ghost"
          aria-haspopup="dialog"
          @click="guide?.open()"
        >
          <Icon name="plug" />{{ t("接入指南") }}
        </button>
      </template>
    </MainHeader>
    <ServiceAccess ref="guide" />
    <div class="main-scroll">
      <div class="ov">
        <ul v-if="todos.length" class="ov-todos" id="overview-todos">
          <li v-for="todo in todos" :key="todo.id" :class="todo.kind">
            <div>
              <strong>{{ todo.title }}</strong>
              <span>{{ todo.detail }}</span>
            </div>
            <button class="btn" @click="todo.action.run">
              {{ t(todo.action.label) }}
            </button>
          </li>
        </ul>
        <Seg
          v-if="latestUsage?.hasHistory"
          v-model="period"
          class="ov-bar"
          :options="periods"
          label="时间范围"
          id-prefix="usage-period-"
        />
        <ul v-if="usageError" class="ov-todos" id="usage-error" role="alert">
          <li class="warn">
            <div>
              <strong>{{ t("无法读取用量") }}</strong>
              <span v-if="usage">{{ t("当前显示上次成功读取的数据") }}</span>
              <details>
                <summary>{{ t("错误详情") }}</summary>
                {{ usageError }}
              </details>
            </div>
            <button
              class="btn"
              id="usage-retry"
              :disabled="usageLoading"
              @click="loadUsage"
            >
              {{ t("重试") }}
            </button>
          </li>
        </ul>
        <section
          v-else-if="!usage"
          class="ov-empty"
          id="usage-loading"
          role="status"
        >
          {{ t("正在读取用量…") }}
        </section>
        <section
          class="ov-tiles"
          :aria-label="t('用量摘要')"
          v-if="total && !empty"
        >
          <div class="tile">
            <h2>Token</h2>
            <div class="v num" id="usage-tokens" :title="String(tokens(total))">
              {{ count(tokens(total)) }}
            </div>
            <div class="s">
              <span
                >{{ t("输入") }}
                <span class="num">{{ count(total.input) }}</span></span
              >
              ·
              <span
                >{{ t("输出") }}
                <span class="num">{{ count(total.output) }}</span></span
              >
              ·
              <span
                >{{ t("缓存") }}
                <span class="num">{{
                  count(total.cacheRead + total.cacheWrite)
                }}</span></span
              >
            </div>
          </div>
          <div class="tile">
            <h2>{{ t("请求") }}</h2>
            <div class="v num" id="usage-requests">{{ total.requests }}</div>
            <div class="s">
              <b v-if="total.failures" class="bad"
                ><span class="num">{{ total.failures }}</span>
                {{ t("次失败") }}</b
              ><template v-else>{{ t("全部成功") }}</template>
            </div>
          </div>
          <div class="tile">
            <h2>{{ t("预估费用") }}</h2>
            <div
              class="v num"
              id="usage-cost"
              :class="{ priced: total.priced }"
              :title="total.priced ? '$' + total.cost.toFixed(6) : undefined"
            >
              {{ cost(total) }}
            </div>
            <div class="s">
              <template v-if="total.unpriced">{{
                t("{n} 次未计价", { n: total.unpriced })
              }}</template>
              <template v-else>{{
                t(total.priced ? "按生效价格" : "无 Token 用量")
              }}</template>
            </div>
          </div>
          <div class="tile">
            <h2>{{ t("缓存命中率") }}</h2>
            <div class="v num ov-hit">
              {{ (hitRate(total) * 100).toFixed(1) }}%
              <span class="share" aria-hidden="true">
                <i :style="{ width: hitRate(total) * 100 + '%' }"></i>
              </span>
            </div>
            <div class="s">
              {{ t("缓存读取") }}
              <span class="num">{{ count(total.cacheRead) }}</span> Token
            </div>
          </div>
          <div class="tile">
            <h2>{{ t("平均响应时间") }}</h2>
            <div class="v num">
              {{ seconds(total.avgMs) }}
            </div>
            <div class="s">
              <span v-if="total.ttftMs">
                {{ t("首字") }}
                <span class="num">{{ seconds(total.ttftMs) }}</span>
              </span>
              <template v-if="total.speed">
                ·
                <span
                  ><span class="num">{{ Math.round(total.speed) }}</span>
                  token/s</span
                >
              </template>
            </div>
          </div>
        </section>
        <section v-if="usage && !empty" class="ov-usage">
          <div class="ov-chart">
            <h2>{{ t("用量趋势") }}</h2>
            <UsageChart
              :buckets="usage.buckets"
              :series="series"
              :hourly="usage.period === 'today'"
            />
          </div>
          <div class="ov-models">
            <h2>
              {{ t("按模型") }}
              <small v-if="usage.models.length > 1" class="t11 ink2">{{
                t("最长条表示最高用量")
              }}</small>
            </h2>
            <ul>
              <li v-for="m in usage.models.slice(0, 6)" :key="m.key">
                <div class="head">
                  <i :class="'s' + slotOf(m.key)"></i>
                  <strong>{{ m.name }}</strong>
                  <b class="num">{{ count(tokens(m)) }}</b>
                </div>
                <div class="share">
                  <i
                    :class="'s' + slotOf(m.key)"
                    :style="{ width: (tokens(m) / modelTop) * 100 + '%' }"
                  ></i>
                </div>
                <span class="who"
                  ><span class="num">{{ m.requests }}</span> {{ t("次请求") }} ·
                  <span class="num">{{ groupCost(m) }}</span>
                  ·
                  {{ t("命中率") }}
                  <span class="num">{{ Math.round(hitRate(m) * 100) }}%</span>
                  <template v-if="m.failures">
                    ·
                    <b class="bad"
                      ><span class="num">{{ m.failures }}</span>
                      {{ t("次失败") }}</b
                    ></template
                  ></span
                >
              </li>
            </ul>
          </div>
        </section>
        <PageEmpty v-else-if="usage" class="ov-empty" v-bind="emptyUsage">
          <button
            v-if="!chatModels.size"
            class="btn primary"
            @click="providerAction.run"
          >
            {{ providerAction.label }}
          </button>
          <button
            v-if="!state?.providers.length && loginAgent?.nativeAccount"
            id="overview-agent-login"
            class="btn ghost"
            @click="openAgent(loginAgent.id)"
          >
            {{
              t("使用 {account} 登录 {agent}", {
                account: loginAgent.nativeAccount.name,
                agent: loginAgent.name,
              })
            }}
          </button>
        </PageEmpty>
        <div class="ov-cols" v-if="usage && !empty">
          <section>
            <h2>{{ t("按供应商") }}</h2>
            <ul class="ov-list" id="overview-providers">
              <li v-for="p in usage.providers" :key="p.key">
                <component
                  :is="providerHost.has(p.key) ? 'button' : 'div'"
                  class="ov-row provider"
                  @click="providerHost.has(p.key) && openProvider(p.key)"
                >
                  <strong class="provider-heading"
                    ><ProviderIcon
                      :image="
                        state!.providers.find((item) => item.id === p.key)?.icon
                      "
                    />{{ p.name || p.key || t("未关联供应商") }}</strong
                  >
                  <b class="num">{{ count(tokens(p)) }}</b>
                  <span class="who"
                    ><template v-if="providerHost.has(p.key)"
                      >{{ providerHost.get(p.key) }} · </template
                    ><span class="num">{{ p.requests }}</span>
                    {{ t("次请求") }} ·
                    <span class="num">{{ groupCost(p) }}</span>
                    <template v-if="p.failures">
                      ·
                      <b class="bad"
                        ><span class="num">{{ p.failures }}</span>
                        {{ t("次失败") }}</b
                      ></template
                    >
                    · {{ t("平均") }}
                    <span class="num">{{ seconds(p.avgMs) }}</span></span
                  >
                </component>
              </li>
            </ul>
          </section>
          <section>
            <h2>{{ t("按 Agent") }}</h2>
            <ul class="ov-list" id="overview-agents">
              <li v-for="a in usage.agents" :key="a.key">
                <div class="ov-row">
                  <strong>{{ a.name }}</strong>
                  <b class="num">{{ count(tokens(a)) }}</b>
                  <span class="who"
                    ><span class="num">{{ a.requests }}</span>
                    {{ t("次请求") }} ·
                    <span class="num">{{ groupCost(a) }}</span>
                    ·
                    {{ t("命中率") }}
                    <span class="num"
                      >{{ Math.round(hitRate(a) * 100) }}%</span
                    ></span
                  >
                </div>
              </li>
            </ul>
          </section>
        </div>
      </div>
    </div>
  </div>
</template>
