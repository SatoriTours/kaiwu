<script setup lang="ts">
import {ref,onBeforeUnmount} from 'vue';
import CustomSelect from './CustomSelect.vue';
import type {TerminalItem} from './terminal-state.ts';
const props=defineProps<{terminals:TerminalItem[];activeId:string;taskId:string;options:{value:string;label:string}[];busy:boolean;online:boolean;connected:boolean;running:boolean;screenReader:boolean;truncated:boolean}>();
const emit=defineEmits<{select:[string];scope:[string];start:[];reconnect:[];stop:[string];reader:[]}>();
const menu=ref<HTMLDetailsElement>(),picker=ref<HTMLDetailsElement>();
function close(){if(menu.value)menu.value.open=false;if(picker.value)picker.value.open=false}
function choose(id:string){emit('select',id);close()}
function stop(id:string){emit('stop',id);close()}
function outside(event:PointerEvent){for(const details of [menu.value,picker.value])if(details&&!details.contains(event.target as Node))details.open=false}
function escape(event:KeyboardEvent){if(event.key==='Escape'){close();(event.target as HTMLElement)?.blur()}}
document.addEventListener('pointerdown',outside);document.addEventListener('keydown',escape);
onBeforeUnmount(()=>{document.removeEventListener('pointerdown',outside);document.removeEventListener('keydown',escape)});
function move(event:KeyboardEvent,index:number){if(!['ArrowLeft','ArrowRight','Home','End'].includes(event.key))return;event.preventDefault();const next=event.key==='Home'?0:event.key==='End'?props.terminals.length-1:(index+(event.key==='ArrowRight'?1:-1)+props.terminals.length)%props.terminals.length;choose(props.terminals[next]!.id);(event.currentTarget as HTMLElement).parentElement?.parentElement?.querySelectorAll<HTMLElement>('[role=tab]')[next]?.focus()}
</script>
<template><div class="terminal-toolbar" aria-label="终端工具栏">
 <div class="terminal-workspace"><CustomSelect :model-value="taskId" :options="options" :disabled="busy||!online" aria-label="终端工作区" @update:model-value="emit('scope',$event)" /></div>
 <div class="terminal-tabs" role="tablist" aria-label="工作区终端">
  <div v-for="(item,index) in terminals" :key="item.id" class="terminal-tab-wrap" :class="{active:item.id===activeId}">
   <button class="terminal-tab" role="tab" :aria-selected="item.id===activeId" :data-terminal-id="item.id" :tabindex="item.id===activeId?0:-1" @click="choose(item.id)" @keydown="move($event,index)">bash {{item.number}}</button>
   <button class="terminal-tab-close" :aria-label="'结束 bash '+item.number" :disabled="busy||!online" title="结束并关闭终端" @click.stop="stop(item.id)"><svg viewBox="0 0 16 16"><path d="m4 4 8 8m0-8-8 8"/></svg></button>
  </div>
 </div>
 <details ref="picker" class="terminal-picker">
  <summary role="button" aria-label="切换终端">{{activeId?'bash '+terminals.find(t=>t.id===activeId)?.number:'终端'}}<svg viewBox="0 0 16 16"><path d="m5 6 3 3 3-3"/></svg></summary>
  <div class="terminal-dropdown"><CustomSelect :model-value="taskId" :options="options" :disabled="busy||!online" aria-label="终端工作区" @update:model-value="emit('scope',$event);close()" /><div class="terminal-menu-rule"></div><button v-for="item in terminals" :key="item.id" :aria-current="item.id===activeId?'true':undefined" @click="choose(item.id)">bash {{item.number}} <span v-if="item.id===activeId">✓</span></button><p v-if="!terminals.length">没有运行中的终端</p></div>
 </details>
 <button class="terminal-icon terminal-new" :disabled="busy||!online" aria-label="新建终端" title="新建终端" @click="emit('start')"><svg viewBox="0 0 16 16"><path d="M8 3v10M3 8h10"/></svg></button>
 <details ref="menu" class="terminal-more">
  <summary role="button" aria-label="终端更多操作" title="终端更多操作"><svg viewBox="0 0 16 16"><circle cx="3" cy="8" r=".7"/><circle cx="8" cy="8" r=".7"/><circle cx="13" cy="8" r=".7"/></svg></summary>
  <div class="terminal-dropdown">
   <p class="terminal-status" role="status" aria-label="终端连接状态">{{running?(connected?'已连接':'连接已断开，可接回原终端'):'未运行'}}{{truncated?' · 较早输出已截断':''}}</p>
   <button :disabled="busy||!online" @click="emit('reconnect');close()">重新连接</button>
   <button :aria-pressed="screenReader" aria-label="终端读屏模式" title="供屏幕阅读器朗读，部分软键盘输入需关闭" @click="emit('reader');close()">读屏模式<span>{{screenReader?'开启':'关闭'}}</span></button>
   <div class="terminal-menu-rule"></div>
   <p>Tab 补全 · ↑↓ 历史 · Ctrl+C 中断</p><p>关闭网页不结束 Shell。服务器账号权限；同工作区与 AI／合并互斥。</p><p>保留最近 256 KiB 输出；服务重启后不能接回原 Shell。</p>
   <div class="terminal-menu-rule"></div>
   <button class="terminal-danger" :disabled="busy||!online||!activeId" @click="stop(activeId)">结束终端</button>
  </div>
 </details>
