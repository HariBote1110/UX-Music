// The repeat control: an explicit choice (off / all / one) in the shared
// context menu, matching the Mac app's Menu. The renderer only offers the
// three values and sends the chosen one; Go validates and applies it.

import { showContextMenu, type ContextMenuItem } from './utils.js';
import type { RepeatMode } from '../features/playback-session.js';

const CHOICES: ReadonlyArray<{ mode: RepeatMode; label: string }> = [
    { mode: 'off', label: 'リピートしない' },
    { mode: 'all', label: 'すべてリピート' },
    { mode: 'one', label: '1曲リピート' },
];

export function repeatMenuItems(current: RepeatMode, onSelect: (mode: RepeatMode) => void): ContextMenuItem[] {
    return CHOICES.map(({ mode, label }) => ({
        label,
        checked: mode === current,
        action: () => onSelect(mode),
    }));
}

/** Opens the repeat menu above `anchor`; the keyboard starts on the current choice. */
export function openRepeatMenu(anchor: HTMLElement, current: RepeatMode, onSelect: (mode: RepeatMode) => void): void {
    anchor.setAttribute('aria-haspopup', 'menu');
    const rect = anchor.getBoundingClientRect();
    showContextMenu(rect.left, rect.top, repeatMenuItems(current, onSelect), {
        anchorRect: rect,
        focusChecked: true,
        closeOnScroll: false,
    });
}
