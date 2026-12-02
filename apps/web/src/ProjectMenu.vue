<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue';
import type { Project } from './types.ts';

const props = defineProps<{ projects: Project[]; currentId: string }>();
const emit = defineEmits<{ choose: [id: string]; add: []; rename: []; git: []; delivery: []; config: []; refresh: [] }>();
const root = ref<HTMLElement>();
const trigger = ref<HTMLButtonElement>();
const menu = ref<HTMLElement>();
const expanded = ref(false);
const menuId = useId();
const current = computed(() => props.projects.find(p => p.id === props.currentId));
const items = () => Array.from(menu.value?.querySelectorAll<HTMLButtonElement>('[role^="menuitem"]') ?? []);

function close(restoreFocus = false) {
  expanded.value = false;
  if (restoreFocus) trigger.value?.focus();
}
async function show(last = false) {
  expanded.value = true;
  await nextTick();
  if (!expanded.value) return;
  const options = items();
  const selected = options.find(item => item.getAttribute('aria-checked') === 'true');
  (last ? options.at(-1) : selected ?? options[0])?.focus();
}
function toggle() {
  if (expanded.value) close(true);
  else void show();
}
function choose(id: string) {
  close(true);
  // Clicking the current project must not discard the selected task or draft.
  if (id !== props.currentId) emit('choose', id);
}
function action(kind: 'add' | 'rename' | 'git' | 'delivery' | 'config' | 'refresh') {
  close(true);
  if (kind === 'add') emit('add');
  else if (kind === 'rename') emit('rename');
  else if (kind === 'git') emit('git');
  else if (kind === 'delivery') emit('delivery');
  else if (kind === 'config') emit('config');
  else emit('refresh');
}
function keydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && expanded.value) {
    event.preventDefault();
    event.stopPropagation();
    close(true);
    return;
  }
  if (event.key === 'Tab' && expanded.value) {
    // Return to the trigger before normal Tab moves to the global controls.
    if (event.shiftKey) event.preventDefault();
    close(true);
    return;
  }
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
  event.preventDefault();
  if (!expanded.value) {
    void show(event.key === 'ArrowUp' || event.key === 'End');
    return;
  }
  const options = items();
  const index = options.indexOf(document.activeElement as HTMLButtonElement);
  const target = event.key === 'Home' ? 0 : event.key === 'End' ? options.length - 1
    : (index + (event.key === 'ArrowDown' ? 1 : -1) + options.length) % options.length;
  options[target]?.focus();
}
function outside(event: PointerEvent) {
  if (!root.value?.contains(event.target as Node)) close();
}
function focusout(event: FocusEvent) {
  if (!root.value?.contains(event.relatedTarget as Node | null)) close();
}
watch(() => props.currentId, () => close());
onMounted(() => document.addEventListener('pointerdown', outside));
onBeforeUnmount(() => document.removeEventListener('pointerdown', outside));
</script>

<template>
  <div ref="root" class="project-menu" @keydown="keydown" @focusout="focusout">
    <button ref="trigger" class="project-trigger" type="button" aria-label="当前项目"
      aria-haspopup="menu" :aria-expanded="expanded" :aria-controls="expanded ? menuId : undefined"
      :data-project-id="currentId" :title="current?.name ?? '选择或添加项目'" @click="toggle">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 7V5a1 1 0 0 1 1-1h5l3 3h8a1 1 0 0 1 1 1v11a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1Z" /></svg>
      <span class="project-trigger-name">{{ current?.name ?? '选择项目' }}</span>
      <svg class="project-chevron" :class="{ expanded }" viewBox="0 0 24 24" aria-hidden="true"><path d="m7 10 5 5 5-5" /></svg>
    </button>
    <div v-if="expanded" :id="menuId" ref="menu" class="project-dropdown" role="menu" aria-label="项目菜单">
      <div class="project-menu-caption" role="presentation">切换项目</div>
      <div class="project-options" role="group" aria-label="项目列表">
        <button v-for="p in projects" :key="p.id" type="button" role="menuitemradio" tabindex="-1"
          :aria-checked="p.id === currentId" :aria-label="p.name" :data-project-id="p.id" @click="choose(p.id)">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 7V5a1 1 0 0 1 1-1h5l3 3h8a1 1 0 0 1 1 1v11a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1Z" /></svg>
          <span>{{ p.name }}<small v-if="projects.filter(other => other.name === p.name).length > 1"> · {{ p.id.slice(0, 8) }}</small></span>
          <svg v-if="p.id === currentId" class="project-check" viewBox="0 0 24 24" aria-hidden="true"><path d="m5 12 4 4L19 6" /></svg>
        </button>
        <p v-if="!projects.length" class="project-menu-empty">还没有项目，添加一个开始使用</p>
      </div>
      <template v-if="current">
        <div class="project-menu-divider" role="separator"></div>
        <button type="button" role="menuitem" tabindex="-1" @click="action('rename')">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m15 5 4 4M4 20l5-1L20 8a2.8 2.8 0 0 0-4-4L5 15Z" /></svg>
          <span>重命名项目</span>
        </button>
        <button type="button" role="menuitem" tabindex="-1" @click="action('config')"><span aria-hidden="true">◈</span><span>AI 配置</span></button>
        <button type="button" role="menuitem" tabindex="-1" @click="action('git')">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m10 3-.6 2.2-2 .9-2-.6-2 3.5L5 10.6v2.8l-1.6 1.6 2 3.5 2-.6 2 .9L10 21h4l.6-2.2 2-.9 2 .6 2-3.5-1.6-1.6v-2.8L20.6 9l-2-3.5-2 .6-2-.9L14 3Z" /><circle cx="12" cy="12" r="3" /></svg>
          <span>Git 设置</span>
        </button>
        <button type="button" role="menuitem" tabindex="-1" @click="action('delivery')">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 2v4M12 18v4M4.93 4.93l2.83 2.83M16.24 16.24l2.83 2.83M2 12h4M18 12h4M4.93 19.07l2.83-2.83M16.24 7.76l2.83-2.83" /></svg>
          <span>交付设置</span>
        </button>
        <button type="button" role="menuitem" tabindex="-1" @click="action('refresh')">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20 7v5h-5M4 17v-5h5M6.1 6.1A8 8 0 0 1 20 12M4 12a8 8 0 0 0 13.9 5.9" /></svg>
          <span>刷新 Git 状态</span>
        </button>
      </template>
      <div class="project-menu-divider" role="separator"></div>
      <button type="button" role="menuitem" tabindex="-1" @click="action('add')">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 5v14M5 12h14" /></svg>
        <span>添加项目</span>
      </button>
    </div>
  </div>