</div></template>
<style scoped>
.terminal-toolbar{display:flex;align-items:center;gap:3px;width:100%;height:48px;min-width:0;color:var(--ink)}
.terminal-workspace{flex-shrink:0;max-width:140px;margin-right:3px}
.terminal-workspace :deep(.custom-select-trigger){min-height:30px;border:0;border-radius:5px;background:transparent;padding:0 5px;gap:3px;font-size:12px;color:var(--muted);max-width:140px}
.terminal-workspace :deep(.custom-select-trigger:hover:not(:disabled)),
.terminal-workspace :deep(.custom-select-trigger[aria-expanded=true]){background:var(--bg-subtle);color:var(--ink)}
.terminal-workspace :deep(.custom-select-chevron){width:12px;height:12px}
.terminal-tabs{display:flex;align-items:center;gap:2px;min-width:0;overflow-x:auto;scrollbar-width:none}.terminal-tabs::-webkit-scrollbar{display:none}
.terminal-tab-wrap{position:relative;display:flex;align-items:center;padding:0 2px 0 4px;height:32px;flex-shrink:0;border-radius:6px;color:var(--ink-muted)}
.terminal-tab-wrap.active{color:var(--ink-primary)}
.terminal-tab-wrap.active::after{content:"";position:absolute;inset:auto 5px 1px;height:2px;border-radius:2px;background:var(--accent-bright);pointer-events:none}
.terminal-tab{border:0;border-radius:6px;background:transparent;min-height:30px;padding:0 4px;font-size:12.5px;font-weight:550;line-height:1.2;color:inherit;white-space:nowrap}
.terminal-tab-close{display:grid;place-items:center;width:22px;min-height:28px;padding:0;border:0;border-radius:5px;background:transparent;color:var(--ink-muted)}
.terminal-tab:hover,.terminal-tab-close:hover:not(:disabled){background:var(--bg-subtle);color:var(--ink-primary)}
.terminal-tab:focus-visible,.terminal-tab-close:focus-visible{outline-offset:-2px}
svg{width:15px;height:15px;fill:none;stroke:currentColor;stroke-width:1.6;stroke-linecap:round;stroke-linejoin:round;pointer-events:none}.terminal-tab-close svg{width:11px;height:11px}.terminal-tab-wrap:not(.active) .terminal-tab-close:not(:hover):not(:focus-visible){opacity:.65}
.terminal-icon,.terminal-more>summary{display:grid;place-items:center;width:28px;min-height:30px;border:0;border-radius:6px;background:transparent;color:var(--ink-muted);padding:0;flex-shrink:0;cursor:pointer}
.terminal-icon:hover:not(:disabled),.terminal-more>summary:hover,.terminal-picker>summary:hover{background:var(--bg-subtle);color:var(--ink-primary)}
.terminal-more{flex-shrink:0}.terminal-more>summary,.terminal-picker>summary{list-style:none}.terminal-more>summary::-webkit-details-marker,.terminal-picker>summary::-webkit-details-marker{display:none}
.terminal-picker{display:none}.terminal-dropdown{position:absolute;right:0;top:44px;z-index:60;width:256px;max-width:calc(100vw - 16px);padding:6px;background:var(--bg-card);border:1px solid var(--line-hairline);border-radius:8px;box-shadow:var(--shadow-popover);color:var(--ink-primary)}
.terminal-dropdown button{width:100%;display:flex;justify-content:space-between;border:0;border-radius:6px;background:transparent;text-align:left;padding:8px 10px;font-size:12.5px;min-height:32px}
.terminal-dropdown button:hover,.terminal-dropdown button[aria-current=true]{background:var(--bg-subtle)}
.terminal-dropdown p{margin:0;padding:7px 10px;font-size:12px;line-height:1.55;color:var(--ink-muted);white-space:normal}
.terminal-dropdown .terminal-danger{color:var(--st-fail-text)}.terminal-menu-rule{height:1px;margin:4px 6px;background:var(--line-hairline)}
@media(max-width:760px){.terminal-workspace,.terminal-tabs{display:none}.terminal-picker{display:block;flex-shrink:0}.terminal-picker>summary{display:flex;align-items:center;gap:5px;min-height:30px;padding:2px 4px;white-space:nowrap;font-size:12px;border-radius:5px;cursor:pointer}.terminal-picker>summary svg{width:11px;height:11px}.terminal-icon,.terminal-more>summary{width:24px}.terminal-dropdown{right:0}.terminal-toolbar{gap:0;width:auto}.terminal-picker .terminal-dropdown :deep(.custom-select){width:100%}.terminal-picker .terminal-dropdown :deep(.custom-select-trigger){width:100%;font-size:11px}}
</style>
