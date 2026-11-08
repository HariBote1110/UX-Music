import { describe, expect, it, vi } from 'vitest';
import { routeDroppedPaths, type DropRoutes } from './init-listeners-drop.js';

function routes(showing: boolean) {
    const r = {
        offerNormalize: vi.fn((_paths: string[]) => showing),
        startScanPaths: vi.fn((_paths: string[]) => undefined),
        handleLyricsDrop: vi.fn((_paths: string[]) => undefined),
    };
    return r satisfies DropRoutes & Record<string, unknown>;
}

describe('routeDroppedPaths', () => {
    it('while the normalise page is showing, music paths go to it and are not library-scanned', () => {
        const r = routes(true);
        routeDroppedPaths(['/Music/a.flac', '/Music/b.mp3'], r);

        expect(r.offerNormalize).toHaveBeenCalledWith(['/Music/a.flac', '/Music/b.mp3']);
        expect(r.startScanPaths).not.toHaveBeenCalled();
        expect(r.handleLyricsDrop).not.toHaveBeenCalled();
    });

    it('when the normalise page is not showing, music paths are library-scanned as before', () => {
        const r = routes(false);
        routeDroppedPaths(['/Music/a.flac'], r);

        expect(r.offerNormalize).toHaveBeenCalledWith(['/Music/a.flac']);
        expect(r.startScanPaths).toHaveBeenCalledWith(['/Music/a.flac']);
    });

    it('lyrics files still go to the lyrics handler, even while the normalise page is showing', () => {
        const r = routes(true);
        routeDroppedPaths(['/Music/a.flac', '/Music/a.lrc'], r);

        expect(r.offerNormalize).toHaveBeenCalledWith(['/Music/a.flac']);
        expect(r.startScanPaths).not.toHaveBeenCalled();
        expect(r.handleLyricsDrop).toHaveBeenCalledWith(['/Music/a.lrc']);
    });

    it('only lyrics dropped: the normalise page is not consulted', () => {
        const r = routes(true);
        routeDroppedPaths(['/Music/a.txt'], r);

        expect(r.offerNormalize).not.toHaveBeenCalled();
        expect(r.handleLyricsDrop).toHaveBeenCalledWith(['/Music/a.txt']);
    });

    it('ignores empty input and blank entries', () => {
        const r = routes(false);
        routeDroppedPaths([], r);
        routeDroppedPaths(['  ', ''], r);
        routeDroppedPaths(null, r);

        expect(r.offerNormalize).not.toHaveBeenCalled();
        expect(r.startScanPaths).not.toHaveBeenCalled();
        expect(r.handleLyricsDrop).not.toHaveBeenCalled();
    });
});
