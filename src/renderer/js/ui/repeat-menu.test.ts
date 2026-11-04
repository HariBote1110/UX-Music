import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { removeContextMenu } from './utils.js';
import { openRepeatMenu, repeatMenuItems } from './repeat-menu.js';

describe('repeatMenuItems', () => {
    it('offers off / all / one explicitly and checks only the repeat Go reported', () => {
        const items = repeatMenuItems('all', () => undefined);

        expect(items.map((item) => item.label)).toEqual(['リピートしない', 'すべてリピート', '1曲リピート']);
        expect(items.map((item) => item.checked)).toEqual([false, true, false]);
    });

    it('selecting an item hands that exact repeat to the callback', () => {
        const chosen: string[] = [];
        const items = repeatMenuItems('off', (mode) => chosen.push(mode));

        items[2].action?.();
        items[1].action?.();
        items[0].action?.();

        expect(chosen).toEqual(['one', 'all', 'off']);
    });
});

describe('openRepeatMenu', () => {
    let anchor: HTMLButtonElement;

    beforeEach(() => {
        document.body.innerHTML = '';
        anchor = document.createElement('button');
        document.body.appendChild(anchor);
    });

    afterEach(() => {
        removeContextMenu();
        document.body.innerHTML = '';
    });

    const flush = () => new Promise((resolve) => requestAnimationFrame(resolve));

    it('opens the shared context menu with the current repeat checked and sets aria-haspopup on the button', () => {
        openRepeatMenu(anchor, 'one', () => undefined);

        const labels = [...document.querySelectorAll('.context-menu .context-menu-item__label')].map((el) => el.textContent);
        expect(labels).toEqual(['リピートしない', 'すべてリピート', '1曲リピート']);
        expect(document.querySelectorAll('.context-menu .context-menu-item__leading svg')).toHaveLength(1);
        expect(anchor.getAttribute('aria-haspopup')).toBe('menu');
    });

    it('clicking an item chooses it and closes the menu', () => {
        const onSelect = vi.fn();
        openRepeatMenu(anchor, 'off', onSelect);

        (document.querySelectorAll('.context-menu .context-menu-item')[1] as HTMLElement).click();

        expect(onSelect).toHaveBeenCalledWith('all');
        expect(document.querySelector('.context-menu')).toBeNull();
    });

    it('is operable from the keyboard: starts on the current item, arrows move, Enter chooses, Escape closes', async () => {
        const onSelect = vi.fn();
        openRepeatMenu(anchor, 'all', onSelect);
        await flush();

        const focused = () => [...document.querySelectorAll('.context-menu .context-menu-item')].findIndex((el) => el.classList.contains('context-menu-item--focused'));
        expect(focused()).toBe(1);

        document.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown' }));
        expect(focused()).toBe(2);
        document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
        expect(onSelect).toHaveBeenCalledWith('one');

        openRepeatMenu(anchor, 'off', onSelect);
        await flush();
        document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
        expect(document.querySelector('.context-menu')).toBeNull();
    });

    it('toggles closed when the button is activated again', () => {
        openRepeatMenu(anchor, 'off', () => undefined);
        openRepeatMenu(anchor, 'off', () => undefined);

        expect(document.querySelectorAll('.context-menu')).toHaveLength(1);
    });
});
