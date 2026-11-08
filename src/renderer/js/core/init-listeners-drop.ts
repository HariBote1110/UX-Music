// Routing of dropped paths. Music files go to the normalise page while it is
// showing (it takes them as sources); otherwise they are library-scanned.
// Lyrics files always go to the lyrics handler.

export interface DropRoutes {
    /** Returns true when the normalise page took the paths. */
    offerNormalize(paths: string[]): boolean;
    startScanPaths(paths: string[]): void;
    handleLyricsDrop(paths: string[]): void;
}

const LYRICS_EXTENSIONS = ['.lrc', '.txt'];

function extensionOf(path: string): string {
    const lastDot = path.lastIndexOf('.');
    return lastDot !== -1 ? path.substring(lastDot).toLowerCase() : '';
}

export function routeDroppedPaths(allPaths: unknown, routes: DropRoutes): void {
    if (!Array.isArray(allPaths) || allPaths.length === 0) return;

    const normalized = allPaths
        .filter((p): p is string => typeof p === 'string' && p.trim() !== '')
        .map(p => p.trim());
    if (normalized.length === 0) return;

    console.log('[DnD] Dropped paths:', normalized);

    const lyricsPaths = normalized.filter(p => LYRICS_EXTENSIONS.includes(extensionOf(p)));
    let musicPaths = normalized.filter(p => !LYRICS_EXTENSIONS.includes(extensionOf(p)));

    if (musicPaths.length > 0 && routes.offerNormalize(musicPaths)) {
        console.log('[DnD] Taken by the normalise page; not library-scanned.');
        musicPaths = [];
    }

    console.log('[DnD] Music paths to process:', musicPaths);
    if (musicPaths.length > 0) {
        console.log('[DnD] Calling musicApi.startScanPaths...');
        routes.startScanPaths(musicPaths);
    }
    if (lyricsPaths.length > 0) {
        routes.handleLyricsDrop(lyricsPaths);
    }
}
