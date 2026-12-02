<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue';

const props = withDefaults(defineProps<{
  open: boolean;
  modal?: boolean;
  trigger?: HTMLElement | null;
}>(), {
  modal: false,
  trigger: null,
});

const emit = defineEmits<{ close: [] }>();
const dialog = ref<HTMLDialogElement>();
const activeModal = ref(props.modal);
let lastTrigger: HTMLElement | null = null;
let pressedBackdrop = false;
let pendingModeObserver: MutationObserver | null = null;

function isVisible(el: HTMLElement | null | undefined): el is HTMLElement {
  if (!el || !el.isConnected) return false;
  if (!el.getClientRects().length) return false;
  const style = getComputedStyle(el);
  return style.visibility !== 'hidden' && style.display !== 'none';
}

function captureTrigger(candidate?: HTMLElement | null) {
  const el = dialog.value;
  const target = candidate ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null);
  if (target && target !== document.body && target !== document.documentElement && !el?.contains(target)) {
    lastTrigger = target;
  }
}

function restoreFocus() {
  if (isVisible(lastTrigger)) {
    lastTrigger.focus({ preventScroll: true });
    return;
  }
  const fallback =
    document.querySelector<HTMLElement>('.task-card.selected .task-select') ??
    document.querySelector<HTMLElement>('.project-chat-top') ??
    document.querySelector<HTMLElement>('.mobile-switch button');
  if (isVisible(fallback)) fallback.focus({ preventScroll: true });
}

function focusInitial(el: HTMLDialogElement) {
  if (el.contains(document.activeElement)) return;
  const target =
    el.querySelector<HTMLElement>('[autofocus]:not(:disabled)') ??
    el.querySelector<HTMLElement>('.chat-close:not(:disabled)') ??
    el.querySelector<HTMLElement>('button:not(:disabled), input:not(:disabled), textarea:not(:disabled)');
  target?.focus({ preventScroll: true });
}

function hasOtherOpenDialog(): boolean {
  return !!document.querySelector('dialog:not(.chat-drawer)[open]');
}

function isNativeModal(el: HTMLDialogElement | undefined): boolean {
  if (!el?.open) return false;
  try {
    return el.matches(':modal');
  } catch {
    return activeModal.value;
  }
}

function stopPendingModeSync() {
  if (!pendingModeObserver) return;
  pendingModeObserver.disconnect();
  pendingModeObserver = null;
}

function schedulePendingModeSync() {
  if (pendingModeObserver || typeof MutationObserver === 'undefined' || !document.body) return;
  pendingModeObserver = new MutationObserver(() => {
    if (hasOtherOpenDialog()) return;
    stopPendingModeSync();
    syncDialog();
  });
  pendingModeObserver.observe(document.body, {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ['open'],
  });
}

function syncModeClasses(el: HTMLDialogElement, modal: boolean) {
  el.classList.toggle('is-modal', modal);
  el.classList.toggle('is-docked', !modal);
}

function syncDialog() {
  const el = dialog.value;
  if (!el) return;
  if (!props.open) {
    stopPendingModeSync();
    if (el.open) {
      const hadFocus = el.contains(document.activeElement) || document.activeElement === document.body;
      el.close();
      if (hadFocus) restoreFocus();
    }
    activeModal.value = props.modal;
    return;
  }

  if (el.open) {
    const currentlyModal = isNativeModal(el);
    activeModal.value = currentlyModal;
    if (props.modal === currentlyModal) {
      stopPendingModeSync();
      return;
    }
    // Defer native open-mode switching in both directions while a nested modal dialog is open;
    // re-sync once the nested dialog closes or unmounts.
    if (hasOtherOpenDialog()) {
      schedulePendingModeSync();
      return;
    }
    stopPendingModeSync();
    const active = el.contains(document.activeElement) ? (document.activeElement as HTMLElement) : null;
    const nextModal = props.modal;
    activeModal.value = nextModal;
    el.classList.add('is-mode-switch');
    syncModeClasses(el, nextModal);
    el.close();
    if (nextModal) {
      el.showModal();
    } else {
      el.show();
    }
    void el.offsetWidth;
    el.classList.remove('is-mode-switch');
    if (active?.isConnected) {
      active.focus({ preventScroll: true });
    } else if (nextModal || document.activeElement === document.body || document.activeElement === document.documentElement) {
      focusInitial(el);
    }
    return;
  }

  stopPendingModeSync();
  captureTrigger(props.trigger);
  activeModal.value = props.modal;
  syncModeClasses(el, props.modal);
  if (props.modal) {
    el.showModal();
  } else {
    el.show();
    focusInitial(el);
  }
}

watch(() => props.trigger, candidate => {
  captureTrigger(candidate);
});

watch([() => props.open, () => props.modal, dialog], () => {
  syncDialog();
}, { flush: 'post', immediate: true });

function onCancel() {
  const el = dialog.value;
  if (!props.open || !isNativeModal(el) || hasOtherOpenDialog()) return;
  emit('close');
}