</template>

<style scoped>
.project-menu { position: relative; min-width: 0; max-width: 220px; }
.project-menu svg { width: 15px; height: 15px; flex: none; fill: none; stroke: currentColor; stroke-width: 1.7; stroke-linecap: round; stroke-linejoin: round; }
.project-trigger { display: flex; align-items: center; gap: 6px; width: 100%; height: 30px; min-height: 30px; padding: 0 8px 0 6px; border: 1px solid transparent; border-radius: 6px; background: transparent; color: var(--ink-primary, var(--ink)); font-size: 13.5px; text-align: left; }
.project-trigger:hover, .project-trigger[aria-expanded=true] { background: var(--bg-subtle, var(--theme-inset)); }
.project-trigger-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 600; }
.project-trigger > svg:first-child { color: var(--ink-muted, var(--muted)); }
.project-trigger .project-chevron { width: 14px; height: 14px; color: var(--ink-muted, var(--muted)); margin-left: auto; transition: transform .15s; }
.project-chevron.expanded { transform: rotate(180deg); }
.project-dropdown { position: absolute; z-index: 80; top: calc(100% + 6px); left: 0; width: min(280px, calc(100vw - 48px)); max-height: calc(100dvh - 72px); overflow: auto; padding: 5px; background: var(--bg-card, var(--theme-surface)); border: 1px solid var(--line-hairline, var(--border)); border-radius: 8px; box-shadow: var(--shadow-popover); }
.project-menu-caption { padding: 6px 10px 4px; color: var(--ink-muted, var(--muted)); font-size: 12px; font-weight: 550; }
.project-options { max-height: min(280px, 40dvh); overflow: auto; scrollbar-width: thin; }
.project-dropdown button { display: flex; align-items: center; gap: 9px; width: 100%; min-height: 34px; padding: 6px 10px; border: 0; border-radius: 6px; background: transparent; color: var(--ink-primary, var(--ink)); text-align: left; font-size: 13.5px; line-height: 1.45; }
.project-dropdown button > span { min-width: 0; overflow-wrap: anywhere; }
.project-dropdown button > svg { color: var(--ink-muted, var(--muted)); }
.project-dropdown button[aria-checked=true] { color: var(--accent, var(--theme-accent)); background: var(--accent-soft, var(--theme-inset)); font-weight: 600; }
.project-dropdown button:hover { background: var(--bg-subtle, var(--theme-inset)); }
.project-dropdown button:focus-visible { outline: 2px solid var(--theme-focus, #0d9488); outline-offset: -2px; background: var(--bg-subtle, var(--theme-inset)); }
.project-dropdown button > .project-check { margin-left: auto; color: var(--accent, var(--theme-accent)); width: 15px; }
.project-menu-divider { height: 1px; margin: 4px 6px; background: var(--line-hairline, var(--border)); }
.project-menu-empty { padding: 6px 10px 8px; margin: 0; color: var(--ink-muted, var(--muted)); font-size: 12.5px; }
@media (max-width: 599px) {
  .project-menu { flex: 1; }
  .project-trigger { min-height: 44px; height: 44px; padding: 0 6px; gap: 6px; }
  .project-dropdown button { min-height: 44px; }
}
@media (prefers-reduced-motion: reduce) { .project-chevron { transition: none; } }
</style>