function onDocumentKeydown(event: KeyboardEvent) {
  if (!props.open || activeModal.value || event.key !== 'Escape' || event.defaultPrevented) return;
  const el = dialog.value;
  if (!el?.open || isNativeModal(el)) return;
  if (hasOtherOpenDialog()) return;
  if (document.querySelector('[role="menu"], [role="listbox"], .global-actions.settings-open, details.file-row-menu[open], details.terminal-more[open], details.terminal-picker[open]')) {
    return;
  }
  const active = document.activeElement;
  if (el.contains(active) || active === document.body || active === document.documentElement) {
    event.preventDefault();
    emit('close');
  }
}

function trapTab(event: KeyboardEvent) {
  const el = dialog.value;
  if (!activeModal.value || !isNativeModal(el) || hasOtherOpenDialog() || event.key !== 'Tab') return;
  const controls = [...el!.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), textarea:not(:disabled), select:not(:disabled), a[href], [tabindex="0"]')]
    .filter(node => node.getClientRects().length && getComputedStyle(node).visibility !== 'hidden');
  const first = controls[0], last = controls.at(-1);
  if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last?.focus(); }
  else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first?.focus(); }
}

function outside(event: MouseEvent) {
  const box = dialog.value!.getBoundingClientRect();
  return event.clientX < box.left || event.clientX >= box.right || event.clientY < box.top || event.clientY >= box.bottom;
}

function onPointerdown(event: PointerEvent) {
  const el = dialog.value;
  pressedBackdrop = !!(activeModal.value && isNativeModal(el) && !hasOtherOpenDialog() && outside(event));
}

function dismiss(event: MouseEvent) {
  const el = dialog.value;
  if (activeModal.value && isNativeModal(el) && !hasOtherOpenDialog() && event.target === el && pressedBackdrop && outside(event)) emit('close');
  pressedBackdrop = false;
}

onMounted(() => document.addEventListener('keydown', onDocumentKeydown));
onBeforeUnmount(() => {
  stopPendingModeSync();
  document.removeEventListener('keydown', onDocumentKeydown);
});
</script>

<template>
  <!-- Keep the conversation mounted: hiding or switching layout modes must never end a CLI session. -->
  <dialog
    ref="dialog"
    class="chat-drawer"
    :class="activeModal ? 'is-modal' : 'is-docked'"
    aria-label="聊天面板"
    @cancel.stop.prevent="onCancel"
    @keydown="trapTab"
    @pointerdown="onPointerdown"
    @click="dismiss"
  >
    <slot />
  </dialog>
</template>

<style>
.chat-drawer {
  margin: 0;
  padding: 0;
  border: 0;
  border-left: 1px solid var(--line-column, var(--border));
  border-radius: 0;
  background: var(--bg-canvas, var(--theme-surface, #fff));
  color: var(--ink);
  box-shadow: var(--shadow-drawer, -8px 0 28px -12px rgba(15, 23, 42, 0.08));
  overflow: hidden;
}

/* Desktop docked layout column: no scrim, board remains directly interactive. */
.chat-drawer.is-docked {
  position: relative;
  inset: auto;
  flex: 0 0 clamp(420px, 36vw, 520px);
  width: clamp(420px, 36vw, 520px);
  max-width: 46vw;
  height: 100%;
  max-height: 100%;
  z-index: 20;
  transform: none;
  transition: none;
}
.chat-drawer.is-docked[open] {
  display: flex;
}

/* Narrow viewports & tools/result views: modal overlay with backdrop. */
.chat-drawer.is-modal {
  position: fixed;
  inset: 0 0 0 auto;
  width: min(520px, 100vw);
  height: 100dvh;
  max-width: 100vw;
  max-height: 100dvh;
  transform: translateX(100%);
  transition: transform .12s ease, display .12s allow-discrete, overlay .12s allow-discrete;
}
.chat-drawer.is-modal[open] {
  display: flex;
  transform: translateX(0);
}
.chat-drawer.is-mode-switch {
  transition: none !important;
  transform: none !important;
}
.chat-drawer.is-modal::backdrop {
  background: var(--theme-backdrop, rgba(15, 23, 42, 0.34));
}
@starting-style {
  .chat-drawer.is-modal[open] {
    transform: translateX(100%);
  }
}

.chat-drawer .chat {
  display: flex;
  flex: 1;
  width: 100%;
  height: 100%;
  border: 0;
}
.chat-drawer .chat-close {
  flex: 0 0 30px;
  width: 30px;
  height: 30px;
  padding: 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--ink-muted, var(--muted));
  font-size: 20px;
  line-height: 1;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}
.chat-drawer .chat-close:hover {
  background: var(--bg-subtle, var(--theme-inset));
  color: var(--ink-primary, var(--ink));
}
.chat-drawer .chat-head > .row {
  min-width: 0;
}

@media (max-width: 1023px) {
  .chat-drawer.is-docked {
    position: fixed;
    inset: 0 0 0 auto;
    width: min(520px, 100vw);
    height: 100dvh;
    max-width: 100vw;
    max-height: 100dvh;
  }
}
@media (max-width: 760px) {
  .chat-drawer.is-modal,
  .chat-drawer.is-docked {
    width: 100vw;
    border-left: 0;
  }
}
@media (max-width: 600px) {
  .chat-drawer .chat-actions {
    order: 3;
    width: 100%;
    justify-content: flex-end;
  }
}
@media (prefers-reduced-motion: reduce) {
  .chat-drawer {
    transition: none;
  }
}
</style>
